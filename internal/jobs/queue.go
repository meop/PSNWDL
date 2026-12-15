package jobs

import (
	"context"
	"crypto/sha1"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"time"

	"PSNWDL/internal/activity"
	"PSNWDL/internal/checksums"
	"PSNWDL/internal/config"
	"PSNWDL/internal/layout"
	"PSNWDL/internal/psn"
)

const (
	defaultParallelDownloads = 5
	verifyPoolSize           = 4
	progressInterval         = 250 * time.Millisecond
	// PS3/PSVita PKGs store a SHA-1 digest in the final 32 bytes; the body
	// hash excludes them. PS4/PS5 hash the whole file.
	ps3TrailerBytes = 32
)

// Queue is the bounded scheduler for download + verify jobs.
type Queue struct {
	mu      stdsync.Mutex
	jobs    map[string]*Job
	cancels map[string]context.CancelFunc
	pauses  map[string]chan struct{}

	downloads *downloadLimiter
	verifySem chan struct{}

	http       *http.Client
	emitter    Emitter
	activity   *activity.Sink
	libraryDir string
	storage    config.Storage
	retries    int
	idSeq      atomic.Uint64
	rename     func(from, to string) error
}

// NewQueue builds a queue. emitter may be NoopEmitter{}.
func NewQueue(net config.Network, libraryDir string, emitter Emitter, act *activity.Sink) *Queue {
	parallelDownloads := normalizedParallelDownloads(net.ParallelDownloads)
	retries := normalizedRetries(net.Retries)
	if libraryDir == "" {
		libraryDir = config.Default().Storage.LibraryDir
	}

	return &Queue{
		jobs:       make(map[string]*Job),
		cancels:    make(map[string]context.CancelFunc),
		pauses:     make(map[string]chan struct{}),
		downloads:  newDownloadLimiter(parallelDownloads),
		verifySem:  make(chan struct{}, verifyPoolSize),
		http:       newHTTPClient(net),
		emitter:    emitter,
		activity:   act,
		libraryDir: libraryDir,
		storage:    config.Storage{LibraryDir: libraryDir},
		retries:    retries,
	}
}

func normalizedParallelDownloads(parallelDownloads int) int {
	if parallelDownloads <= 0 {
		return defaultParallelDownloads
	}
	return parallelDownloads
}

func normalizedRetries(retries int) int {
	if retries < 0 {
		return 0
	}
	return retries
}

func newHTTPClient(network config.Network) *http.Client {
	timeout := time.Duration(network.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	// TimeoutSeconds bounds only connection setup and response headers, since
	// a download can take hours.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.ResponseHeaderTimeout = timeout
	transport.TLSHandshakeTimeout = timeout
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: !network.VerifyTLS} // #nosec G402 — PSN endpoints

	return &http.Client{Transport: transport}
}

func (q *Queue) SetStorage(storage config.Storage) {
	q.mu.Lock()
	defer q.mu.Unlock()
	copy := storage
	copy.Platforms = make(map[string]config.PlatformStorage, len(storage.Platforms))
	for mode, paths := range storage.Platforms {
		copy.Platforms[mode] = paths
	}
	q.storage = copy
	q.libraryDir = storage.LibraryDir
}

func (q *Queue) SetLibraryDir(libraryDir string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.libraryDir = libraryDir
	q.storage.LibraryDir = libraryDir
}

func (q *Queue) SetNetwork(net config.Network) {
	q.downloads.SetLimit(normalizedParallelDownloads(net.ParallelDownloads))

	q.mu.Lock()
	q.http = newHTTPClient(net)
	q.retries = normalizedRetries(net.Retries)
	q.mu.Unlock()
}

func (q *Queue) httpClient() *http.Client {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.http
}

func (q *Queue) retryLimit() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.retries
}

func (q *Queue) nextID() string {
	return fmt.Sprintf("job-%d", q.idSeq.Add(1))
}

// List returns a snapshot of all known jobs.
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Job, 0, len(q.jobs))
	for _, j := range q.jobs {
		out = append(out, *j)
	}
	return out
}

