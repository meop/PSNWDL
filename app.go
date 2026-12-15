package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"PSNWDL/internal/activity"
	"PSNWDL/internal/config"
	"PSNWDL/internal/downloads"
	"PSNWDL/internal/jobs"
	"PSNWDL/internal/layout"
	"PSNWDL/internal/library"
	"PSNWDL/internal/pkg"
	"PSNWDL/internal/psn"
	"PSNWDL/internal/rpcs3"
	"PSNWDL/internal/watch"
)

// EventRPCS3Changed reports that games.yml ("games") or dev_hdd0/game
// ("hdd0") changed on disk.
const EventRPCS3Changed = "rpcs3:changed"

// watchDelay is how long a watched path must be quiet before its change is
// reported, so a burst of writes (a copy, an install) is one refresh.
const watchDelay = 500 * time.Millisecond

// psnClient is the subset of psn.Client that App uses; tests substitute a fake.
type psnClient interface {
	LookupPS3(ctx context.Context, tid string) (*psn.Title, error)
	LookupPS3WithDRMFree(ctx context.Context, tid string, includeDRMFree bool) (*psn.Title, error)
	LookupPS4(ctx context.Context, tid string) (*psn.Title, error)
	LookupVita(ctx context.Context, tid string) (*psn.Title, error)
	LookupPS3Firmware(ctx context.Context) (*psn.FirmwareList, error)
	LookupPS4Firmware(ctx context.Context) (*psn.FirmwareList, error)
	LookupPS5Firmware(ctx context.Context) (*psn.FirmwareList, error)
	LookupVitaFirmware(ctx context.Context) (*psn.FirmwareList, error)
}

type App struct {
	ctx      context.Context
	wailsApp *application.App
	cfg      *config.Config
	cfgPath  string
	psn      psnClient
	jobs     *jobs.Queue
	activity *activity.Sink
	watcher  *watch.Watcher

	// cfgMu serializes applying a new config.
	cfgMu sync.RWMutex
	// installMu serializes PKG installs, so a title's versions are never
	// extracted by two installs at once.
	installMu sync.Mutex

	// newPSN builds the PSN client from network settings; tests replace it.
	newPSN func(config.Network, *activity.Sink) psnClient
}

func NewApp(wailsApp *application.App) *App {
	return &App{
		wailsApp: wailsApp,
		newPSN: func(net config.Network, act *activity.Sink) psnClient {
			return psn.NewClient(net, act)
		},
	}
}

func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx

	path, err := config.ConfigPath()
	if err != nil {
		log.Printf("config path: %v", err)
		a.cfg = config.Default()
	} else {
		a.cfgPath = path
		cfg, loadErr := config.Load(path)
		if loadErr != nil {
			log.Printf("config load: %v", loadErr)
			a.cfg = config.Default()
		} else {
			a.cfg = cfg
		}
	}

	emitter := &wailsEmitter{
		app: a.wailsApp,
		onJobDone: func() {
			go a.emitDownloadLibrary()
		},
	}
	a.activity = activity.NewSink(emitter)
	if err := validateArchiveConfig(a.cfg); err != nil {
		return err
	}
	if err := ensureConfigLibraryDir(a.cfg); err != nil {
		log.Printf("library dir: %v", err)
	}
	a.psn = a.newPSN(a.cfg.Network, a.activity)
	a.jobs = jobs.NewQueue(a.cfg.Network, a.cfg.Storage.LibraryDir, emitter, a.activity)
	a.jobs.SetStorage(a.cfg.Storage)
	watcher, err := watch.New(watchDelay, a.onWatchedChange)
	if err != nil {
		log.Printf("file watcher: %v", err)
	} else {
		a.watcher = watcher
		a.watchConfiguredPaths(a.cfg)
		a.jobs.SetRenamer(func(from, to string) error {
			return watcher.Unwatched(from, func() error { return os.Rename(from, to) })
		})
	}
	return nil
}

