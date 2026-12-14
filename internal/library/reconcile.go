package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	stdsync "sync"

	"PSNWDL/internal/config"
	"PSNWDL/internal/layout"
	"PSNWDL/internal/pkg"
	"PSNWDL/internal/psn"
	"PSNWDL/internal/rpcs3"
)

const reconcileConcurrency = 6

type Status string

const (
	StatusChecking       Status = "checking"
	StatusNoneDownloaded Status = "none_downloaded"
	StatusSomeDownloaded Status = "some_downloaded"
	StatusAllDownloaded  Status = "all_downloaded"
	StatusNone           Status = "none"
	StatusUpToDate       Status = "up_to_date"
	StatusUnreachable    Status = "unreachable"
)

// Row describes the updates still applicable to a registered RPCS3 title.
type Row struct {
	TitleID    string `json:"title_id"`
	Name       string `json:"name,omitempty"`
	InstallDir string `json:"install_dir"`
	// Missing is true when InstallDir no longer exists on disk.
	Missing         bool         `json:"missing"`
	Status          Status       `json:"status"`
	DownloadedCount int          `json:"downloaded_count"`
	UpdateCount     int          `json:"update_count"`
	Available       []psn.Update `json:"available,omitempty"`
	Error           string       `json:"error,omitempty"`
}

// SyncPlan is the exact difference between the server-advertised package set
// and one local title folder.
type SyncPlan struct {
	Missing         []psn.Update
	DownloadedCount int
	UpdateCount     int
}

// PSNLookup is the subset of psn.Client used by reconciliation.
type PSNLookup interface {
	LookupPS3(ctx context.Context, tid string) (*psn.Title, error)
}

func ReconcilePS3(ctx context.Context, entries []rpcs3.Entry, client PSNLookup, libraryRoot, hdd0Game string, storage ...config.Storage) []Row {
	if len(entries) == 0 {
		return []Row{}
	}

	rows := make([]Row, len(entries))
	sem := make(chan struct{}, reconcileConcurrency)
	var wg stdsync.WaitGroup

	for i, entry := range entries {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, entry rpcs3.Entry) {
			defer wg.Done()
			defer func() { <-sem }()
			rows[i] = reconcileOne(ctx, entry, client, libraryRoot, hdd0Game, storage...)
		}(i, entry)
	}
	wg.Wait()
	return rows
}

func ReconcileTitlePS3(ctx context.Context, entry rpcs3.Entry, client PSNLookup, libraryRoot, hdd0Game string, storage ...config.Storage) Row {
	return reconcileOne(ctx, entry, client, libraryRoot, hdd0Game, storage...)
}

// LocalTitle is the part of a Row read from local files only.
type LocalTitle struct {
	TitleID    string `json:"title_id"`
	Name       string `json:"name,omitempty"`
	InstallDir string `json:"install_dir"`
	Missing    bool   `json:"missing"`
}

// LocalTitlePS3 reads entry's name and install-folder state from disk.
func LocalTitlePS3(entry rpcs3.Entry, hdd0Game string) LocalTitle {
	return LocalTitle{
		TitleID:    entry.TitleID,
		InstallDir: entry.InstallDir,
		Missing:    !installDirExists(entry.InstallDir),
		// No fallback to the PSN name: a title RPCS3 can't label should show
		// the same way here.
		Name: localTitleName(entry, hdd0Game),
	}
}

func reconcileOne(ctx context.Context, entry rpcs3.Entry, client PSNLookup, libraryRoot, hdd0Game string, storage ...config.Storage) Row {
	row := Row{TitleID: entry.TitleID}

	title, err := client.LookupPS3(ctx, entry.TitleID)
	if err != nil {
		row.Status = StatusUnreachable
		row.Error = err.Error()
		return RefreshTitlePS3(row, entry, libraryRoot, hdd0Game, storage...)
	}

	row.Available = title.Updates
	return RefreshTitlePS3(row, entry, libraryRoot, hdd0Game, storage...)
}