// Enqueue registers a job and starts its worker under parent.
func (q *Queue) Enqueue(parent context.Context, req Request) (string, error) {
	if req.Update.URL == "" {
		return "", errors.New("update has no URL")
	}
	dest, err := q.destinationPath(req)
	if err != nil {
		return "", fmt.Errorf("compute dest path: %w", err)
	}

	kind := req.Kind
	if kind == "" {
		kind = KindTitleUpdate
	}

	j := &Job{
		ID:           q.nextID(),
		TitleID:      req.TitleID,
		TitleName:    req.TitleName,
		Mode:         req.Mode,
		Region:       req.Region,
		Kind:         kind,
		FirmwareType: req.FirmwareType,
		Update:       req.Update,
		DestPath:     dest,
		State:        StateQueued,
		Attempt:      1,
	}
	j.MaxAttempts = q.retryLimit() + 1

	q.mu.Lock()
	for _, existing := range q.jobs {
		if existing.DestPath == dest && isActiveJobState(existing.State) {
			id := existing.ID
			q.mu.Unlock()
			return id, nil
		}
	}
	ctx, cancel := context.WithCancel(parent)
	q.jobs[j.ID] = j
	q.cancels[j.ID] = cancel
	q.mu.Unlock()

	q.emitter.Emit(EventJobAdded, *j)
	q.activity.InfoWithJob("jobs", fmt.Sprintf("Enqueued %s %s v%s", req.TitleID, req.TitleName, req.Update.Version), j.ID)

	go q.run(ctx, cancel, j)
	return j.ID, nil
}

func isActiveJobState(state JobState) bool {
	switch state {
	case StateQueued, StateDownloading, StatePaused, StateResuming, StateVerifying:
		return true
	default:
		return false
	}
}

// Cancel stops an in-flight job. No-op for finished jobs.
func (q *Queue) Cancel(id string) error {
	q.mu.Lock()
	cancel, ok := q.cancels[id]
	delete(q.pauses, id)
	q.mu.Unlock()
	if !ok {
		return fmt.Errorf("no active job %s", id)
	}
	cancel()
	return nil
}

// Pause suspends a downloading job. No-op for non-downloading jobs.
func (q *Queue) Pause(id string) error {
	q.mu.Lock()
	j, ok := q.jobs[id]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("no job %s", id)
	}
	if j.State != StateDownloading {
		q.mu.Unlock()
		return fmt.Errorf("job %s is not downloading (state=%s)", id, j.State)
	}

	if _, exists := q.pauses[id]; exists {
		q.mu.Unlock()
		return fmt.Errorf("job %s is already paused", id)
	}

	newPauseChan := make(chan struct{})
	q.pauses[id] = newPauseChan
	q.mu.Unlock()

	q.setState(j, StatePaused, "")
	return nil
}

// Resume continues a paused job. No-op for non-paused jobs.
func (q *Queue) Resume(id string) error {
	q.mu.Lock()
	pause, ok := q.pauses[id]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("job %s is not paused", id)
	}

	j, ok := q.jobs[id]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("no job %s", id)
	}

	delete(q.pauses, id)
	close(pause)
	q.mu.Unlock()

	q.setState(j, StateResuming, "")
	go func() {
		q.setState(j, StateDownloading, "")
	}()
	return nil
}

// Retry re-queues a failed or canceled job, clearing any partial download.
// ctx should be the parent given to Enqueue.
func (q *Queue) Retry(ctx context.Context, id string) error {
	q.mu.Lock()
	j, ok := q.jobs[id]
	if !ok {
		q.mu.Unlock()
		return fmt.Errorf("no job %s", id)
	}

	if j.State != StateFailed && j.State != StateCanceled {
		state := j.State
		q.mu.Unlock()
		return fmt.Errorf("job %s is not retryable (state=%s)", id, state)
	}
	newReq := Request{
		TitleID:      j.TitleID,
		TitleName:    j.TitleName,
		Mode:         j.Mode,
		Region:       j.Region,
		Kind:         j.Kind,
		FirmwareType: j.FirmwareType,
		Update:       j.Update,
	}
	q.mu.Unlock()

	_, err := q.Enqueue(ctx, newReq)
	return err
}