// ServiceShutdown stops watching files.
func (a *App) ServiceShutdown() error {
	if a.watcher != nil {
		return a.watcher.Close()
	}
	return nil
}

// watchConfiguredPaths follows config, each effective archive root, and RPCS3 data.
func (a *App) watchConfiguredPaths(cfg *config.Config) {
	if a.watcher == nil {
		return
	}
	targets := []watch.Target{
		// <title ID>/PARAM.SFO holds the installed version.
		{Kind: "hdd0", Root: cfg.RPCS3.HDD0Game, Depth: 1},
	}
	for _, root := range cfg.Storage.Roots() {
		targets = append(targets, watch.Target{Kind: "library", Root: root, Depth: 4})
	}
	if a.cfgPath != "" {
		targets = append(targets, watch.Target{Kind: "config", Root: filepath.Dir(a.cfgPath), Name: filepath.Base(a.cfgPath)})
	}
	if gamesYML := gamesYMLPathFor(cfg); gamesYML != "" {
		targets = append(targets, watch.Target{Kind: "games", Root: filepath.Dir(gamesYML), Name: filepath.Base(gamesYML)})
	}
	a.watcher.Set(targets)
}

func (a *App) onWatchedChange(kind string) {
	switch kind {
	case "library":
		a.emitDownloadLibrary()
	case "games", "hdd0":
		a.wailsApp.Event.Emit(EventRPCS3Changed, kind)
	case "config":
		a.reloadConfigFile()
	}
}

// reloadConfigFile applies config.toml after an outside edit. The app's own
// saves read back unchanged and do nothing.
func (a *App) reloadConfigFile() {
	if _, err := os.Stat(a.cfgPath); err != nil {
		return
	}
	next, err := config.Load(a.cfgPath)
	if err != nil {
		a.activity.Warnf("library", "Ignored an edit to %s: %v", a.cfgPath, err)
		return
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if reflect.DeepEqual(*next, *a.cfg) {
		return
	}
	if err := validateArchiveConfig(next); err != nil {
		a.activity.Warnf("library", "Ignored invalid storage settings: %v", err)
		return
	}
	if err := ensureConfigLibraryDir(next); err != nil {
		a.activity.Warnf("library", "Ignored an edit to %s: %v", a.cfgPath, err)
		return
	}
	a.activity.Infof("library", "Applied settings changed in %s", a.cfgPath)
	a.applyConfig(next)
}

// runtimeSettings returns one immutable configuration/client snapshot. No lock
// is held during filesystem or network work.
func (a *App) runtimeSettings() (*config.Config, psnClient) {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	if a.cfg == nil {
		return config.Default(), a.psn
	}
	return a.cfg, a.psn
}

func (a *App) GetConfig() config.Config {
	cfg, _ := a.runtimeSettings()
	copy := *cfg
	copy.Storage.Platforms = maps.Clone(cfg.Storage.Platforms)
	return copy
}

func (a *App) ConfigFilePath() string { return a.cfgPath }

func (a *App) PickDirectory(title, defaultDirectory string) (string, error) {
	cfg, _ := a.runtimeSettings()
	if defaultDirectory == "" {
		defaultDirectory = cfg.Storage.LibraryDir
	}
	defaultDirectory = existingDirectory(defaultDirectory)
	dialog := a.wailsApp.Dialog.OpenFile().
		SetTitle(title).
		SetDirectory(defaultDirectory).
		CanChooseFiles(false).
		CanChooseDirectories(true)
	if window := a.wailsApp.Window.Current(); window != nil {
		dialog.AttachToWindow(window)
	}
	return dialog.PromptForSingleSelection()
}

func (a *App) PickGamesYML(defaultDirectory string) (string, error) {
	defaultDirectory = existingDirectory(defaultDirectory)
	dialog := a.wailsApp.Dialog.OpenFile().
		SetTitle("Select RPCS3 games.yml").
		SetDirectory(defaultDirectory).
		CanChooseFiles(true).
		CanChooseDirectories(false).
		AddFilter("YAML files (*.yml;*.yaml)", "*.yml;*.yaml").
		AddFilter("All files (*.*)", "*.*")
	if window := a.wailsApp.Window.Current(); window != nil {
		dialog.AttachToWindow(window)
	}
	return dialog.PromptForSingleSelection()
}

func (a *App) ValidateSettingsPath(kind, path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("path is required")
	}

	switch kind {
	case "storage":
		if !filepath.IsAbs(path) {
			return fmt.Errorf("download folder must be an absolute path")
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return fmt.Errorf("path must be a folder")
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	case "library":
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("path must be an existing library folder")
		}
		if !info.IsDir() {
			return fmt.Errorf("path must be a folder")
		}
		return nil
	case "games_yml":
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("path must be an existing games.yml file")
		}
		if info.IsDir() {
			return fmt.Errorf("path must be a games.yml file")
		}
		if !strings.EqualFold(filepath.Base(filepath.Clean(path)), "games.yml") {
			return fmt.Errorf("path must end with games.yml")
		}
		return nil
	case "hdd0_game":
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("path must be an existing dev_hdd0/game folder")
		}
		if !info.IsDir() {
			return fmt.Errorf("path must be a folder")
		}
		cleanPath := filepath.Clean(path)
		if !strings.EqualFold(filepath.Base(cleanPath), "game") ||
			!strings.EqualFold(filepath.Base(filepath.Dir(cleanPath)), "dev_hdd0") {
			return fmt.Errorf("path must end with dev_hdd0%cgame", filepath.Separator)
		}
		return nil
	default:
		return fmt.Errorf("unknown path kind %q", kind)
	}
}

