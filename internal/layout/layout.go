// Package layout defines the portable on-disk contract shared with game-libs.
package layout

import (
	"PSNWDL/internal/checksums"
	"PSNWDL/internal/config"
	"PSNWDL/internal/pkg"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var titleIDPattern = regexp.MustCompile(`\[([A-Z]{4}[0-9]{5})\]`)
var bareTitleID = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}$`)
var reservedName = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|COM[1-9¹²³]|LPT[1-9¹²³])(?: *\..*)?$`)
var partPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)*) part ([1-9][0-9]*)$`)
var partFolderPattern = regexp.MustCompile(`(?:^|/)\[PART-([1-9][0-9]*)\](?:/|$)`)
var firmwareKindPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
var versionPattern = regexp.MustCompile(`^[0-9]+(?:[.-][0-9]+)*$`)

func TitleID(name string) string {
	if bareTitleID.MatchString(name) {
		return name
	}
	matches := titleIDPattern.FindAllStringSubmatch(name, -1)
	if len(matches) != 1 {
		return ""
	}
	return matches[0][1]
}

func CleanName(name string) string {
	name = strings.ReplaceAll(name, ":", " - ")
	name = strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Trim(name, " .")
	if reservedName.MatchString(name) {
		name = "_" + name
	}
	return name
}

func portableFilename(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || reservedName.MatchString(name) {
		return false
	}
	if len(name) > 255 || len(utf16.Encode([]rune(name))) > 255 {
		return false
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return false
		}
	}
	return true
}

func titleComponent(label, suffix string) string {
	byteLimit := 255 - len(suffix)
	unitLimit := 255 - len(utf16.Encode([]rune(suffix)))
	end, bytes, units := 0, 0, 0
	for index, r := range label {
		size, count := utf8.RuneLen(r), 1
		if r > 0xffff {
			count = 2
		}
		if bytes+size > byteLimit || units+count > unitLimit {
			break
		}
		end = index + size
		bytes += size
		units += count
	}
	return strings.TrimRight(label[:end], " .") + suffix
}

var gameSFOs = map[string][]string{
	"ps3":    {filepath.Join("PS3_GAME", "PARAM.SFO"), "PARAM.SFO"},
	"ps4":    {filepath.Join("sce_sys", "param.sfo")},
	"psvita": {filepath.Join("sce_sys", "param.sfo")},
}

var gameCategories = map[string][]string{"ps3": {"DG", "HG"}, "ps4": {"gd"}, "psvita": {"gd"}}

// GameTitle returns the TITLE of the game dump nearest above root, or "".
// Each ancestor's subfolders whose names contain the title ID are tried in
// sorted order; archive (@, .) folders, links and unreadable entries are
// skipped.
func GameTitle(root, mode, titleID string) string {
	if gameSFOs[mode] == nil || titleID == "" {
		return ""
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err == nil {
			for _, entry := range entries {
				name := entry.Name()
				path := filepath.Join(dir, name)
				if !strings.Contains(name, titleID) || strings.HasPrefix(name, "@") || strings.HasPrefix(name, ".") || path == root || !entry.IsDir() {
					continue
				}
				if title := dumpTitle(path, mode, titleID); title != "" {
					return title
				}
			}
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

func dumpTitle(dir, mode, titleID string) string {
	if config.RejectLinks(dir) != nil {
		return ""
	}
	candidates := make([]string, 0, len(gameSFOs[mode]))
	for _, relative := range gameSFOs[mode] {
		candidates = append(candidates, filepath.Join(dir, relative))
	}
	if mode == "psvita" {
		// Vita dumps may keep the game under app/<title ID>, as on the console.
		apps, _ := os.ReadDir(filepath.Join(dir, "app"))
		for _, app := range apps {
			candidates = append(candidates, filepath.Join(dir, "app", app.Name(), "sce_sys", "param.sfo"))
		}
	}
	found := ""
	for _, path := range candidates {
		if _, err := os.Lstat(path); err == nil {
			if found != "" {
				return ""
			}
			found = path
		}
	}
	if found == "" || config.RejectLinks(found) != nil {
		return ""
	}
	data, err := os.ReadFile(found)
	if err != nil || len(data) > 8<<20 {
		return ""
	}
	info, err := pkg.ParseSFO(data)
	if err != nil || info.TitleID != titleID || info.Title == "" || !slices.Contains(gameCategories[mode], info.Category) {
		return ""
	}
	return info.Title
}

// TitleDir is the existing folder for titleID under root, or else the folder
// name would give it.
func TitleDir(root, titleID, name string) (string, error) {
	found, err := findTitleDir(root, titleID)
	if err != nil || found != "" {
		return found, err
	}
	return newTitleDir(root, titleID, name)
}

// PlaceTitleDir is the folder name gives titleID under root; an existing
// folder for titleID under another name is renamed to it with rename.
func PlaceTitleDir(root, titleID, name string, rename func(from, to string) error) (string, error) {
	found, err := findTitleDir(root, titleID)
	if err != nil {
		return "", err
	}
	wanted, err := newTitleDir(root, titleID, name)
	if err != nil || found == "" || found == wanted {
		return wanted, err
	}
	if target, err := os.Lstat(wanted); err == nil {
		// A case-only rename on a case-insensitive filesystem finds itself.
		if source, err := os.Lstat(found); err != nil || !os.SameFile(source, target) {
			return "", fmt.Errorf("title folder rename collides: %s", wanted)
		}
	}
	if err := rename(found, wanted); err != nil {
		return "", fmt.Errorf("rename title folder: %w", err)
	}
	if err := checksums.Move(root, found, wanted); err != nil {
		return "", fmt.Errorf("follow the renamed folder in %s: %w", checksums.Name, err)
	}
	return wanted, nil
}

func findTitleDir(root, titleID string) (string, error) {
	if err := config.RejectLinks(root); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	found := ""
	for _, entry := range entries {
		if TitleID(entry.Name()) != titleID {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if err := config.RejectLinks(candidate); err != nil {
			return "", err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("linked title folder: %s", candidate)
		}
		if !entry.IsDir() {
			return "", fmt.Errorf("title path is not a folder: %s", candidate)
		}
		if !portableFilename(entry.Name()) {
			return "", fmt.Errorf("nonportable title folder %q", entry.Name())
		}
		if found != "" {
			return "", fmt.Errorf("ambiguous title folders for %s", titleID)
		}
		found = candidate
	}
	return found, nil
}

func newTitleDir(root, titleID, name string) (string, error) {
	name = CleanName(name)
	if name == "" || name == titleID || name == "["+titleID+"]" {
		name = "[" + titleID + "]"
	} else {
		name = titleComponent(name, " ["+titleID+"]")
	}
	if !portableFilename(name) {
		return "", fmt.Errorf("nonportable or overlong title folder %q", name)
	}
	return filepath.Join(root, name), nil
}

// CanonicalVersion removes padding from the first numeric version component.
func CanonicalVersion(version string) string {
	end := strings.IndexAny(version, ".-")
	if end < 0 {
		end = len(version)
	}
	if end == 0 || !versionPattern.MatchString(version) {
		return version
	}
	major := strings.TrimLeft(version[:end], "0")
	if major == "" {
		major = "0"
	}
	return major + version[end:]
}

func PackageRelative(version, rawURL string, drmFree bool) (string, error) {
	return packageRelative("TU", version, rawURL, drmFree)
}

func FirmwareRelative(version, rawURL string, variant ...string) (string, error) {
	rel, err := packageRelative("FW", version, rawURL, false)
	if err != nil {
		return "", err
	}
	if len(variant) == 0 || variant[0] == "" || strings.EqualFold(variant[0], "Firmware") {
		return rel, nil
	}
	kind := strings.ToLower(variant[0])
	if !firmwareKindPattern.MatchString(kind) {
		return "", fmt.Errorf("invalid firmware type %q", variant[0])
	}
	return filepath.Join(filepath.Dir(rel), "[TYPE-"+kind+"]", filepath.Base(rel)), nil
}

// FirmwareType reads only the optional variant folder; versions stay native.
func FirmwareType(relative string) string {
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		if strings.HasPrefix(part, "[TYPE-") && strings.HasSuffix(part, "]") {
			return strings.TrimSuffix(strings.TrimPrefix(part, "[TYPE-"), "]")
		}
	}
	return "firmware"
}

func packageRelative(prefix, version, rawURL string, drmFree bool) (string, error) {
	part := ""
	if match := partPattern.FindStringSubmatch(version); prefix == "TU" && len(match) > 0 {
		version, part = match[1], match[2]
	}
	if !versionPattern.MatchString(version) {
		return "", fmt.Errorf("invalid version %q", version)
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("invalid package URL %q", rawURL)
	}
	name, err := url.PathUnescape(path.Base(u.EscapedPath()))
	if err != nil {
		return "", err
	}
	if !portableFilename(name) {
		return "", fmt.Errorf("unsafe package filename %q", name)
	}
	folder := "[" + prefix + "-" + CanonicalVersion(version) + "]"
	if part != "" {
		folder = filepath.Join(folder, "[PART-"+part+"]")
	}
	if drmFree {
		return filepath.Join(folder, "drm-free", name), nil
	}
	return filepath.Join(folder, name), nil
}

func FileVersion(path string) string {
	for _, part := range strings.FieldsFunc(filepath.ToSlash(path), func(r rune) bool { return r == '/' }) {
		for _, prefix := range []string{"[TU-", "[FW-"} {
			if strings.HasPrefix(part, prefix) && strings.HasSuffix(part, "]") {
				version := strings.TrimSuffix(strings.TrimPrefix(part, prefix), "]")
				if versionPattern.MatchString(version) {
					if match := partFolderPattern.FindStringSubmatch(filepath.ToSlash(path)); len(match) > 0 {
						version += " part " + match[1]
					}
					if strings.Contains(filepath.ToSlash(path), "/drm-free/") {
						version += "_drm_free"
					}
					return version
				}
			}
		}
	}
	return ""
}
