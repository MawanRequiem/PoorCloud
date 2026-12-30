//go:build windows

package runtimes

import (
	"os"

	"golang.org/x/sys/windows"
)

func stageMarkerFlags() int {
	return os.O_RDWR
}

func lockRuntimeStage(f *os.File) error {
	var overlapped windows.Overlapped
	overlapped.Offset = 4096
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped)
}