func existingDirectory(path string) string {
	if path == "" {
		return ""
	}
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			return path
		}
		return filepath.Dir(path)
	}
	for {
		parent := filepath.Dir(path)
		if parent == path || parent == "." {
			return ""
		}
		if info, err := os.Stat(parent); err == nil && info.IsDir() {
			return parent
		}
		path = parent
	}
}

// pathChanged reports whether next is a non-empty path different from current.
func pathChanged(next, current string) bool {
	next = strings.TrimSpace(next)
	return next != "" && next != strings.TrimSpace(current)
}

func ensureConfigLibraryDir(cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	if strings.TrimSpace(cfg.Storage.LibraryDir) == "" {
		libraryDir, err := config.DefaultLibraryDir()
		if err != nil {
			return fmt.Errorf("resolve default library dir: %w", err)
		}
		cfg.Storage.LibraryDir = libraryDir
	}
	if err := os.MkdirAll(cfg.Storage.LibraryDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", cfg.Storage.LibraryDir, err)
	}
	return nil
}

// SaveConfig persists config and applies runtime settings to active clients.
func (a *App) SaveConfig(next *config.Config) error {
	if next == nil {
		return fmt.Errorf("config is nil")
	}
	if a.cfgPath == "" {
		return fmt.Errorf("config path not initialized")
	}
	// Own the incoming value: callers can keep editing their settings object.
	owned := *next
	owned.Storage.Platforms = maps.Clone(next.Storage.Platforms)
	next = &owned
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if next.Storage.LibraryDir == "" {
		libraryDir, err := config.DefaultLibraryDir()
		if err != nil {
			return fmt.Errorf("resolve default library dir: %w", err)
		}
		next.Storage.LibraryDir = libraryDir
	}
	// Only changed paths are validated, so a stored path that has since
	// disappeared does not block saving anything else.
	if pathChanged(next.RPCS3.GamesYML, a.cfg.RPCS3.GamesYML) {
		if err := a.ValidateSettingsPath("games_yml", next.RPCS3.GamesYML); err != nil {
			return err
		}
	}
	if pathChanged(next.RPCS3.HDD0Game, a.cfg.RPCS3.HDD0Game) {
		if err := a.ValidateSettingsPath("hdd0_game", next.RPCS3.HDD0Game); err != nil {
			return err
		}
	}
	if strings.TrimSpace(next.Storage.LibraryDir) != strings.TrimSpace(a.cfg.Storage.LibraryDir) {
		if err := a.ValidateSettingsPath("library", next.Storage.LibraryDir); err != nil {
			return err
		}
	} else if err := ensureConfigLibraryDir(next); err != nil {
		return err
	}
	if err := validateArchiveConfig(next); err != nil {
		return err
	}
	if err := config.Save(a.cfgPath, next); err != nil {
		return err
	}
	a.applyConfig(next)
	return nil
}