func (q *Queue) run(ctx context.Context, cancel context.CancelFunc, j *Job) {
	defer func() {
		cancel()
		q.mu.Lock()
		delete(q.pauses, j.ID)
		delete(q.cancels, j.ID)
		q.mu.Unlock()
	}()

	maxAttempts := q.retryLimit() + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	q.mu.Lock()
	j.MaxAttempts = maxAttempts
	q.mu.Unlock()

	if _, err := os.Lstat(j.DestPath); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("archive destination already exists: %s", j.DestPath)
		}
		q.setState(j, StateFailed, err.Error())
		return
	}
	if err := config.RejectLinks(j.DestPath); err != nil {
		q.setState(j, StateFailed, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(j.DestPath), 0o755); err != nil {
		q.setState(j, StateFailed, err.Error())
		return
	}
	stage, err := os.CreateTemp(filepath.Dir(j.DestPath), ".download-*.part")
	if err != nil {
		q.setState(j, StateFailed, err.Error())
		return
	}
	partPath := stage.Name()
	defer os.Remove(partPath)
	if err := stage.Close(); err != nil {
		q.setState(j, StateFailed, err.Error())
		return
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		q.mu.Lock()
		j.Attempt = attempt
		j.Downloaded = 0
		j.Throughput = 0
		j.ETA = 0
		q.mu.Unlock()

		if attempt > 1 {
			q.activity.WarnWithJob("jobs", fmt.Sprintf("Retrying %s v%s (%d/%d)", j.TitleID, j.Update.Version, attempt, maxAttempts), j.ID)
		} else {
			q.activity.InfoWithJob("jobs", fmt.Sprintf("Starting download for %s v%s", j.TitleID, j.Update.Version), j.ID)
		}

		if !q.downloads.Acquire(ctx) {
			q.setState(j, StateCanceled, "")
			return
		}
		q.setState(j, StateDownloading, "")
		q.activity.InfoWithJob("jobs", fmt.Sprintf("Downloading %s", j.Update.URL), j.ID)
		err := q.download(ctx, j, partPath)
		q.downloads.Release()

		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				q.setState(j, StateCanceled, "")
				q.activity.WarnWithJob("jobs", "Download canceled", j.ID)
				return
			}
			lastErr = fmt.Errorf("download failed: %w", err)
			q.activity.ErrorWithJob("jobs", fmt.Sprintf("Download failed: %v", err), j.ID)
			if attempt < maxAttempts {
				continue
			}
			break
		}

		q.activity.InfoWithJob("jobs", "Download complete", j.ID)

		select {
		case q.verifySem <- struct{}{}:
		case <-ctx.Done():
			q.setState(j, StateCanceled, "")
			return
		}
		q.setState(j, StateVerifying, "")
		q.activity.InfoWithJob("jobs", "Verifying size and SHA-1", j.ID)
		sum, verr := q.verify(j, partPath)
		<-q.verifySem

		if ctx.Err() != nil {
			q.setState(j, StateCanceled, "")
			return
		}
		if verr != nil {
			lastErr = fmt.Errorf("verify failed: %w", verr)
			q.activity.ErrorWithJob("jobs", fmt.Sprintf("Verify failed: %v", verr), j.ID)
			if attempt < maxAttempts {
				continue
			}
			break
		}

		if err := config.RejectLinks(j.DestPath); err != nil {
			lastErr = err
			break
		}
		if err := publishDownload(partPath, j.DestPath); err != nil {
			lastErr = fmt.Errorf("finalize verified download: %w", err)
			break
		}
		q.activity.InfoWithJob("jobs", "Verify OK", j.ID)
		if err := checksums.Record(q.archiveRoot(j), j.DestPath, sum); err != nil {
			q.activity.ErrorWithJob("jobs", fmt.Sprintf("Record in %s: %v", checksums.Name, err), j.ID)
		}
		lastErr = nil
		break
	}

	if lastErr != nil {
		q.setState(j, StateFailed, lastErr.Error())
		return
	}

	// Installing is never part of the queue.
	q.setState(j, StateDone, "")
	q.activity.InfoWithJob("jobs", "Job complete", j.ID)
}

// verify checks a download against its listing and returns its whole-file
// SHA-1, which SHA1SUMS records.
func (q *Queue) verify(j *Job, path string) (string, error) {
	if err := verifySize(path, j.Update.Size); err != nil {
		return "", err
	}

	switch j.Kind {
	case KindFirmware:
		return verifyFull(path, j.Update.SHA1Sum)
	default:
		if j.Mode == "ps4" || j.Mode == "ps5" {
			return verifyFull(path, j.Update.SHA1Sum)
		}
		return verifyPS3(path, j.Update.SHA1Sum)
	}
}

func (q *Queue) setState(j *Job, st JobState, errMsg string) {
	q.mu.Lock()
	j.State = st
	j.Error = errMsg
	snap := *j
	q.mu.Unlock()
	q.emitter.Emit(EventJobState, snap)
}

func (q *Queue) download(ctx context.Context, j *Job, partPath string) error {
	f, err := os.OpenFile(partPath, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			f.Close()
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.Update.URL, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := q.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: status %d", resp.StatusCode)
	}

	pw := &progressWriter{job: j, queue: q, lastEmit: time.Now()}
	pr := &pauseableReader{
		inner: resp.Body,
		queue: q,
		jobID: j.ID,
		ctx:   ctx,
	}
	mw := io.MultiWriter(f, pw)
	if _, err := io.Copy(mw, pr); err != nil {
		return fmt.Errorf("stream body: %w", err)
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp: %w", err)
	}
	closed = true
	return nil
}

