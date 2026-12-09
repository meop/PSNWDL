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
	StatusUnreachable    Status = "unreachable"
)

// Row describes how completely one RPCS3 title's server update set exists in
// the download library. Installation state is deliberately not part of this
// view; the Emulator pane owns synchronization, while Library owns stored files.
type Row struct {
	TitleID    string `json:"title_id"`
	Name       string `json:"name,omitempty"`
	InstallDir string `json:"install_dir"`
	// Missing is true when InstallDir no longer exists on disk (e.g. the game
	// was deleted from a removable drive but the games.yml entry, and any
	// dev_hdd0/game update data, was left behind). RPCS3 itself hides such
	// entries from its own game list; the frontend defaults to the same.
	Missing         bool         `json:"missing"`
	Status          Status       `json:"status"`
	DownloadedCount int          `json:"downloaded_count"`
	UpdateCount     int          `json:"update_count"`
	Updates         []psn.Update `json:"updates,omitempty"`
	Error           string       `json:"error,omitempty"`
}

// SyncPlan is the exact difference between the server-advertised package set
// and one local title folder.
type SyncPlan struct {
	Missing         []psn.Update
	Extras          []string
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
		// Name comes only from the locally installed PARAM.SFO — the same
		// source RPCS3 itself reads. We deliberately do not fall back to the
		// PSN-supplied name: RPCS3 has no web lookup at all, so a title it
		// can't label (missing or unreadable PARAM.SFO) should show the same
		// way here, not diverge by picking up a name from a source RPCS3
		// never consults.
		Name: localTitleName(entry, hdd0Game),
	}
}

func reconcileOne(ctx context.Context, entry rpcs3.Entry, client PSNLookup, libraryRoot, hdd0Game string, storage ...config.Storage) Row {
	local := LocalTitlePS3(entry, hdd0Game)
	row := Row{TitleID: entry.TitleID, InstallDir: entry.InstallDir, Missing: local.Missing, Name: local.Name}

	title, err := client.LookupPS3(ctx, entry.TitleID)
	if err != nil {
		row.Status = StatusUnreachable
		row.Error = err.Error()
		return row
	}

	row.Updates = title.Updates
	plan, err := PlanTitleSync(libraryRoot, "ps3", entry.TitleID, title.Updates, storage...)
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

// localTitleName resolves a title's display name from a locally readable
// PARAM.SFO when Sony's ver.xml has none to offer (e.g. titles with no
// published updates return an empty response, so the PSN lookup never sees
// a PARAM.SFO to read TITLE from). This mirrors how RPCS3 itself labels
// entries in its own game list: from the installed copy's PARAM.SFO, not
// from the network. Candidates are tried in order and the first hit wins;
// the TITLE field is expected to be the same across an install's versions.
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

// installDirExists reports whether entry.InstallDir still resolves to a real
// directory. RPCS3 filters its own game list on exactly this condition; an
// empty InstallDir (malformed games.yml entry) is treated as missing too.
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

// PlanTitleSync compares exact expected filenames. A high-version file does
// not hide a missing lower update, and unexpected files/directories are
// returned for deletion by the caller.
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
		plan.Extras = append(plan.Extras, path)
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

func ExtraTitleFolders(libraryRoot, mode string, allowedTitleIDs []string, overrides ...config.Storage) ([]string, error) {
	titleRoot := config.StorageFor(libraryRoot, overrides...).TitleRoot(mode)
	entries, err := os.ReadDir(titleRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("read title library %s: %w", titleRoot, err)
	}
	allowed := make(map[string]struct{}, len(allowedTitleIDs))
	for _, titleID := range allowedTitleIDs {
		allowed[titleID] = struct{}{}
	}
	extras := []string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tid := layout.TitleID(entry.Name())
		if tid == "" {
			continue
		}
		if _, keep := allowed[tid]; !keep {
			extras = append(extras, filepath.Join(titleRoot, entry.Name()))
		}
	}
	return extras, nil
}