// applyConfig makes next the running config. The caller holds a.cfgMu.
func (a *App) applyConfig(next *config.Config) {
	a.cfg = next
	a.wailsApp.Event.Emit("config:updated", *a.cfg)
	a.psn = a.newPSN(a.cfg.Network, a.activity)
	a.jobs.SetStorage(a.cfg.Storage)
	a.jobs.SetNetwork(a.cfg.Network)
	a.watchConfiguredPaths(a.cfg)
	go a.emitDownloadLibrary()
}

func (a *App) ActivityLog() []activity.Entry {
	return a.activity.GetEntries()
}

func (a *App) ClearActivityLog() {
	a.activity.Clear()
}

func (a *App) ClearActivityLogScope(scope string) {
	a.activity.ClearScope(scope)
}

func (a *App) SearchPS3(tid string, includeDRMFree bool) (*psn.Title, error) {
	_, client := a.runtimeSettings()
	return client.LookupPS3WithDRMFree(a.ctx, tid, includeDRMFree)
}

func (a *App) SearchPS4(tid string) (*psn.Title, error) {
	_, client := a.runtimeSettings()
	return client.LookupPS4(a.ctx, tid)
}

func (a *App) SearchVita(tid string) (*psn.Title, error) {
	_, client := a.runtimeSettings()
	return client.LookupVita(a.ctx, tid)
}

// ListFirmware fetches the region-fanned firmware list for the given mode.
// Modes: "ps3" | "ps4" | "ps5" | "psvita".
func (a *App) ListFirmware(mode string) (*psn.FirmwareList, error) {
	_, client := a.runtimeSettings()
	switch mode {
	case "ps3":
		return client.LookupPS3Firmware(a.ctx)
	case "ps4":
		return client.LookupPS4Firmware(a.ctx)
	case "ps5":
		return client.LookupPS5Firmware(a.ctx)
	case "psvita":
		return client.LookupVitaFirmware(a.ctx)
	default:
		return nil, fmt.Errorf("unknown mode %q", mode)
	}
}

func (a *App) EnqueueDownload(req jobs.Request) (string, error) {
	return a.jobs.Enqueue(a.ctx, req)
}

func (a *App) CancelJob(id string) error { return a.jobs.Cancel(id) }
func (a *App) PauseJob(id string) error  { return a.jobs.Pause(id) }
func (a *App) ResumeJob(id string) error { return a.jobs.Resume(id) }
func (a *App) RetryJob(id string) error  { return a.jobs.Retry(a.ctx, id) }

func (a *App) ListJobs() []jobs.Job { return a.jobs.List() }

// DefaultArchiveRoots returns each platform's title and firmware folders under
// libraryDir, written with this system's path separator.
func (a *App) DefaultArchiveRoots(libraryDir string) map[string]config.PlatformStorage {
	storage := config.Storage{LibraryDir: libraryDir}
	roots := make(map[string]config.PlatformStorage, len(config.Modes))
	for _, mode := range config.Modes {
		roots[mode] = config.PlatformStorage{TitleUpdatesDir: storage.TitleRoot(mode), FirmwareDir: storage.FirmwareRoot(mode)}
	}
	return roots
}

func (a *App) ListDownloadLibrary() ([]downloads.Title, error) {
	cfg, _ := a.runtimeSettings()
	return downloads.ScanStorage(cfg.Storage)
}

// AutoDetectGamesYML returns the first detected RPCS3 games.yml path on this
// system, or empty string if none of the common locations exist.
func (a *App) AutoDetectGamesYML() string {
	return rpcs3.FindGamesYML()
}

