//go:build linux

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ponytail: three-tier fallback using only exec.Command + /sys/fs/cgroup. No external deps.

// applyLinuxLimits applies resource limits using the best available method.
func applyLinuxLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	limiterType := detectLinuxLimiter()

	switch limiterType {
	case "cgroupsv2":
		if err := applyCgroupsV2(pid, memMB, cpuCores); err == nil {
			return LimiterResult{Status: "enforced", Method: "cgroupsv2"}
		}
		if err := applyPosixLimits(pid, memMB, cpuCores); err == nil {
			return LimiterResult{Status: "partial", Method: "posix"}
		} else {
			return LimiterResult{Status: "unavailable", Method: "none", Error: err}
		}
	case "cgroupsv1":
		if err := applyCgroupsV1(pid, memMB, cpuCores); err == nil {
			return LimiterResult{Status: "enforced", Method: "cgroupsv1"}
		}
		if err := applyPosixLimits(pid, memMB, cpuCores); err == nil {
			return LimiterResult{Status: "partial", Method: "posix"}
		} else {
			return LimiterResult{Status: "unavailable", Method: "none", Error: err}
		}
	case "posix":
		if err := applyPosixLimits(pid, memMB, cpuCores); err == nil {
			return LimiterResult{Status: "partial", Method: "posix"}
		} else {
			return LimiterResult{Status: "unavailable", Method: "none", Error: err}
		}
	default:
		return LimiterResult{
			Status: "unavailable",
			Method: "none",
			Error:  fmt.Errorf("no suitable limiter found for Linux"),
		}
	}
}

// detectLinuxLimiter caches the result of detecting the best available limiter.
func detectLinuxLimiter() string {
	// Check systemd + cgroups v2
	if exec.Command("systemctl", "--user", "--version").Run() == nil {
		if data, err := os.ReadFile("/sys/fs/cgroup/cgroup.controllers"); err == nil && len(data) > 0 {
			return "cgroupsv2"
		}
		// cgroups v1
		if _, err := os.Stat("/sys/fs/cgroup/memory"); err == nil {
			return "cgroupsv1"
		}
	}

	// Check for taskset/prlimit fallback
	if exec.Command("taskset", "--version").Run() == nil {
		return "posix"
	}

	return "none"
}

// applyCgroupsV2 sets memory.max and cpu.max for cgroups v2.
// Returns nil ONLY when native cgroups v2 limits are actually applied.
// Does NOT fall back to POSIX — the caller handles fallback with honest method labeling.
func applyCgroupsV2(pid int, memMB int64, cpuCores float64) error {
	userCgroup := "/sys/fs/cgroup" + ownedCgroupPath(pid)
	if err := os.MkdirAll(userCgroup, 0755); err != nil {
		return fmt.Errorf("cgroups v2 mkdir failed: %w", err)
	}
	if err := writeCgroupV2Limits(userCgroup, pid, memMB, cpuCores); err != nil {
		return fmt.Errorf("cgroups v2 limits failed: %w", err)
	}
	fmt.Printf("[OS Limiter] Linux (cgroups v2 native): Restricted PID %d to %d MB RAM, %0.1f CPU\n", pid, memMB, cpuCores)
	return nil
}

func ownedCgroupPath(pid int) string {
	return fmt.Sprintf("/user.slice/user-%d.slice/localcloud-%d", os.Getuid(), pid)
}

func verifyOwnedCgroup(pid int) (string, error) {
	group := ownedCgroupPath(pid)
	membership, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	if !strings.Contains("\n"+string(membership)+"\n", "\n0::"+group+"\n") {
		return "", fmt.Errorf("process is no longer in its owned cgroup")
	}
	return "/sys/fs/cgroup" + group, nil
}

func setLinuxOwnedCPUCap(pid int, cores float64) error {
	group, err := verifyOwnedCgroup(pid)
	if err != nil {
		return err
	}
	return setCgroupCPUCap(filepath.Join(group, "cpu.max"), cores)
}

