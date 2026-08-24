//go:build !linux && !windows

package process

import "os"

// killProcessGroup kills the process itself on non-Linux platforms.
// On Windows the Job Object limiter (os_limiter_windows.go) takes down the
// whole subtree when the job handle closes.
func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