// ListRPCS3Library returns registered games with an available game folder.
func (a *App) ListRPCS3Library() ([]rpcs3.Entry, error) {
	path := a.gamesYMLPath()
	if path == "" {
		return []rpcs3.Entry{}, fmt.Errorf("Game list is not configured")
	}
	entries, err := rpcs3.ParseGamesYML(path)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(entries, func(entry rpcs3.Entry) bool { return !entry.FolderExists() }), nil
}

// gamesYMLPath is the configured games.yml, or the detected one when none is
// configured.
func (a *App) gamesYMLPath() string {
	cfg, _ := a.runtimeSettings()
	return gamesYMLPathFor(cfg)
}

func gamesYMLPathFor(cfg *config.Config) string {
	if path := strings.TrimSpace(cfg.RPCS3.GamesYML); path != "" {
		return path
	}
	return rpcs3.FindGamesYML()
}

// RefreshEmulatorRowsPS3 updates cached rows from local files.
func (a *App) RefreshEmulatorRowsPS3(rows []library.Row) []library.Row {
	cfg, _ := a.runtimeSettings()
	for i, row := range rows {
		entry := rpcs3.Entry{TitleID: row.TitleID, InstallDir: row.InstallDir}
		rows[i] = library.RefreshTitlePS3(row, entry, cfg.Storage.LibraryDir, cfg.RPCS3.HDD0Game, cfg.Storage)
	}
	return rows
}

// ReconcileTitlePS3 resolves the server state of one already-parsed RPCS3 row.
func (a *App) ReconcileTitlePS3(entry rpcs3.Entry) library.Row {
	cfg, client := a.runtimeSettings()
	row := library.ReconcileTitlePS3(a.ctx, entry, client, cfg.Storage.LibraryDir, cfg.RPCS3.HDD0Game, cfg.Storage)
	if row.Status == library.StatusUnreachable {
		a.activity.Warnf("library", "%s: reconcile failed (%s)", row.TitleID, row.Error)
	}
	return row
}

// SyncTitlePS3 queues updates still needed by one RPCS3 title.
func (a *App) SyncTitlePS3(entry rpcs3.Entry) ([]string, error) {
	return a.syncRPCS3Title(entry)
}

// SyncAllPS3 queues missing packages for the loaded titles.
func (a *App) SyncAllPS3(entries []rpcs3.Entry) ([]string, error) {
	jobIDs := []string{}
	for _, entry := range entries {
		ids, syncErr := a.syncRPCS3Title(entry)
		if syncErr != nil {
			a.activity.Warnf("library", "%s sync failed: %v", entry.TitleID, syncErr)
			continue
		}
		jobIDs = append(jobIDs, ids...)
	}
	return jobIDs, nil
}

func (a *App) syncRPCS3Title(entry rpcs3.Entry) ([]string, error) {
	cfg, client := a.runtimeSettings()
	if err := psn.ValidateTitleID(entry.TitleID); err != nil {
		return nil, err
	}
	title, err := client.LookupPS3(a.ctx, entry.TitleID)
	if err != nil {
		return nil, err
	}
	if len(title.Updates) == 0 {
		return []string{}, nil
	}
	updates, err := library.NeededUpdatesPS3(entry, cfg.RPCS3.HDD0Game, title.Updates)
	if err != nil {
		return nil, err
	}
	if len(updates) == 0 {
		return []string{}, nil
	}
	plan, err := library.PlanTitleSync(cfg.Storage.LibraryDir, "ps3", entry.TitleID, updates, cfg.Storage)
	if err != nil {
		return nil, err
	}
	jobIDs := make([]string, 0, len(plan.Missing))
	for _, update := range plan.Missing {
		jobID, err := a.EnqueueDownload(jobs.Request{
			TitleID:   entry.TitleID,
			TitleName: title.Name,
			Mode:      "ps3",
			Update:    update,
		})
		if err != nil {
			return jobIDs, err
		}
		jobIDs = append(jobIDs, jobID)
	}
	a.activity.Infof("library", "%s: queued %d update %s", entry.TitleID, len(jobIDs), packageWord(len(jobIDs)))
	return jobIDs, nil
}

