package downloads

import (
	"PSNWDL/internal/config"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScanUsesFirmwareAndTitleBranches(t *testing.T) {
	root := t.TempDir()
	firmwareDir := filepath.Join(root, "ps3", "updates", "firmware", "us")
	titleDir := filepath.Join(root, "ps3", "updates", "title", "BCUS98114")
	if err := os.MkdirAll(firmwareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(titleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(titleDir, "[TU-01.05]"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(firmwareDir, "firmware_4.93.pup"), []byte("pup"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(titleDir, "[TU-01.05]", "update.pkg"), []byte("pkg"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A download in progress, alone in its title folder or beside a finished
	// one, is not listed.
	if err := os.WriteFile(filepath.Join(titleDir, "BCUS98114_01.06.pkg.part"), []byte("part"), 0o644); err != nil {
		t.Fatal(err)
	}
	partialDir := filepath.Join(root, "ps3", "updates", "title", "BLES00001")
	if err := os.MkdirAll(partialDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partialDir, "BLES00001_01.00.pkg.part"), []byte("part"), 0o644); err != nil {
		t.Fatal(err)
	}

	titles, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(titles) != 2 {
		t.Fatalf("titles = %d, want 2", len(titles))
	}
	byID := map[string]Title{}
	for _, title := range titles {
		byID[title.TitleID] = title
	}
	if byID["firmware"].Path != firmwareDir {
		t.Errorf("firmware title = %+v", byID["firmware"])
	}
	if byID["firmware"].Region != "us" {
		t.Errorf("firmware region = %q, want us", byID["firmware"].Region)
	}
	if byID["BCUS98114"].Path != titleDir || byID["BCUS98114"].FileCount != 1 {
		t.Errorf("download title = %+v", byID["BCUS98114"])
	}
}

func TestDeletePrunesEmptyTitleDirectories(t *testing.T) {
	root := t.TempDir()
	titleDir := filepath.Join(root, "ps3", "updates", "title", "BCUS98114")
	if err := os.MkdirAll(titleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(titleDir, "[TU-01.05]"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(titleDir, "[TU-01.05]", "update.pkg")
	if err := os.WriteFile(file, []byte("pkg"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Delete(root, []string{file}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(titleDir); !os.IsNotExist(err) {
		t.Fatalf("empty title directory remains: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("library root removed: %v", err)
	}
}

func TestScanOrdersPS5FirmwareByAllNumericComponents(t *testing.T) {
	root := t.TempDir()
	region := filepath.Join(root, "ps5", "updates", "firmware", "us")
	for _, version := range []string{"26.04-13.40.00", "26.05-14.01.00", "26.05-14.10.00"} {
		dir := filepath.Join(region, "[FW-"+version+"]")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "PS5UPDATE.PUP"), []byte("firmware"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	titles, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(titles) != 1 || titles[0].LatestVersion != "26.05-14.10.00" || titles[0].Files[1].Version != "26.05-14.01.00" {
		t.Fatalf("incorrect firmware order: %+v", titles)
	}
}

func TestDeleteStorage_RejectsRootAliasBeforeDeletingBatch(t *testing.T) {
	if os.PathSeparator != '\\' {
		t.Skip("Windows case-insensitive path alias")
	}
	storage := config.Storage{LibraryDir: t.TempDir()}
	root := storage.TitleRoot("ps3")
	file := filepath.Join(root, "Game [BCUS98114]", "[TU-01.00]", "update.pkg")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := strings.ToUpper(root)
	if err := DeleteStorage(storage, []string{file, alias}); err == nil {
		t.Fatal("accepted storage root alias")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("batch partially deleted before validation: %v", err)
	}
}

func TestDeleteStorageCaseAliasKeepsRoot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows case-insensitive paths")
	}
	storage := config.Storage{LibraryDir: t.TempDir()}
	root := storage.TitleRoot("ps3")
	file := filepath.Join(root, "Game [BCUS98114]", "[TU-01.00]", "update.pkg")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("delete"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := DeleteStorage(storage, []string{strings.ToUpper(file)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("pruning removed storage root: %v", err)
	}
}

func TestDeleteStorageDarwinAliasesProtectRoot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS system aliases")
	}
	storage := config.Storage{LibraryDir: t.TempDir()}
	root, err := config.CanonicalPath(storage.TitleRoot("ps3"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "Game [BCUS98114]", "[TU-01.00]", "update.pkg")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("delete"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias := strings.TrimPrefix(root, "/private")
	if err := DeleteStorage(storage, []string{file, alias}); err == nil {
		t.Fatal("accepted root alias")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("batch deleted before validation: %v", err)
	}
	if err := DeleteStorage(storage, []string{strings.TrimPrefix(file, "/private")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("pruning removed storage root: %v", err)
	}
}

func TestLibraryNamesRetainRevisionTagsWithoutRepeatingTheTitleID(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Game [BCUS98114] [REV-02.00] [APP-01.00]")
	if err := os.MkdirAll(filepath.Join(dir, "[TU-01.05]"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "[TU-01.05]", "original.pkg"), []byte("pkg"), 0o644); err != nil {
		t.Fatal(err)
	}
	title, err := scanTitle("ps3", dir, "BCUS98114")
	if err != nil || title.Name != "Game [REV-02.00] [APP-01.00]" || title.TitleID != "BCUS98114" {
		t.Fatalf("title = %+v, error = %v", title, err)
	}
}
