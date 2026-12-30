//go:build !windows

package runtimes

import (
	"os"

	"golang.org/x/sys/unix"
)

func stageMarkerFlags() int {
	return os.O_RDWR | unix.O_NONBLOCK | unix.O_NOFOLLOW
}

func lockRuntimeStage(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
