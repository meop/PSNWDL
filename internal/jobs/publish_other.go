//go:build !windows

package jobs

import "os"

func publishDownload(source, destination string) error {
	return os.Link(source, destination)
}
