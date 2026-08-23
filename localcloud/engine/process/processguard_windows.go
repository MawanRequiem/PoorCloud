//go:build windows

package process

import (
	"golang.org/x/sys/windows"
)

// stillActive is STILL_ACTIVE: the exit code returned while a process lives.
const stillActive = uint32(259)

// IsProcessRunning reports whether pid is alive using GetExitCodeProcess.
func IsProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)

	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}
