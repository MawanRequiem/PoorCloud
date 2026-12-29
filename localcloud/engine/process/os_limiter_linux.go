//go:build linux

package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// applyLinuxLimits applies resource limits using the best available method.
func applyLinuxLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	if pid <= 1 || pid == os.Getpid() || memMB < 0 || memMB == 0 && cpuCores == 0 || uint64(memMB) > math.MaxInt64>>20 || cpuCores < 0 || math.IsNaN(cpuCores) || math.IsInf(cpuCores, 0) || cpuCores > float64(runtime.NumCPU()) {
		return LimiterResult{Status: "unavailable", Method: "none", Error: fmt.Errorf("invalid cgroup target or limit")}
	}
	limiterType := DetectLinuxLimiter()

	switch limiterType {
	case "cgroupsv2":
		scopeErr := applyCgroupsV2(pid, memMB, cpuCores)
		if scopeErr == nil {
			return LimiterResult{Status: "enforced", Method: "cgroupsv2"}
		}
		if errors.Is(scopeErr, os.ErrProcessDone) || errors.Is(scopeErr, os.ErrNotExist) {
			return LimiterResult{Status: "unavailable", Method: "none", Error: scopeErr}
		}
		if err := applyPosixLimits(pid, memMB, cpuCores); err != nil {
			return LimiterResult{Status: "unavailable", Method: "none", Error: errors.Join(scopeErr, err)}
		}
		return LimiterResult{Status: "partial", Method: "posix", Error: scopeErr}
	case "cgroupsv1":
		if memMB > 0 && cpuCores > 0 && applyCgroupsV1(pid, memMB, cpuCores) == nil {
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
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		if data, err := os.ReadFile("/sys/fs/cgroup/cgroup.controllers"); err == nil && len(data) > 0 {
			return "cgroupsv2"
		}
		// cgroups v1
		if _, err := os.Stat("/sys/fs/cgroup/memory"); err == nil {
			return "cgroupsv1"
		}
	}

	// Check for taskset/prlimit fallback
	if taskset, ok := linuxLimitExecutable("taskset"); ok && exec.Command(taskset, "--version").Run() == nil {
		return "posix"
	}

	return "none"
}

// systemd owns the scope lifetime and removes it after the last process exits.
// Attach only the launched PID; no service command or child environment crosses D-Bus.
func applyCgroupsV2(pid int, memMB int64, cpuCores float64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dbus.Connect("unix:path=/run/user/"+strconv.Itoa(os.Getuid())+"/bus", dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	type property struct {
		Name  string
		Value dbus.Variant
	}
	props := []property{{"PIDs", dbus.MakeVariant([]uint32{uint32(pid)})}}
	if memMB > 0 {
		props = append(props, property{"MemoryMax", dbus.MakeVariant(uint64(memMB) << 20)})
	}
	if cpuCores > 0 {
		props = append(props, property{"CPUQuotaPerSecUSec", dbus.MakeVariant(uint64(math.Round(cpuCores * 1e6)))}, property{"CPUQuotaPeriodUSec", dbus.MakeVariant(uint64(100000))})
	}
	manager := conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1")
	var units []struct {
		Name       string
		Properties []property
	}
	if err := manager.CallWithContext(ctx, "org.freedesktop.systemd1.Manager.StartTransientUnit", 0, scopeName(pid), "fail", props, units).Err; err != nil {
		return err
	}
	// StartTransientUnit queues a job. Never advertise enforcement until the
	// kernel reports this exact owner and both requested caps.
	for {
		group, err := verifyOwnedCgroup(pid)
		if err == nil {
			if memMB > 0 {
				data, err := os.ReadFile(filepath.Join(group, "memory.max"))
				if err != nil || strings.TrimSpace(string(data)) != strconv.FormatInt(memMB<<20, 10) {
					return fmt.Errorf("initial memory.max readback failed")
				}
			}
			if cpuCores > 0 {
				data, err := os.ReadFile(filepath.Join(group, "cpu.max"))
				if err != nil || strings.TrimSpace(string(data)) != fmt.Sprintf("%d 100000", int64(math.Round(cpuCores*100000))) {
					return fmt.Errorf("initial cpu.max readback failed")
				}
			}
			return nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Wait runs after limit setup. An unreaped child still has a /proc
		// entry but can no longer join the scope. comm may contain ')'.
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return err
		}
		if state := bytes.LastIndexByte(stat, ')') + 2; state < len(stat) && stat[state] == 'Z' {
			return os.ErrProcessDone
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func scopeName(pid int) string { return fmt.Sprintf("poorcloud-%d.scope", pid) }

func verifyOwnedCgroup(pid int) (string, error) {
	uid := os.Getuid()
	group := fmt.Sprintf("/user.slice/user-%d.slice/user@%d.service/app.slice/%s", uid, uid, scopeName(pid))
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
		// Moving a process into a scope does not transfer existing page charges.
		residentMB, _, usageErr := getProcessStats(pid)
		if err != nil || used > want || usageErr != nil || residentMB >= want>>20 {
			return fmt.Errorf("RAM cap is below observed use or usage is unavailable")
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

func linuxLimitExecutable(name string) (string, bool) {
	for _, dir := range []string{"/usr/bin", "/bin"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return path, true
		}
	}
	return "", false
}

// applyPosixLimits uses taskset for CPU affinity and prlimit for memory.
func applyPosixLimits(pid int, memMB int64, cpuCores float64) error {
	pidStr := strconv.Itoa(pid)
	taskset, hasTaskset := linuxLimitExecutable("taskset")
	prlimit, hasPrlimit := linuxLimitExecutable("prlimit")
	if cpuCores > 0 && !hasTaskset {
		return fmt.Errorf("taskset not found in /usr/bin or /bin")
	}
	if memMB > 0 && !hasPrlimit {
		return fmt.Errorf("prlimit not found in /usr/bin or /bin")
	}
	if cpuCores > 0 {
		last := max(0, int(math.Ceil(cpuCores))-1)
		if err := exec.Command(taskset, "-pc", "0-"+strconv.Itoa(last), pidStr).Run(); err != nil {
			return fmt.Errorf("taskset failed: %w", err)
		}
	}
	if memMB > 0 {
		if err := exec.Command(prlimit, "--pid="+pidStr, "--as="+strconv.FormatInt(memMB<<20, 10)).Run(); err != nil {
			return fmt.Errorf("prlimit failed: %w", err)
		}
	}
	return nil
}
