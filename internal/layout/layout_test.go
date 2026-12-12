package layout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedSonyLayout(t *testing.T) {
	data, err := os.ReadFile("../../docs/sony-layout.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Mode, Kind, Region, Version, URL, Relative, Variant string
		DRMFree                                             bool `json:"drm_free"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		var got string
		var err error
		if test.Kind == "firmware" {
			got, err = FirmwareRelative(test.Version, test.URL, test.Variant)
			got = filepath.Join(test.Region, got)
		} else {
			got, err = PackageRelative(test.Version, test.URL, test.DRMFree)
		}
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

func TestUnknownTitleNamesDoNotDuplicateTheID(t *testing.T) {
	for _, name := range []string{"", "BCUS98114", "[BCUS98114]", "  BCUS98114  "} {
		root := t.TempDir()
		got, err := TitleDir(root, "BCUS98114", name)
		if want := filepath.Join(root, "[BCUS98114]"); err != nil || got != want {
			t.Fatalf("name %q: got %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestPortableSonyTitleLabels(t *testing.T) {
	data, err := os.ReadFile("../../docs/sony-name-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct{ Name, Clean string }
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Name, func(t *testing.T) {
			if got := CleanName(vector.Name); got != vector.Clean {
				t.Fatalf("got %q, want %q", got, vector.Clean)
			}
			root := t.TempDir()
			got, err := TitleDir(root, "BCUS98114", vector.Name)
			leaf := vector.Clean + " [BCUS98114]"
			if vector.Clean == "" {
				leaf = "[BCUS98114]"
			}
			if want := filepath.Join(root, leaf); err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
			if err := os.Mkdir(got, 0o755); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPublisherFilenamesArePreservedOrRejected(t *testing.T) {
	for _, name := range []string{"CON.pkg", "COM¹.pkg", "LPT³.bin", "CON .pkg", "bad?.pkg", "bad.pkg.", strings.Repeat("a", 256) + ".pkg", strings.Repeat("遊", 86) + ".pkg"} {
		if portableFilename(name) {
			t.Errorf("accepted %q", name)
		}
	}
	got, err := PackageRelative("01.00", "https://sony.test/Patch%20%20A.pkg", false)
	if err != nil || filepath.Base(got) != "Patch  A.pkg" {
		t.Fatalf("publisher filename changed: %q, %v", got, err)
	}
	for _, label := range []string{strings.Repeat("a", 300), strings.Repeat("遊", 100), strings.Repeat("🎮", 100)} {
		got, err := TitleDir(t.TempDir(), "BCUS98114", label)
		if err != nil || len(filepath.Base(got)) > 255 || !strings.HasSuffix(got, " [BCUS98114]") {
			t.Fatalf("long label: got %q, %v", got, err)
		}
	}
}

func TestSharedSonyTitleNames(t *testing.T) {
	data, err := os.ReadFile("../../docs/sony-title-names.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		TitleID      string `json:"title_id"`
		Name, Folder string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		got, err := TitleDir(t.TempDir(), test.TitleID, test.Name)
		if err != nil || filepath.Base(got) != test.Folder {
			t.Fatalf("%q: %s, %v", test.Name, got, err)
		}
	}
}