// OpenFolder opens path, which may start with ~, in the system's file manager.
func (a *App) OpenFolder(path string) error {
	cmd, err := folderCommand(runtime.GOOS, path)
	if err != nil {
		return err
	}
	return cmd.Start()
}

// folderCommand resolves path and returns the file-manager command for goos,
// without starting it.
func folderCommand(goos, path string) (*exec.Cmd, error) {
	absPath := path
	if !filepath.IsAbs(path) {
		if strings.HasPrefix(path, "~") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("resolve home dir: %w", err)
			}
			absPath = filepath.Join(home, path[1:])
		} else {
			// Relative paths are relative to the home dir, like ~ paths.
			home, err := os.UserHomeDir()
			if err == nil {
				absPath = filepath.Join(home, path)
			}
		}
	}

	switch goos {
	case "windows":
		return exec.Command("explorer", absPath), nil
	case "darwin":
		return exec.Command("open", absPath), nil
	default: // linux, *bsd, etc.
		return exec.Command("xdg-open", absPath), nil
	}
}

// PendingLibraryPKGsPS3 returns, per title ID, the number of Library PKGs
// newer than the playable versions of the registered RPCS3 games.
func (a *App) PendingLibraryPKGsPS3() (map[string]int, error) {
	pkgs, err := a.pendingLibraryPKGsPS3()
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, pkgInfo := range pkgs {
		counts[pkgInfo.TitleID]++
	}
	return counts, nil
}

// InstallLibraryPKGsPS3 installs newer Library packages for registered games.
func (a *App) InstallLibraryPKGsPS3() (int, error) {
	return a.installPendingPKGs("")
}

// InstallTitlePKGsPS3 is InstallLibraryPKGsPS3 for one title.
func (a *App) InstallTitlePKGsPS3(tid string) (int, error) {
	if err := psn.ValidateTitleID(tid); err != nil {
		return 0, err
	}
	return a.installPendingPKGs(tid)
}

// installPendingPKGs installs the pending Library PKGs of titleID, or of
// every title when titleID is empty.
func (a *App) installPendingPKGs(titleID string) (int, error) {
	cfg, _ := a.runtimeSettings()
	a.installMu.Lock()
	defer a.installMu.Unlock()
	pkgs, err := a.pendingLibraryPKGsWithConfig(cfg, titleID)
	if err != nil {
		return 0, err
	}
	if len(pkgs) == 0 {
		return 0, nil
	}

	hdd0Game := cfg.RPCS3.HDD0Game
	groups := pkg.OrderForBatchInstall(pkgs)
	installed := 0
	var installErr error
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		titleID := group[0].TitleID
		a.activity.Infof("pkg", "Installing %d stored %s for %s", len(group), packageWord(len(group)), titleID)
		for _, pkgInfo := range group {
			a.activity.Infof("pkg", "Installing %s v%s", pkgInfo.Title, pkgInfo.AppVer)
			info, extractErr := pkg.Extract(pkgInfo.Path, hdd0Game)
			if extractErr != nil {
				a.activity.Errorf("pkg", "Failed to install %s v%s: %v (skipping remaining versions for this title)", pkgInfo.Title, pkgInfo.AppVer, extractErr)
				if installErr == nil {
					installErr = fmt.Errorf("install %s v%s: %w", pkgInfo.TitleID, pkgInfo.AppVer, extractErr)
				}
				break
			}
			installed++
			a.activity.Infof("pkg", "Successfully installed %s v%s to %s", pkgInfo.Title, pkgInfo.AppVer, filepath.Join(hdd0Game, info.TitleID))
		}
	}
	a.activity.Infof("pkg", "Installation complete: %d %s installed", installed, packageWord(installed))
	return installed, installErr
}

