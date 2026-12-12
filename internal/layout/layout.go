// Package layout defines the portable on-disk contract shared with game-libs.
package layout

import (
	"PSNWDL/internal/config"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var titleIDPattern = regexp.MustCompile(`\[([A-Z]{4}[0-9]{5})\]`)
var bareTitleID = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}$`)
var reservedName = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\..*)?$`)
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
	name = strings.Map(func(r rune) rune {
		if r < 0x20 {
			return -1
		}
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	return strings.Trim(name, " .")
}

func TitleDir(root, titleID, name string) (string, error) {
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
		if found != "" {
			return "", fmt.Errorf("ambiguous title folders for %s", titleID)
		}
		found = candidate
	}
	if found != "" {
		return found, nil
	}
	name = CleanName(name)
	if name == "" || name == titleID || name == "["+titleID+"]" {
		name = "[" + titleID + "]"
	} else {
		name += " [" + titleID + "]"
	}
	return filepath.Join(root, name), nil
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
	if name == "." || name == ".." || name == "/" || CleanName(name) != name || strings.ContainsAny(name, `\/`) {
		return "", fmt.Errorf("unsafe package filename %q", name)
	}
	if reservedName.MatchString(name) {
		return "", fmt.Errorf("reserved package filename %q", name)
	}
	folder := "[" + prefix + "-" + version + "]"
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
