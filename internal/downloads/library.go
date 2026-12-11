package downloads

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"PSNWDL/internal/config"
	"PSNWDL/internal/layout"
)

type File struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	Version      string `json:"version,omitempty"`
	Kind         string `json:"kind,omitempty"`
	FirmwareType string `json:"firmware_type,omitempty"`
}

type Title struct {
	Mode          string `json:"mode"`
	Name          string `json:"name"`
	TitleID       string `json:"title_id"`
	Region        string `json:"region,omitempty"`
	Path          string `json:"path"`
	FileCount     int    `json:"file_count"`
	TotalSize     int64  `json:"total_size"`
	LatestVersion string `json:"latest_version,omitempty"`
	Files         []File `json:"files"`
}

func Scan(root string) ([]Title, error) { return ScanStorage(config.Storage{LibraryDir: root}) }

func ScanStorage(storage config.Storage) ([]Title, error) {
	root := storage.LibraryDir
	if root == "" {
		var err error
		root, err = config.DefaultLibraryDir()
		if err != nil {
			return nil, err
		}
	}

	storage.LibraryDir = root
	if err := storage.Validate(); err != nil {
		return nil, err
	}
	titles := []Title{}
	for _, mode := range []string{"ps3", "ps4", "ps5", "ps_vita"} {
		firmwareDir := storage.FirmwareRoot(mode)
		regionEntries, err := os.ReadDir(firmwareDir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", firmwareDir, err)
		}
		for _, regionEntry := range regionEntries {
			if !regionEntry.IsDir() {
				continue
			}
			firmware, scanErr := scanTitle(mode, filepath.Join(firmwareDir, regionEntry.Name()), "firmware")
			if scanErr != nil {
				return nil, scanErr
			}
			firmware.Region = regionEntry.Name()
			if firmware.FileCount > 0 {
				titles = append(titles, firmware)
			}
		}

		titleDir := storage.TitleRoot(mode)
		entries, err := os.ReadDir(titleDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read %s: %w", titleDir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			tid := layout.TitleID(entry.Name())
			if tid == "" {
				continue
			}
			title, err := scanTitle(mode, filepath.Join(titleDir, entry.Name()), tid)
			if err != nil {
				return nil, err
			}
			if title.FileCount > 0 {
				titles = append(titles, title)
			}
		}
	}

	sort.Slice(titles, func(i, j int) bool {
		if titles[i].Mode != titles[j].Mode {
			return titles[i].Mode < titles[j].Mode
		}
		if titles[i].TitleID != titles[j].TitleID {
			return titles[i].TitleID < titles[j].TitleID
		}
		return titles[i].Region < titles[j].Region
	})
	return titles, nil
}

func scanTitle(mode, dir, titleID string) (Title, error) {
	if err := config.RejectLinks(dir); err != nil {
		return Title{}, err
	}
	title := Title{
		Mode:    mode,
		TitleID: titleID,
		Path:    dir,
		Name:    strings.TrimSpace(strings.TrimSuffix(filepath.Base(dir), "["+titleID+"]")),
	}

	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := config.RejectLinks(path); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		// A download in progress is not in the Library until it is renamed into
		// place.
		if strings.HasSuffix(d.Name(), ".part") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		file := File{
			Path:    path,
			Name:    d.Name(),
			Size:    info.Size(),
			Version: layout.FileVersion(relative),
			Kind:    kindFromName(d.Name()),
		}
		if titleID == "firmware" {
			file.FirmwareType = layout.FirmwareType(relative)
		}
		title.FileCount++
		title.TotalSize += file.Size
		if compareVersion(file.Version, title.LatestVersion) > 0 {
			title.LatestVersion = file.Version
		}
		title.Files = append(title.Files, file)
		return nil
	})
	if err != nil {
		return Title{}, fmt.Errorf("scan %s: %w", dir, err)
	}

	sort.Slice(title.Files, func(i, j int) bool {
		if title.Files[i].Version != title.Files[j].Version {
			return compareVersion(title.Files[i].Version, title.Files[j].Version) > 0
		}
		return title.Files[i].Name < title.Files[j].Name
	})
	return title, nil
}

func DeleteStorage(storage config.Storage, targets []string) error {
	if err := storage.Validate(); err != nil {
		return err
	}
	for _, target := range targets {
		if target == "" {
			continue
		}
		matched := ""
		for _, root := range storage.Roots() {
			if config.Within(root, target) && !config.Within(target, root) {
				matched = root
				break
			}
		}
		if matched == "" {
			return fmt.Errorf("refusing to delete outside storage roots: %s", target)
		}
		if err := rejectLinkedPath(target); err != nil {
			return err
		}
	}
	for _, target := range targets {
		if target == "" {
			continue
		}
		for _, root := range storage.Roots() {
			if config.Within(root, target) {
				if err := Delete(root, []string{target}); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func rejectLinkedPath(path string) error {
	if err := config.RejectLinks(path); err != nil {
		return err
	}
	return filepath.WalkDir(path, func(candidate string, entry os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return config.RejectLinks(candidate)
	})
}

func Delete(root string, targets []string) error {
	if root == "" {
		var err error
		root, err = config.DefaultLibraryDir()
		if err != nil {
			return err
		}
	}
	root, err := config.CanonicalPath(root)
	if err != nil {
		return err
	}

	for _, target := range targets {
		if target == "" {
			continue
		}
		absTarget, err := config.CanonicalPath(target)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, absTarget)
		if err != nil {
			return err
		}
		if rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
			return fmt.Errorf("refusing to delete outside library: %s", target)
		}
		if err := os.RemoveAll(absTarget); err != nil {
			return fmt.Errorf("delete %s: %w", target, err)
		}
		pruneEmptyParents(filepath.Dir(absTarget), root)
	}
	return nil
}

func pruneEmptyParents(dir, root string) {
	for config.Within(root, dir) && !config.Within(dir, root) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

func kindFromName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pup":
		return "Firmware"
	case ".pkg":
		return "Title update"
	default:
		return "File"
	}
}

var versionNumbers = regexp.MustCompile(`[0-9]+`)

func compareVersion(a, b string) int {
	left, right := versionNumbers.FindAllString(a, -1), versionNumbers.FindAllString(b, -1)
	for i := 0; i < len(left) || i < len(right); i++ {
		x, y := 0, 0
		if i < len(left) {
			x, _ = strconv.Atoi(left[i])
		}
		if i < len(right) {
			y, _ = strconv.Atoi(right[i])
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return strings.Compare(a, b)
}
