// Package checksums keeps SHA1SUMS, the archive's record of files already
// verified, in sha1sum format and shared with game-libs. A listed file whose
// size still matches its listing is current without being read again.
package checksums

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Name is the record's file name in each archive root.
const Name = "SHA1SUMS"

var (
	line = regexp.MustCompile(`^([0-9a-f]{40}) [ *](.+)$`)
	mu   sync.Mutex
)

// Record notes that path, inside root, has the given whole-file SHA-1.
func Record(root, path, sha1 string) error {
	return update(root, func(entries map[string]string) {
		if key, ok := key(root, path); ok {
			entries[key] = strings.ToLower(sha1)
		}
	})
}

// Move follows a renamed file or folder inside root.
func Move(root, from, to string) error {
	return update(root, func(entries map[string]string) {
		old, okOld := key(root, from)
		next, okNext := key(root, to)
		if !okOld || !okNext {
			return
		}
		for k, sum := range entries {
			if k == old || strings.HasPrefix(k, old+"/") {
				delete(entries, k)
				entries[next+k[len(old):]] = sum
			}
		}
	})
}

func key(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func update(root string, change func(map[string]string)) error {
	mu.Lock()
	defer mu.Unlock()
	entries := map[string]string{}
	if file, err := os.Open(filepath.Join(root, Name)); err == nil {
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			if m := line.FindStringSubmatch(strings.TrimSpace(scanner.Text())); m != nil {
				entries[m[2]] = m[1]
			}
		}
		file.Close()
	}
	change(entries)
	keys := make([]string, 0, len(entries))
	for k := range entries {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(k))); err == nil && info.Mode().IsRegular() {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var text strings.Builder
	for _, k := range keys {
		text.WriteString(entries[k] + "  " + k + "\n")
	}
	temp, err := os.CreateTemp(root, ".SHA1SUMS-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.WriteString(text.String()); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(root, Name))
}
