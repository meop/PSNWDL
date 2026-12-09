package layout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedSonyLayout(t *testing.T) {
	data, err := os.ReadFile("../../docs/sony-layout.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Version, URL, Relative string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		got, err := PackageRelative(test.Version, test.URL, false)
		if err != nil || filepath.ToSlash(got) != test.Relative {
			t.Fatalf("%s: %s, %v", test.URL, got, err)
		}
	}
}

func TestTitleDirReusesGameDumpNameAndRejectsAmbiguity(t *testing.T) {
	root := t.TempDir()
	wanted := filepath.Join(root, "Local game [v2] [BCUS98114] [REV-02.00] [APP-01.00]")
	if err := os.Mkdir(wanted, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := TitleDir(root, "BCUS98114", "Different Sony title")
	if err != nil || got != wanted {
		t.Fatalf("%s, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(root, "Another [BCUS98114]"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := TitleDir(root, "BCUS98114", "Game"); err == nil {
		t.Fatal("ambiguous title accepted")
	}
}

func TestUnsafePackageNamesRejected(t *testing.T) {
	for _, rawURL := range []string{"file:///tmp/a.pkg", "https://x/%2Foutside.pkg", "https://x/CON.pkg", "https://x/%2e%2e"} {
		if _, err := PackageRelative("01.00", rawURL, false); err == nil {
			t.Errorf("accepted %s", rawURL)
		}
	}
	if _, err := PackageRelative("../outside", "https://x/u.pkg", false); err == nil {
		t.Fatal("unsafe version accepted")
	}
}

func TestPS5FirmwareVersionRetainsHyphenatedComponents(t *testing.T) {
	got, err := FirmwareRelative("26.04-13.40.00", "https://sony.test/PS5UPDATE.PUP")
	if err != nil || filepath.ToSlash(got) != "[FW-26.04-13.40.00]/PS5UPDATE.PUP" {
		t.Fatalf("%s, %v", got, err)
	}
	if FileVersion(got) != "26.04-13.40.00" {
		t.Fatal("firmware version lost")
	}
}

func TestPS4ManifestPiecesKeepOriginalNamesAndSeparateParts(t *testing.T) {
	got, err := PackageRelative("01.12 part 2", "https://sony.test/part2.pkg", false)
	if err != nil || filepath.ToSlash(got) != "[TU-01.12]/[PART-2]/part2.pkg" {
		t.Fatalf("%s, %v", got, err)
	}
	if FileVersion(got) != "01.12 part 2" {
		t.Fatalf("part metadata lost: %s", FileVersion(got))
	}
}
