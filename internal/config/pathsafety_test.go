package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRejectLinks_DarwinSystemAliases(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS system aliases")
	}
	for _, alias := range []string{"/var", "/tmp", "/etc"} {
		if err := RejectLinks(filepath.Join(alias, "psnwdl-missing-test-path", "child")); err != nil {
			t.Errorf("standard macOS path %s rejected: %v", alias, err)
		}
	}
	if err := RejectLinks(t.TempDir()); err != nil {
		t.Fatalf("native temporary folder rejected: %v", err)
	}
}

func TestRejectLinks_CustomAliasAndMissingDescendant(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(root, "custom-link")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	for _, path := range []string{link, filepath.Join(link, "missing", "child")} {
		if err := RejectLinks(path); err == nil {
			t.Errorf("custom linked path accepted: %s", path)
		}
	}
}

func TestStorageDarwinAliasesOverlap(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS system aliases")
	}
	base := t.TempDir()
	canonical, err := CanonicalPath(base)
	if err != nil {
		t.Fatal(err)
	}
	alias := strings.TrimPrefix(canonical, "/private")
	storage := Storage{LibraryDir: filepath.Join(base, "defaults"), Platforms: map[string]PlatformStorage{
		"ps3": {TitleUpdatesDir: filepath.Join(alias, "same-root"), FirmwareDir: filepath.Join(canonical, "same-root")},
	}}
	if err := storage.Validate(); err == nil {
		t.Fatal("overlapping system-alias roots accepted")
	}
	if !Within("/tmp/library", "/private/tmp/library/child") {
		t.Fatal("system-alias containment mismatch")
	}
}
