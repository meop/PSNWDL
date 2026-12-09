package config

import (
	"fmt"
	"os"
	"path/filepath"
)

func RejectLinks(path string) error {
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && (info.Mode()&os.ModeSymlink != 0 || isReparse(info)) {
			return fmt.Errorf("refusing linked/reparse path: %s", p)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}