func (a *App) pendingLibraryPKGsPS3() ([]pkg.DiscoveredPKG, error) {
	cfg, _ := a.runtimeSettings()
	return a.pendingLibraryPKGsWithConfig(cfg, "")
}

func (a *App) pendingLibraryPKGsWithConfig(cfg *config.Config, titleID string) ([]pkg.DiscoveredPKG, error) {
	hdd0Game := strings.TrimSpace(cfg.RPCS3.HDD0Game)
	if hdd0Game == "" {
		return nil, fmt.Errorf("Game packages folder is not configured")
	}
	var pending []pkg.DiscoveredPKG
	path := gamesYMLPathFor(cfg)
	if path == "" {
		return pending, nil
	}
	entries, err := rpcs3.ParseGamesYML(path)
	if err != nil {
		return nil, err
	}
	titleRoot := cfg.Storage.TitleRoot("ps3")
	var scanErrors []error
	foundPackage := false
	for _, entry := range entries {
		if titleID != "" && entry.TitleID != titleID {
			continue
		}
		if psn.ValidateTitleID(entry.TitleID) != nil || !entry.FolderExists() {
			continue
		}
		current, err := library.CurrentVersionPS3(entry, hdd0Game)
		if err != nil {
			scanErrors = append(scanErrors, fmt.Errorf("read installed version for %s: %w", entry.TitleID, err))
			continue
		}
		folder, err := layout.TitleDir(titleRoot, entry.TitleID, "")
		if err != nil {
			scanErrors = append(scanErrors, err)
			continue
		}
		packages, err := pkg.DiscoverPKGs(folder)
		if err != nil && !os.IsNotExist(err) {
			scanErrors = append(scanErrors, err)
		}
		seen := make(map[string]bool)
		for _, item := range packages {
			if item.TitleID != entry.TitleID {
				continue
			}
			foundPackage = true
			if library.PackageNeedsInstall(item.AppVer, current) && !seen[item.AppVer] {
				seen[item.AppVer] = true
				pending = append(pending, item)
			}
		}
	}
	if err := errors.Join(scanErrors...); err != nil {
		if !foundPackage {
			return nil, fmt.Errorf("read stored packages: %w", err)
		}
		a.activity.Warnf("pkg", "Stored package could not be read: %v", err)
	}
	return pending, nil
}

func (a *App) emitDownloadLibrary() {
	cfg, _ := a.runtimeSettings()
	if a.ctx == nil || cfg == nil {
		return
	}

	titles, err := downloads.ScanStorage(cfg.Storage)
	if err != nil {
		a.wailsApp.Event.Emit("downloads:error", err.Error())
		return
	}
	a.wailsApp.Event.Emit("downloads:updated", titles)
}

// wailsEmitter adapts Wails application events to the jobs.Emitter shape.
type wailsEmitter struct {
	app       *application.App
	onJobDone func()
}

func (e *wailsEmitter) Emit(event string, data any) {
	if e.app != nil {
		e.app.Event.Emit(event, data)
	}
	if event == jobs.EventJobState && e.onJobDone != nil {
		if job, ok := data.(jobs.Job); ok && job.State == jobs.StateDone {
			e.onJobDone()
		}
	}
}

func packageWord(count int) string {
	if count == 1 {
		return "package"
	}
	return "packages"
}

// Apply the same separation checks to startup, external edits and GUI saves.
func validateArchiveConfig(cfg *config.Config) error {
	if err := cfg.Storage.Validate(); err != nil {
		return err
	}
	for _, root := range cfg.Storage.Roots() {
		gamePackages := strings.TrimSpace(cfg.RPCS3.HDD0Game)
		if gamePackages != "" && (config.Within(root, gamePackages) || config.Within(gamePackages, root)) {
			return fmt.Errorf("update folder overlaps Game packages: %s", root)
		}
		if gameList := strings.TrimSpace(cfg.RPCS3.GamesYML); gameList != "" && config.Within(root, gameList) {
			return fmt.Errorf("update folder contains Game list: %s", root)
		}
	}
	return nil
}
