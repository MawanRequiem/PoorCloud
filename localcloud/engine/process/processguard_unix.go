//go:build !windows

package process

import (
	"os"
	"syscall"
)

// IsProcessRunning reports whether pid is alive using signal 0, which
// performs the liveness check without actually delivering a signal.
func IsProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}