type downloadLimiter struct {
	mu      stdsync.Mutex
	limit   int
	active  int
	changed chan struct{}
}

func newDownloadLimiter(limit int) *downloadLimiter {
	if limit <= 0 {
		limit = defaultParallelDownloads
	}
	return &downloadLimiter{
		limit:   limit,
		changed: make(chan struct{}),
	}
}

func (l *downloadLimiter) Acquire(ctx context.Context) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		default:
		}

		l.mu.Lock()
		if l.active < l.limit {
			l.active++
			l.mu.Unlock()
			return true
		}
		changed := l.changed
		l.mu.Unlock()

		select {
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
}

func (l *downloadLimiter) Release() {
	l.mu.Lock()
	if l.active > 0 {
		l.active--
	}
	l.notifyLocked()
	l.mu.Unlock()
}

func (l *downloadLimiter) SetLimit(limit int) {
	if limit <= 0 {
		limit = defaultParallelDownloads
	}
	l.mu.Lock()
	l.limit = limit
	l.notifyLocked()
	l.mu.Unlock()
}

func (l *downloadLimiter) notifyLocked() {
	close(l.changed)
	l.changed = make(chan struct{})
}

type pauseableReader struct {
	inner io.Reader
	queue *Queue
	jobID string
	ctx   context.Context
}

func (r *pauseableReader) Read(p []byte) (n int, err error) {
	for {
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		default:
		}

		r.queue.mu.Lock()
		pauseChan, paused := r.queue.pauses[r.jobID]
		r.queue.mu.Unlock()

		if paused {
			select {
			case <-pauseChan:
			case <-r.ctx.Done():
				return 0, r.ctx.Err()
			}
			continue
		}

		n, err = r.inner.Read(p)
		if n == 0 && err == nil {
			continue
		}
		return n, err
	}
}

type progressWriter struct {
	job      *Job
	queue    *Queue
	lastEmit time.Time
	samples  []samplePoint
}

type samplePoint struct {
	ts    time.Time
	bytes int64
}

const (
	// Sampling on every Write would fill the window in milliseconds at high
	// throughput, so samples are at least sampleInterval apart.
	maxSamples       = 8
	sampleInterval   = time.Second
	throughputWindow = 3 * time.Second
)

func (p *progressWriter) Write(b []byte) (int, error) {
	n := len(b)
	now := time.Now()

	p.queue.mu.Lock()

	p.job.Downloaded += int64(n)

	if len(p.samples) == 0 || now.Sub(p.samples[len(p.samples)-1].ts) >= sampleInterval {
		p.samples = append(p.samples, samplePoint{ts: now, bytes: p.job.Downloaded})
		if len(p.samples) > maxSamples {
			p.samples = p.samples[len(p.samples)-maxSamples:]
		}
	}

	if len(p.samples) >= 2 {
		oldest := p.samples[0]
		newest := p.samples[len(p.samples)-1]
		window := newest.ts.Sub(oldest.ts)

		if window >= throughputWindow || (len(p.samples) >= 2 && window >= sampleInterval) {
			throughput := float64(newest.bytes-oldest.bytes) / window.Seconds()
			p.job.Throughput = throughput

			if throughput > 0 {
				remaining := float64(p.job.Update.Size - p.job.Downloaded)
				etaSeconds := remaining / throughput
				p.job.ETA = int64(etaSeconds)
			} else {
				p.job.ETA = 0
			}
		}
	}

	shouldEmit := now.Sub(p.lastEmit) >= progressInterval
	if shouldEmit {
		p.lastEmit = now
	}
	snap := *p.job
	p.queue.mu.Unlock()

	if shouldEmit {
		p.queue.emitter.Emit(EventJobProgress, snap)
	}
	return n, nil
}

