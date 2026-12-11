package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func RejectLinks(path string) error {
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && ((info.Mode()&os.ModeSymlink != 0 && !isSystemAlias(p)) || isReparse(info)) {
			return fmt.Errorf("refusing linked/reparse path: %s", p)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

// macOS exposes these OS-owned aliases on every standard installation. Keep
// checking their descendants for custom links; only the exact native target
// is allowed, including its usual relative spelling (private/var).
func isSystemAlias(path string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	switch path {
	case "/var", "/tmp", "/etc":
	default:
		return false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target) == "/private"+path
}

// CanonicalPath makes an absolute path and normalizes only macOS's fixed
// system aliases. Custom symlinks remain visible to RejectLinks.
func CanonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		for _, alias := range []string{"/var", "/tmp", "/etc"} {
			if (absolute == alias || strings.HasPrefix(absolute, alias+"/")) && isSystemAlias(alias) {
				return "/private" + absolute, nil
			}
		}
	}
	return absolute, nil
}
