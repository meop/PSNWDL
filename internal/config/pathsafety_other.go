//go:build !windows

package config

import "os"

func isReparse(info os.FileInfo) bool { return false }
