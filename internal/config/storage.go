package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var Modes = []string{"ps3", "ps4", "ps5", "ps_vita"}

func (s Storage) TitleRoot(mode string) string {
	if path := strings.TrimSpace(s.Platforms[mode].TitleUpdatesDir); path != "" {
		return filepath.Clean(path)
	}
	return filepath.Join(s.LibraryDir, mode, "@title")
}

func (s Storage) FirmwareRoot(mode string) string {
	if path := strings.TrimSpace(s.Platforms[mode].FirmwareDir); path != "" {
		return filepath.Clean(path)
	}
	return filepath.Join(s.LibraryDir, mode, "@firmware")
}

func (s Storage) Roots() []string {
	roots := []string{}
	for _, mode := range Modes {
		roots = append(roots, s.TitleRoot(mode), s.FirmwareRoot(mode))
	}
	return roots
}

func StorageFor(root string, overrides ...Storage) Storage {
	if len(overrides) > 0 {
		return overrides[0]
	}
	if root == "" {
		root = Default().Storage.LibraryDir
	}
	return Storage{LibraryDir: root}
}

func (s Storage) Validate() error {
	for mode := range s.Platforms {
		known := false
		for _, candidate := range Modes {
			known = known || mode == candidate
		}
		if !known {
			return fmt.Errorf("unknown storage platform %q", mode)
		}
	}
	for _, paths := range s.Platforms {
		for _, path := range []string{paths.TitleUpdatesDir, paths.FirmwareDir} {
			if path != "" && !filepath.IsAbs(path) {
				return fmt.Errorf("download folder must be absolute: %s", path)
			}
		}
	}
	roots := s.Roots()
	for _, root := range roots {
		if err := RejectLinks(root); err != nil {
			return err
		}
		if info, err := os.Stat(root); err == nil && !info.IsDir() {
			return fmt.Errorf("storage root is not a folder: %s", root)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for i, path := range roots {
		if path == "" {
			return fmt.Errorf("empty storage root")
		}
		entries, err := os.ReadDir(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		candidates := []string{path}
		for _, entry := range entries {
			if entry.IsDir() {
				candidates = append(candidates, filepath.Join(path, entry.Name()))
			}
		}
		for _, candidate := range candidates {
			for _, sfo := range []string{"PARAM.SFO", filepath.Join("PS3_GAME", "PARAM.SFO")} {
				if _, err := os.Stat(filepath.Join(candidate, sfo)); err == nil {
					return fmt.Errorf("storage root contains game data: %s", candidate)
				} else if candidate != path && os.IsPermission(err) {
					break
				} else if !os.IsNotExist(err) {
					return err
				}
			}
		}
		for _, other := range roots[:i] {
			if Within(path, other) || Within(other, path) {
				return fmt.Errorf("storage roots overlap: %s and %s", path, other)
			}
		}
	}
	return nil
}

func Within(root, target string) bool {
	a, err := CanonicalPath(root)
	if err != nil {
		return false
	}
	b, err := CanonicalPath(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