func (q *Queue) destinationPath(req Request) (string, error) {
	switch req.Mode {
	case "ps3", "ps4", "ps5", "psvita":
	default:
		return "", fmt.Errorf("unsupported mode %q", req.Mode)
	}

	kind := req.Kind
	if kind == "" {
		kind = KindTitleUpdate
	}
	switch kind {
	case KindTitleUpdate, KindTitleUpdateDRMFree:
		if err := psn.ValidateTitleID(req.TitleID); err != nil {
			return "", err
		}
	case KindFirmware:
		if req.TitleID != "firmware" {
			return "", fmt.Errorf("firmware request has invalid title_id %q", req.TitleID)
		}
	default:
		return "", fmt.Errorf("unsupported job kind %q", kind)
	}
	if req.Update.Version == "" {
		return "", errors.New("update missing version")
	}
	parsedURL, err := url.Parse(req.Update.URL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return "", fmt.Errorf("update has invalid HTTP(S) URL %q", req.Update.URL)
	}
	q.mu.Lock()
	storage := q.storage
	if storage.LibraryDir == "" {
		storage.LibraryDir = q.libraryDir
	}
	q.mu.Unlock()
	if kind == KindFirmware {
		region := strings.ToLower(strings.TrimSpace(req.Region))
		if region == "" || layout.CleanName(region) != region || strings.ContainsAny(region, `/\\`) {
			return "", fmt.Errorf("invalid firmware region %q", req.Region)
		}
		rel, err := layout.FirmwareRelative(req.Update.Version, req.Update.URL, req.FirmwareType)
		if err != nil {
			return "", err
		}
		destination := filepath.Join(storage.FirmwareRoot(req.Mode), region, rel)
		if err := config.RejectLinks(destination); err != nil {
			return "", err
		}
		return destination, nil
	}
	titleRoot := storage.TitleRoot(req.Mode)
	name := layout.GameTitle(titleRoot, req.Mode, req.TitleID)
	if name == "" {
		name = req.TitleName
	}
	var dir string
	if q.titleActive(req.Mode, req.TitleID) {
		// Renaming the folder would move files a running job is writing.
		dir, err = layout.TitleDir(titleRoot, req.TitleID, name)
	} else {
		dir, err = layout.PlaceTitleDir(titleRoot, req.TitleID, name, q.renamer())
	}
	if err != nil {
		return "", err
	}
	rel, err := layout.PackageRelative(req.Update.Version, req.Update.URL, kind == KindTitleUpdateDRMFree)
	if err != nil {
		return "", err
	}
	destination := filepath.Join(dir, rel)
	if err := config.RejectLinks(destination); err != nil {
		return "", err
	}
	return destination, nil
}

// SetRenamer replaces os.Rename for renaming title folders.
func (q *Queue) SetRenamer(rename func(from, to string) error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.rename = rename
}

func (q *Queue) renamer() func(from, to string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.rename != nil {
		return q.rename
	}
	return os.Rename
}

func (q *Queue) archiveRoot(j *Job) string {
	q.mu.Lock()
	storage := q.storage
	if storage.LibraryDir == "" {
		storage.LibraryDir = q.libraryDir
	}
	q.mu.Unlock()
	if j.Kind == KindFirmware {
		return storage.FirmwareRoot(j.Mode)
	}
	return storage.TitleRoot(j.Mode)
}

func (q *Queue) titleActive(mode, titleID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, job := range q.jobs {
		if job.Mode == mode && job.TitleID == titleID && isActiveJobState(job.State) {
			return true
		}
	}
	return false
}

func verifySize(path string, expected int64) error {
	if expected <= 0 {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat for size: %w", err)
	}
	if info.Size() != expected {
		return fmt.Errorf("size mismatch: got %d, want %d", info.Size(), expected)
	}
	return nil
}

// verifyFull checks the SHA-1 of the whole file; an empty expectedSHA1 skips
// the check.
func verifyFull(path, expectedSHA1 string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open for verify: %w", err)
	}
	defer f.Close()

	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if expectedSHA1 != "" && !strings.EqualFold(got, expectedSHA1) {
		return "", fmt.Errorf("sha1 mismatch: got %s, want %s", got, expectedSHA1)
	}
	return got, nil
}

// verifyPS3 checks the SHA-1 of all but the trailing digest; an empty
// expectedSHA1 skips the check.
func verifyPS3(path, expectedSHA1 string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open for verify: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("stat: %w", err)
	}
	if info.Size() < ps3TrailerBytes {
		return "", fmt.Errorf("file too small: %d bytes", info.Size())
	}

	whole, h := sha1.New(), sha1.New()
	if _, err := io.CopyN(io.MultiWriter(whole, h), f, info.Size()-ps3TrailerBytes); err != nil {
		return "", fmt.Errorf("hash: %w", err)
	}
	if _, err := io.Copy(whole, f); err != nil {
		return "", fmt.Errorf("hash: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if expectedSHA1 != "" && !strings.EqualFold(got, expectedSHA1) {
		return "", fmt.Errorf("sha1 mismatch: got %s, want %s", got, expectedSHA1)
	}
	return hex.EncodeToString(whole.Sum(nil)), nil
}
