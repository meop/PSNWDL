package jobs

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"PSNWDL/internal/activity"
	"PSNWDL/internal/config"
	"PSNWDL/internal/pkg/pkgtest"
	"PSNWDL/internal/psn"
)

type recordingEmitter struct {
	mu     stdsync.Mutex
	events []recordedEvent
}

type recordedEvent struct {
	name string
	data any
}

func (r *recordingEmitter) Emit(name string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recordedEvent{name, data})
}

func (r *recordingEmitter) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	for i, e := range r.events {
		out[i] = e.name
	}
	return out
}

func setHomeDir(t *testing.T, tmpDir string) {
	t.Helper()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)
}

func waitForTerminal(t *testing.T, q *Queue, id string, timeout time.Duration) JobState {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, j := range q.List() {
			if j.ID != id {
				continue
			}
			switch j.State {
			case StateDone, StateFailed, StateCanceled:
				return j.State
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach terminal state in %s", id, timeout)
	return ""
}

func TestEnqueue_HappyPath(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	body := make([]byte, 256)
	for i := range body {
		body[i] = byte(i)
	}
	trailer := make([]byte, ps3TrailerBytes)
	full := append(append([]byte{}, body...), trailer...)

	h := sha1.New()
	h.Write(body)
	expectedHash := hex.EncodeToString(h.Sum(nil))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(full)
	}))
	defer server.Close()

	emitter := &recordingEmitter{}
	act := activity.NewSink(emitter)
	q := NewQueue(config.Network{ParallelDownloads: 1, VerifyTLS: true}, "", emitter, act)

	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update: psn.Update{
			Version: "01.05",
			URL:     server.URL + "/pkg",
			Size:    int64(len(full)),
			SHA1Sum: expectedHash,
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateDone {
		t.Fatalf("final state = %s, want done; events: %v", state, emitter.names())
	}

	expectedDest := filepath.Join(home, ".psnwdl", "library", "ps3", "@title", "[BCUS98114]", "[TU-1.05]", "pkg")
	got, err := os.ReadFile(expectedDest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if len(got) != len(full) {
		t.Errorf("dest size = %d, want %d", len(got), len(full))
	}

	if _, err := os.Stat(expectedDest + ".part"); !os.IsNotExist(err) {
		t.Errorf(".part file should have been renamed away: err=%v", err)
	}
}

func TestEnqueue_SHA1Mismatch(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	body := make([]byte, 128) // at least the 32-byte trailer

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()

	emitter := &recordingEmitter{}
	act := activity.NewSink(emitter)
	q := NewQueue(config.Network{ParallelDownloads: 1, VerifyTLS: true}, "", emitter, act)

	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update: psn.Update{
			Version: "01.00",
			URL:     server.URL + "/pkg",
			Size:    int64(len(body)),
			SHA1Sum: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateFailed {
		t.Fatalf("final state = %s, want failed", state)
	}
}

func TestEnqueue_PS4UsesFullFileSHA1(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	body := []byte("small ps4 package fixture")
	sum := sha1.Sum(body)
	expectedHash := hex.EncodeToString(sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()

	act := activity.NewSink(NoopEmitter{})
	q := NewQueue(config.Network{ParallelDownloads: 1, VerifyTLS: true}, "", NoopEmitter{}, act)

	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "CUSA00001",
		Mode:    "ps4",
		Update: psn.Update{
			Version: "01.00",
			URL:     server.URL + "/pkg",
			Size:    int64(len(body)),
			SHA1Sum: expectedHash,
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateDone {
		t.Fatalf("final state = %s, want done", state)
	}
}

func TestEnqueue_BadStatus(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	act := activity.NewSink(NoopEmitter{})
	q := NewQueue(config.Network{ParallelDownloads: 1, VerifyTLS: true}, "", NoopEmitter{}, act)
	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update: psn.Update{
			Version: "01.00",
			URL:     server.URL + "/missing",
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateFailed {
		t.Fatalf("final state = %s, want failed", state)
	}
}

func TestEnqueue_DownloadCanOutliveRequestTimeout(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	body := []byte("firmware payload")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(1100 * time.Millisecond)
		_, _ = w.Write(body)
	}))
	defer server.Close()

	act := activity.NewSink(NoopEmitter{})
	q := NewQueue(config.Network{
		ParallelDownloads: 1,
		TimeoutSeconds:    1,
		VerifyTLS:         true,
	}, "", NoopEmitter{}, act)

	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "firmware",
		Mode:    "ps3",
		Region:  "us",
		Kind:    KindFirmware,
		Update: psn.Update{
			Version: "4.93",
			URL:     server.URL + "/PS3UPDAT.PUP",
			Size:    int64(len(body)),
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	if state := waitForTerminal(t, q, id, 3*time.Second); state != StateDone {
		t.Fatalf("final state = %s, want done", state)
	}
}

func TestEnqueue_Validation(t *testing.T) {
	act := activity.NewSink(NoopEmitter{})
	q := NewQueue(config.Network{}, "", NoopEmitter{}, act)
	_, err := q.Enqueue(context.Background(), Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update:  psn.Update{Version: "01.00"}, // missing URL
	})
	if err == nil {
		t.Fatal("expected error for missing URL, got nil")
	}
}

func TestEnqueue_ReturnsExistingActiveJobForSameDestination(t *testing.T) {
	q := NewQueue(config.Network{}, t.TempDir(), NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	req := Request{
		TitleID: "firmware",
		Mode:    "ps3",
		Region:  "us",
		Kind:    KindFirmware,
		Update:  psn.Update{Version: "4.93", URL: "https://example.com/PS3UPDAT.PUP"},
	}
	dest, err := q.destinationPath(req)
	if err != nil {
		t.Fatalf("destinationPath: %v", err)
	}
	q.jobs["job-existing"] = &Job{
		ID:       "job-existing",
		DestPath: dest,
		State:    StateDownloading,
	}

	id, err := q.Enqueue(context.Background(), req)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if id != "job-existing" {
		t.Fatalf("id = %q, want existing job id", id)
	}
	if got := len(q.List()); got != 1 {
		t.Fatalf("job count = %d, want 1", got)
	}
}

func TestDestinationPath(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	q := NewQueue(config.Network{}, "", NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	got, err := q.destinationPath(Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update:  psn.Update{Version: "01.05", URL: "https://example.com/update.pkg"},
	})
	if err != nil {
		t.Fatalf("destinationPath: %v", err)
	}
	want := filepath.Join(home, ".psnwdl", "library", "ps3", "@title", "[BCUS98114]", "[TU-1.05]", "update.pkg")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDestinationPath_DRMFree(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	q := NewQueue(config.Network{}, "", NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	got, err := q.destinationPath(Request{
		TitleID: "NPEA00001",
		Mode:    "ps3",
		Kind:    KindTitleUpdateDRMFree,
		Update:  psn.Update{Version: "01.00", URL: "https://example.com/update.pkg"},
	})
	if err != nil {
		t.Fatalf("destinationPath: %v", err)
	}
	want := filepath.Join(home, ".psnwdl", "library", "ps3", "@title", "[NPEA00001]", "[TU-1.00]", "drm-free", "update.pkg")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDestinationPath_Firmware(t *testing.T) {
	home := t.TempDir()
	setHomeDir(t, home)

	q := NewQueue(config.Network{}, "", NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	got, err := q.destinationPath(Request{
		TitleID: "firmware",
		Mode:    "ps3",
		Region:  "us",
		Kind:    KindFirmware,
		Update:  psn.Update{Version: "4.93", URL: "https://example.com/PS3UPDAT.PUP"},
	})
	if err != nil {
		t.Fatalf("destinationPath: %v", err)
	}
	want := filepath.Join(home, ".psnwdl", "library", "ps3", "@firmware", "us", "[FW-4.93]", "PS3UPDAT.PUP")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResumeReleasesPausedReader(t *testing.T) {
	q := NewQueue(config.Network{}, "", NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	j := &Job{ID: "job-paused", State: StatePaused}
	pause := make(chan struct{})
	q.jobs[j.ID] = j
	q.pauses[j.ID] = pause

	if err := q.Resume(j.ID); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	select {
	case <-pause:
	case <-time.After(time.Second):
		t.Fatal("Resume did not release the paused reader")
	}
}

func TestCancelImmediatelyAfterEnqueue(t *testing.T) {
	q := NewQueue(config.Network{ParallelDownloads: 1}, t.TempDir(), NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	id, err := q.Enqueue(context.Background(), Request{
		TitleID: "BCUS98114",
		Mode:    "ps3",
		Update:  psn.Update{Version: "01.00", URL: "https://example.com/update.pkg"},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := q.Cancel(id); err != nil {
		t.Fatalf("immediate Cancel: %v", err)
	}
	if state := waitForTerminal(t, q, id, time.Second); state != StateCanceled {
		t.Fatalf("final state = %s, want canceled", state)
	}
}

func TestDownloadLimiterRejectsCanceledContext(t *testing.T) {
	limiter := newDownloadLimiter(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if limiter.Acquire(ctx) {
		t.Fatal("Acquire unexpectedly accepted a canceled context")
	}
	if limiter.active != 0 {
		t.Fatalf("active downloads = %d, want 0", limiter.active)
	}
}

func TestRetryFirmwarePreservesRegionAndType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	q := NewQueue(config.Network{}, t.TempDir(), NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	q.jobs["job-failed"] = &Job{
		ID:           "job-failed",
		TitleID:      "firmware",
		Mode:         "ps4",
		Region:       "us",
		Kind:         KindFirmware,
		FirmwareType: "Recovery",
		Update:       psn.Update{Version: "4.93", URL: server.URL + "/PS3UPDAT.PUP"},
		State:        StateFailed,
	}

	if err := q.Retry(context.Background(), "job-failed"); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	jobs := q.List()
	if len(jobs) != 2 {
		t.Fatalf("job count = %d, want 2", len(jobs))
	}
	for _, job := range jobs {
		if job.ID != "job-failed" && (job.Region != "us" || job.FirmwareType != "Recovery") {
			t.Fatalf("retried firmware region = %q, want us", job.Region)
		}
		if job.ID != "job-failed" {
			waitForTerminal(t, q, job.ID, time.Second)
		}
	}
}

func TestDestinationPathRejectsUnsafeInput(t *testing.T) {
	q := NewQueue(config.Network{}, t.TempDir(), NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	tests := []Request{
		{TitleID: "firmware", Mode: "ps4", Region: "us", Kind: KindFirmware, FirmwareType: "../outside", Update: psn.Update{Version: "13.52", URL: "https://example.com/PS4UPDATE.PUP"}},
		{TitleID: `..\\outside`, Mode: "ps3", Update: psn.Update{Version: "01.00", URL: "https://example.com/a.pkg"}},
		{TitleID: "BCUS98114", Mode: `..\\outside`, Update: psn.Update{Version: "01.00", URL: "https://example.com/a.pkg"}},
		{TitleID: "BCUS98114", Mode: "ps3", Kind: "unknown", Update: psn.Update{Version: "01.00", URL: "https://example.com/a.pkg"}},
		{TitleID: "firmware", Mode: "ps5", Kind: KindFirmware, Update: psn.Update{Version: "01.00", URL: "file:///tmp/a.pup"}},
		{TitleID: "firmware", Mode: "ps5", Region: `..\\outside`, Kind: KindFirmware, Update: psn.Update{Version: "01.00", URL: "https://example.com/a.pup"}},
	}
	for _, req := range tests {
		if _, err := q.destinationPath(req); err == nil {
			t.Errorf("destinationPath(%+v) unexpectedly succeeded", req)
		}
	}
}

// A failed replacement must not destroy a previously stored package, even
// when the queue retries. Only verified bytes may become a Library file.
func TestEnqueue_VerificationFailurePreservesExistingFile(t *testing.T) {
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("corrupted firmware payload"))
	}))
	defer server.Close()
	q := NewQueue(config.Network{ParallelDownloads: 1, Retries: 1}, root, NoopEmitter{}, activity.NewSink(NoopEmitter{}))
	req := Request{TitleID: "firmware", Mode: "ps3", Region: "us", Kind: KindFirmware,
		Update: psn.Update{Version: "4.93", URL: server.URL + "/PS3UPDAT.PUP", SHA1Sum: "deadbeef"}}
	dest, err := q.destinationPath(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("previous verified package")
	if err := os.WriteFile(dest, original, 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := q.Enqueue(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateFailed {
		t.Fatalf("state = %s", state)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(original) {
		t.Fatalf("stored file was replaced: %q, %v", got, err)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf("partial file remains: %v", err)
	}
}

type verificationGate struct {
	entered chan struct{}
	release chan struct{}
}

func (g *verificationGate) Emit(event string, data any) {
	if event == EventJobState && data.(Job).State == StateVerifying {
		close(g.entered)
		<-g.release
	}
}

func TestEnqueue_HidesUnverifiedFile(t *testing.T) {
	root := t.TempDir()
	body := []byte("firmware awaiting verification")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer server.Close()
	gate := &verificationGate{entered: make(chan struct{}), release: make(chan struct{})}
	var release stdsync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	defer unblock()
	q := NewQueue(config.Network{ParallelDownloads: 1}, root, gate, activity.NewSink(NoopEmitter{}))
	req := Request{TitleID: "firmware", Mode: "ps3", Region: "us", Kind: KindFirmware,
		Update: psn.Update{Version: "4.93", URL: server.URL + "/PS3UPDAT.PUP", Size: int64(len(body))}}
	dest, err := q.destinationPath(req)
	if err != nil {
		t.Fatal(err)
	}
	id, err := q.Enqueue(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not start")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Errorf("unverified destination is visible: %v", err)
	}
	parts, err := os.ReadDir(filepath.Dir(dest))
	if err != nil || len(parts) != 1 || !strings.HasSuffix(parts[0].Name(), ".part") {
		t.Fatalf("staged files: %v, %v", parts, err)
	}
	if got, err := os.ReadFile(filepath.Join(filepath.Dir(dest), parts[0].Name())); err != nil || string(got) != string(body) {
		t.Errorf("verification input is not staged: %q, %v", got, err)
	}
	unblock()
	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateDone {
		t.Fatalf("state = %s", state)
	}
}

func TestEnqueue_CancelDuringVerificationDoesNotPublish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("firmware"))
	}))
	defer server.Close()
	gate := &verificationGate{entered: make(chan struct{}), release: make(chan struct{})}
	var release stdsync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	defer unblock()
	q := NewQueue(config.Network{ParallelDownloads: 1}, t.TempDir(), gate, activity.NewSink(NoopEmitter{}))
	req := Request{TitleID: "firmware", Mode: "ps3", Region: "us", Kind: KindFirmware,
		Update: psn.Update{Version: "4.93", URL: server.URL + "/PS3UPDAT.PUP"}}
	dest, err := q.destinationPath(req)
	if err != nil {
		t.Fatal(err)
	}
	id, err := q.Enqueue(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not start")
	}
	if err := q.Cancel(id); err != nil {
		t.Fatal(err)
	}
	unblock()
	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateCanceled {
		t.Fatalf("state = %s", state)
	}
	for _, path := range []string{dest, dest + ".part"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("canceled file remains at %s: %v", path, err)
		}
	}
}

func TestEnqueue_PreservesDestinationCreatedDuringDownload(t *testing.T) {
	body := []byte("verified replacement")
	sum := sha1.Sum(body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer server.Close()
	gate := &verificationGate{entered: make(chan struct{}), release: make(chan struct{})}
	var release stdsync.Once
	unblock := func() { release.Do(func() { close(gate.release) }) }
	defer unblock()
	q := NewQueue(config.Network{ParallelDownloads: 1}, t.TempDir(), gate, activity.NewSink(NoopEmitter{}))
	req := Request{TitleID: "firmware", Mode: "ps3", Region: "us", Kind: KindFirmware,
		Update: psn.Update{Version: "4.93", URL: server.URL + "/PS3UPDAT.PUP", SHA1Sum: hex.EncodeToString(sum[:])}}
	dest, err := q.destinationPath(req)
	if err != nil {
		t.Fatal(err)
	}
	id, err := q.Enqueue(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not start")
	}
	if err := os.WriteFile(dest, []byte("existing package"), 0o644); err != nil {
		t.Fatal(err)
	}
	unblock()
	if state := waitForTerminal(t, q, id, 5*time.Second); state != StateFailed {
		t.Fatalf("state = %s", state)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "existing package" {
		t.Fatalf("existing package = %q, %v", got, err)
	}
}

func TestSonyArchiveDestinationsUseConfiguredRootsAndHumanNames(t *testing.T) {
	for _, test := range []struct{ mode, id, name, version, leaf, folder string }{
		{"ps3", "BCUS98114", "Game", "01.05", "original.pkg", "[TU-1.05]"},
		{"psvita", "PCSE00011", "Silent Hill: Book of Memories", "01.10", "server-name.pkg", "[TU-1.10]"},
		{"ps4", "CUSA00900", "Bloodborne", "01.12 part 2", "server-piece.pkg", "[TU-1.12]/[PART-2]"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			base := t.TempDir()
			storage := config.Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]config.PlatformStorage{
				test.mode: {TitleUpdatesDir: filepath.Join(base, "@title"), FirmwareDir: filepath.Join(base, "@firmware")},
			}}
			q := NewQueue(config.Network{}, storage.LibraryDir, NoopEmitter{}, activity.NewSink(nil))
			q.SetStorage(storage)
			got, err := q.destinationPath(Request{Mode: test.mode, TitleID: test.id, TitleName: test.name,
				Update: psn.Update{Version: test.version, URL: "https://sony.test/" + test.leaf}})
			wantName := strings.ReplaceAll(test.name, ":", " -") + " [" + test.id + "]"
			want := filepath.Join(storage.TitleRoot(test.mode), wantName, filepath.FromSlash(test.folder), test.leaf)
			if err != nil || got != want {
				t.Fatalf("path = %q, %v; want %q", got, err, want)
			}
			if _, err := os.Stat(storage.TitleRoot(test.mode)); !os.IsNotExist(err) {
				t.Fatalf("planning created a folder: %v", err)
			}
		})
	}
}

func TestSonyArchiveDestinationPrefersTheGameDumpTitle(t *testing.T) {
	base := t.TempDir()
	sfo := filepath.Join(base, "Dump [CUSA00900]", "sce_sys", "param.sfo")
	if err := os.MkdirAll(filepath.Dir(sfo), 0o755); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"TITLE_ID": "CUSA00900", "TITLE": "Bloodborne™", "CATEGORY": "gd"}
	if err := os.WriteFile(sfo, pkgtest.SFOFields(fields), 0o644); err != nil {
		t.Fatal(err)
	}
	storage := config.Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]config.PlatformStorage{
		"ps4": {TitleUpdatesDir: filepath.Join(base, "@title"), FirmwareDir: filepath.Join(base, "@firmware")},
	}}
	q := NewQueue(config.Network{}, storage.LibraryDir, NoopEmitter{}, activity.NewSink(nil))
	q.SetStorage(storage)
	got, err := q.destinationPath(Request{Mode: "ps4", TitleID: "CUSA00900", TitleName: "Bloodborne 1.12",
		Update: psn.Update{Version: "01.12", URL: "https://sony.test/piece.pkg"}})
	want := filepath.Join(base, "@title", "Bloodborne™ [CUSA00900]", "[TU-1.12]", "piece.pkg")
	if err != nil || got != want {
		t.Fatalf("path = %q, %v; want %q", got, err, want)
	}
}

func TestSonyArchiveDestinationRenamesAnOutOfDateFolder(t *testing.T) {
	base := t.TempDir()
	sfo := filepath.Join(base, "Dump [CUSA00900]", "sce_sys", "param.sfo")
	old := filepath.Join(base, "@title", "Bloodborne [CUSA00900]", "[TU-1.11]", "old.pkg")
	for _, dir := range []string{filepath.Dir(sfo), filepath.Dir(old)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fields := map[string]string{"TITLE_ID": "CUSA00900", "TITLE": "Bloodborne™", "CATEGORY": "gd"}
	if err := os.WriteFile(sfo, pkgtest.SFOFields(fields), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	storage := config.Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]config.PlatformStorage{
		"ps4": {TitleUpdatesDir: filepath.Join(base, "@title"), FirmwareDir: filepath.Join(base, "@firmware")},
	}}
	q := NewQueue(config.Network{}, storage.LibraryDir, NoopEmitter{}, activity.NewSink(nil))
	q.SetStorage(storage)
	request := Request{Mode: "ps4", TitleID: "CUSA00900", TitleName: "Bloodborne",
		Update: psn.Update{Version: "01.12", URL: "https://sony.test/piece.pkg"}}
	q.jobs["running"] = &Job{Mode: "ps4", TitleID: "CUSA00900", State: StateDownloading}
	if got, err := q.destinationPath(request); err != nil || !strings.Contains(got, "Bloodborne [CUSA00900]") {
		t.Fatalf("with a running job, path = %q, %v; want the existing folder", got, err)
	}
	delete(q.jobs, "running")
	got, err := q.destinationPath(request)
	folder := filepath.Join(base, "@title", "Bloodborne™ [CUSA00900]")
	if err != nil || got != filepath.Join(folder, "[TU-1.12]", "piece.pkg") {
		t.Fatalf("path = %q, %v", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "[TU-1.11]", "old.pkg")); err != nil || string(data) != "kept" {
		t.Fatalf("existing package not moved with its folder: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(old))); !os.IsNotExist(err) {
		t.Fatalf("old folder still present: %v", err)
	}
}
