//go:build !windows

package process

import "os"

func prepareLogArchive(dir string) error {
	return os.MkdirAll(dir, 0700)
}
