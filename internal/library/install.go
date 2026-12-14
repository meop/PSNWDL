package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"PSNWDL/internal/pkg"
	"PSNWDL/internal/psn"
	"PSNWDL/internal/rpcs3"
)

// InstalledVersion reads the currently installed RPCS3 APP_VER for a title.
// A missing title or PARAM.SFO means the title has no installed update.
func InstalledVersion(hdd0Game, titleID string) (string, error) {
	return sfoVersion(filepath.Join(hdd0Game, titleID, "PARAM.SFO"), titleID)
}

func sfoVersion(path, titleID string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	info, err := pkg.ParseSFO(data)
	if err != nil {
		return "", err
	}
	if info.TitleID != titleID {
		return "", fmt.Errorf("%s: expected title ID %s, found %s", path, titleID, info.TitleID)
	}
	return info.AppVer, nil
}

// CurrentVersionPS3 includes updates bundled with the registered base game.
func CurrentVersionPS3(entry rpcs3.Entry, hdd0Game string) (string, error) {
	if err := psn.ValidateTitleID(entry.TitleID); err != nil {
		return "", err
	}
	var current string
	if hdd0Game != "" {
		version, err := InstalledVersion(hdd0Game, entry.TitleID)
		if err != nil {
			return "", err
		}
		current = version
	}
	if entry.InstallDir != "" {
		for _, path := range []string{filepath.Join(entry.InstallDir, "PARAM.SFO"), filepath.Join(entry.InstallDir, "PS3_GAME", "PARAM.SFO")} {
			version, err := sfoVersion(path, entry.TitleID)
			if err != nil {
				return "", err
			}
			if version != "" {
				if PackageNeedsInstall(version, current) {
					current = version
				}
				break
			}
		}
	}
	return current, nil
}

func PackageNeedsInstall(packageVersion, installedVersion string) bool {
	if packageVersion == "" {
		return true
	}
	if installedVersion == "" {
		return true
	}
	return strings.Compare(packageVersion, installedVersion) > 0
}
