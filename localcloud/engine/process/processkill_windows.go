//go:build windows

package process

import "os"

// killProcessGroup on Windows terminates the process AND every descendant
// tracked in its Job Object. Killing only the direct child (npm) would
// orphan the actual dev server and leave the port occupied.
func killProcessGroup(pid int) {
	cleanupWindowsJob(pid)
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