// RefreshTitlePS3 reconciles cached Sony metadata with the current local files.
func RefreshTitlePS3(row Row, entry rpcs3.Entry, libraryRoot, hdd0Game string, storage ...config.Storage) Row {
	local := LocalTitlePS3(entry, hdd0Game)
	row.InstallDir, row.Missing, row.Name = local.InstallDir, local.Missing, local.Name
	// A failed Sony lookup has no metadata to refresh.
	if row.Status == StatusChecking || (row.Status == StatusUnreachable && row.Available == nil) {
		return row
	}
	row.DownloadedCount, row.UpdateCount, row.Error = 0, 0, ""
	if len(row.Available) == 0 {
		row.Status = StatusNone
		return row
	}
	updates, err := NeededUpdatesPS3(entry, hdd0Game, row.Available)
	if err != nil {
		row.Status, row.Error = StatusUnreachable, err.Error()
		return row
	}
	if len(updates) == 0 {
		row.Status = StatusUpToDate
		return row
	}
	plan, err := PlanTitleSync(libraryRoot, "ps3", entry.TitleID, updates, storage...)
	if err != nil {
		row.Status = StatusUnreachable
		row.Error = err.Error()
		return row
	}
	row.DownloadedCount = plan.DownloadedCount
	row.UpdateCount = plan.UpdateCount
	row.Status = statusForCounts(plan.DownloadedCount, plan.UpdateCount)
	return row
}

// localTitleName reads a title's name from the first readable local
// PARAM.SFO; TITLE is expected to be the same across an install's versions.
func localTitleName(entry rpcs3.Entry, hdd0Game string) string {
	candidates := make([]string, 0, 3)
	if entry.InstallDir != "" {
		candidates = append(candidates,
			filepath.Join(entry.InstallDir, "PARAM.SFO"),
			filepath.Join(entry.InstallDir, "PS3_GAME", "PARAM.SFO"),
		)
	}
	if hdd0Game != "" {
		candidates = append(candidates, filepath.Join(hdd0Game, entry.TitleID, "PARAM.SFO"))
	}

	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		info, err := pkg.ParseSFO(data)
		if err != nil || info.Title == "" {
			continue
		}
		return info.Title
	}
	return ""
}

// installDirExists reports whether installDir is an existing directory; an
// empty one is missing.
func installDirExists(installDir string) bool {
	if installDir == "" {
		return false
	}
	info, err := os.Stat(installDir)
	return err == nil && info.IsDir()
}

func statusForCounts(downloaded, total int) Status {
	switch {
	case total == 0:
		return StatusNone
	case downloaded == 0:
		return StatusNoneDownloaded
	case downloaded < total:
		return StatusSomeDownloaded
	default:
		return StatusAllDownloaded
	}
}

// NeededUpdatesPS3 keeps every advertised step newer than the playable version.
func NeededUpdatesPS3(entry rpcs3.Entry, hdd0Game string, available []psn.Update) ([]psn.Update, error) {
	version, err := CurrentVersionPS3(entry, hdd0Game)
	if err != nil {
		return nil, err
	}
	var needed []psn.Update
	for _, update := range available {
		if PackageNeedsInstall(update.Version, version) {
			needed = append(needed, update)
		}
	}
	return needed, nil
}

// PlanTitleSync compares exact expected filenames and sizes for an update set.
func PlanTitleSync(libraryRoot, mode, titleID string, updates []psn.Update, overrides ...config.Storage) (SyncPlan, error) {
	titleRoot := config.StorageFor(libraryRoot, overrides...).TitleRoot(mode)
	titleDir, err := layout.TitleDir(titleRoot, titleID, "")
	if err != nil {
		return SyncPlan{}, err
	}
	expected := make(map[string]psn.Update, len(updates))
	order := []string{}
	for _, update := range updates {
		rel, err := layout.PackageRelative(update.Version, update.URL, false)
		if err != nil {
			return SyncPlan{}, err
		}
		if previous, ok := expected[rel]; ok {
			if previous != update {
				return SyncPlan{}, fmt.Errorf("conflicting update path %s", rel)
			}
			continue
		}
		expected[rel] = update
		order = append(order, rel)
	}
	plan := SyncPlan{UpdateCount: len(expected)}
	present := make(map[string]bool)
	err = filepath.WalkDir(titleDir, func(path string, entry os.DirEntry, walkErr error) error {
		if os.IsNotExist(walkErr) && path == titleDir {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("linked library path: %s", path)
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(titleDir, path)
		if err != nil {
			return err
		}
		update, ok := expected[rel]
		if ok {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if update.Size <= 0 || info.Size() == update.Size {
				present[rel] = true
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return SyncPlan{}, fmt.Errorf("read title library %s: %w", titleDir, err)
	}
	for _, rel := range order {
		if present[rel] {
			plan.DownloadedCount++
		} else {
			plan.Missing = append(plan.Missing, expected[rel])
		}
	}
	return plan, nil
}
