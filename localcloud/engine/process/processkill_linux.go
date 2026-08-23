//go:build linux

package process

import "syscall"

// killProcessGroup sends SIGKILL to the whole process group led by pid.
// Dev servers are spawned with Setpgid, so the group contains the runtime
// plus every child it forked (npm -> node -> workers). Killing only the
// leader orphans the rest.
func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