func setLinuxOwnedMemoryCap(pid int, memoryMB int64) error {
	group, err := verifyOwnedCgroup(pid)
	if err != nil {
		return err
	}
	path := filepath.Join(group, "memory.max")
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	old, err := strconv.ParseInt(strings.TrimSpace(string(before)), 10, 64)
	if err != nil {
		return fmt.Errorf("existing RAM cap is not bounded: %w", err)
	}
	verify := func(want int64) error {
		// Refuse reductions if peak usage is unavailable or above the cap.
		peak, err := os.ReadFile(filepath.Join(group, "memory.peak"))
		if err != nil {
			return err
		}
		used, err := strconv.ParseInt(strings.TrimSpace(string(peak)), 10, 64)
		if err != nil || used > want {
			return fmt.Errorf("RAM cap is below observed peak cgroup memory, or usage is unavailable")
		}
		value := strconv.FormatInt(want, 10)
		if err := os.WriteFile(path, []byte(value), 0); err != nil {
			return err
		}
		got, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(got)) != value {
			return fmt.Errorf("memory.max readback differs")
		}
		return err
	}
	if err := verify(memoryMB << 20); err != nil {
		got, readErr := os.ReadFile(path)
		if readErr == nil && strings.TrimSpace(string(got)) == strconv.FormatInt(old, 10) {
			return err
		}
		if restore := verify(old); restore != nil {
			return errors.Join(ErrLimitStateUnknown, err, restore)
		}
		return err
	}
	return nil
}

func writeCgroupV2Limits(dir string, pid int, memMB int64, cpuCores float64) error {
	if err := os.WriteFile(filepath.Join(dir, "memory.max"), []byte(fmt.Sprintf("%dM", memMB)), 0644); err != nil {
		return fmt.Errorf("write memory.max: %w", err)
	}
	period := 100000
	quota := int(float64(period) * cpuCores)
	if err := os.WriteFile(filepath.Join(dir, "cpu.max"), []byte(fmt.Sprintf("%d %d", quota, period)), 0644); err != nil {
		return fmt.Errorf("write cpu.max: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(strconv.Itoa(pid)), 0644); err != nil {
		return fmt.Errorf("attach pid to cgroup: %w", err)
	}
	return nil
}

// applyCgroupsV1 writes directly to cgroup control files for old systemd.
func applyCgroupsV1(pid int, memMB int64, cpuCores float64) error {
	pidStr := strconv.Itoa(pid)

	// Memory limit
	memPath := fmt.Sprintf("/sys/fs/cgroup/memory/user.slice/localcloud-%d", pid)
	if err := os.MkdirAll(memPath, 0755); err != nil {
		return fmt.Errorf("cgroups v1 mkdir memory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(memPath, "memory.limit_in_bytes"),
		[]byte(fmt.Sprintf("%d", memMB*1024*1024)), 0644); err != nil {
		return fmt.Errorf("cgroups v1 write memory limit: %w", err)
	}
	if err := os.WriteFile(filepath.Join(memPath, "tasks"),
		[]byte(pidStr), 0644); err != nil {
		return fmt.Errorf("cgroups v1 attach process to memory group: %w", err)
	}

	// CPU limit
	cpuPath := fmt.Sprintf("/sys/fs/cgroup/cpu/user.slice/localcloud-%d", pid)
	if err := os.MkdirAll(cpuPath, 0755); err != nil {
		return fmt.Errorf("cgroups v1 mkdir cpu: %w", err)
	}

	// Set CPU quota (period = 100000us, quota = period * cores)
	period := int64(100000)
	quota := int64(float64(period) * cpuCores)
	if err := os.WriteFile(filepath.Join(cpuPath, "cpu.cfs_quota_us"),
		[]byte(fmt.Sprintf("%d", quota)), 0644); err != nil {
		return fmt.Errorf("cgroups v1 write cpu quota: %w", err)
	}
	if err := os.WriteFile(filepath.Join(cpuPath, "tasks"),
		[]byte(pidStr), 0644); err != nil {
		return fmt.Errorf("cgroups v1 attach process to CPU group: %w", err)
	}

	fmt.Printf("[OS Limiter] Linux (cgroups v1): Restricted PID %d to %d MB RAM, %0.1f CPU\n", pid, memMB, cpuCores)
	return nil
}

// applyPosixLimits uses taskset for CPU affinity and prlimit for memory.
func applyPosixLimits(pid int, memMB int64, cpuCores float64) error {
	pidStr := strconv.Itoa(pid)
	cores := int(cpuCores)
	if cores < 1 {
		cores = 1
	}
	coreRange := fmt.Sprintf("0-%d", cores-1)

	// CPU affinity via taskset
	if err := exec.Command("taskset", "-c", coreRange, "-p", pidStr).Run(); err != nil {
		return fmt.Errorf("taskset failed: %w", err)
	}

	// Memory limit via prlimit (address space)
	memBytes := memMB * 1024 * 1024
	if err := exec.Command("prlimit",
		fmt.Sprintf("--pid=%s", pidStr),
		fmt.Sprintf("--as=%d", memBytes),
	).Run(); err != nil {
		return fmt.Errorf("prlimit failed: %w", err)
	}

	fmt.Printf("[OS Limiter] Linux (posix fallback): Restricted PID %d to %d MB RAM, %0.1f CPU\n", pid, memMB, cpuCores)
	return nil
}
