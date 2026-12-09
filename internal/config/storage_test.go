package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIndependentPlatformRootsAndOverlapRejection(t *testing.T) {
	base := t.TempDir()
	storage := Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]PlatformStorage{}}
	for _, mode := range Modes {
		storage.Platforms[mode] = PlatformStorage{TitleUpdatesDir: filepath.Join(base, mode, "titles"), FirmwareDir: filepath.Join(base, mode, "firmware")}
	}
	if err := storage.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range Modes {
		if storage.TitleRoot(mode) != filepath.Join(base, mode, "titles") || storage.FirmwareRoot(mode) != filepath.Join(base, mode, "firmware") {
			t.Fatalf("wrong roots for %s", mode)
		}
	}
	ps3 := storage.Platforms["ps3"]
	ps3.FirmwareDir = filepath.Join(ps3.TitleUpdatesDir, "nested")
	storage.Platforms["ps3"] = ps3
	if err := storage.Validate(); err == nil {
		t.Fatal("overlapping roots accepted")
	}
}

func TestStorageRejectsBaseGameDirectory(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "games")
	sfo := filepath.Join(root, "Game [BCUS98114]", "PS3_GAME", "PARAM.SFO")
	if err := os.MkdirAll(filepath.Dir(sfo), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sfo, []byte("base game"), 0o644); err != nil {
		t.Fatal(err)
	}
	storage := Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]PlatformStorage{"ps3": {TitleUpdatesDir: root}}}
	if err := storage.Validate(); err == nil {
		t.Fatal("base game data accepted as update root")
	}
}

func TestDefaultSonyPlatformKeysAndUpdateRoots(t *testing.T) {
	storage := Storage{LibraryDir: t.TempDir()}
	for _, mode := range []string{"ps3", "ps_vita", "ps4", "ps5"} {
		if got, want := storage.TitleRoot(mode), filepath.Join(storage.LibraryDir, mode, "updates", "title"); got != want {
			t.Fatalf("%s title root: %s != %s", mode, got, want)
		}
		if got, want := storage.FirmwareRoot(mode), filepath.Join(storage.LibraryDir, mode, "updates", "firmware"); got != want {
			t.Fatalf("%s firmware root: %s != %s", mode, got, want)
		}
	}
	storage.Platforms = map[string]PlatformStorage{"ps3": {TitleUpdatesDir: filepath.Join(t.TempDir(), "playstation3", "@updates"), FirmwareDir: filepath.Join(t.TempDir(), "playstation3", "@blobs")}}
	if storage.TitleRoot("ps3") != storage.Platforms["ps3"].TitleUpdatesDir || storage.FirmwareRoot("ps3") != storage.Platforms["ps3"].FirmwareDir {
		t.Fatal("override was rewritten or had subfolders appended")
	}
}
