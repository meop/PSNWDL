package downloads

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanUsesFirmwareAndTitleBranches(t *testing.T) {
	root := t.TempDir()
	firmwareDir := filepath.Join(root, "ps3", "@firmware", "us")
	titleDir := filepath.Join(root, "ps3", "@title", "BCUS98114")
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
	partialDir := filepath.Join(root, "ps3", "@title", "BLES00001")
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
	if firmware := byID["firmware"]; firmware.Region != "us" || firmware.LatestVersion != "4.93" ||
		len(firmware.Files) != 1 || firmware.Files[0].Version != "4.93" {
		t.Errorf("firmware = %+v, want US firmware version 4.93", firmware)
	}
	if byID["BCUS98114"].Path != titleDir || byID["BCUS98114"].FileCount != 1 {
		t.Errorf("download title = %+v", byID["BCUS98114"])
	}
}

func TestScanOrdersPS5FirmwareByAllNumericComponents(t *testing.T) {
	root := t.TempDir()
	region := filepath.Join(root, "ps5", "@firmware", "us")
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
