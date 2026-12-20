package process

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// ponytail: dispatcher only. Platform-specific files do the real work.

type LimiterResult struct {
	Status string `json:"status"` // "enforced", "partial", "unavailable"
	Method string `json:"method"` // "cgroupsv2", "cgroupsv1", "posix", "windows_job", "none"
	Error  error  `json:"error,omitempty"`
}

var (
	linuxLimiterType string
	linuxLimiterOnce sync.Once
)

// LimitResources restricts CPU and RAM usage of the process with the given PID.
func LimitResources(pid int, memoryMb int64, cpuCores float64) error {
	res := ApplyLimits(pid, memoryMb, cpuCores)
	return res.Error
}

// ApplyLimits applies resource limits and reports honest capability status.
func ApplyLimits(pid int, memoryMb int64, cpuCores float64) LimiterResult {
	switch runtime.GOOS {
	case "windows":
		return applyWindowsLimits(pid, memoryMb, cpuCores)
	case "linux":
		return applyLinuxLimits(pid, memoryMb, cpuCores)
	default:
		return LimiterResult{
			Status: "unavailable",
			Method: "none",
			Error:  fmt.Errorf("unsupported OS: %s", runtime.GOOS),
		}
	}
}

var ErrLimitStateUnknown = errors.New("live limit could not be reconciled")

// SupportsLiveCPUCap reports whether the current owner can attempt readback-verified updates.
func (rc *RunningCommand) SupportsLiveCPUCap(cores float64) bool {
	return cores > 0 && cores <= float64(runtime.NumCPU()) && rc.limits.Status == "enforced" &&
		(rc.limits.Method == "windows_job" || rc.limits.Method == "cgroupsv2")
}

// SetLiveCPUCap updates an existing, enforced process owner without restarting it.
// ponytail: only verified Job Objects and cgroups v2; other limiters need restart.
func (rc *RunningCommand) SetLiveCPUCap(cores float64) error {
	if cores <= 0 || cores > float64(runtime.NumCPU()) || math.IsNaN(cores) {
		return fmt.Errorf("CPU cap must be positive and no greater than host capacity")
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.exited || rc.Stopping.Load() {
		return fmt.Errorf("process owner is no longer running")
	}
	if rc.limits.Status == "enforced" {
		switch rc.limits.Method {
		case "windows_job":
			return setWindowsJobCPUCap(rc.PID, cores)
		case "cgroupsv2":
			return setLinuxOwnedCPUCap(rc.PID, cores)
		}
	}
	return fmt.Errorf("live CPU limits are unavailable for this process owner")
}

// SupportsLiveMemoryCap reports whether a verified owner can attempt a RAM change.
func (rc *RunningCommand) SupportsLiveMemoryCap() bool {
	return rc.limits.Status == "enforced" && (rc.limits.Method == "windows_job" || rc.limits.Method == "cgroupsv2")
}

func (rc *RunningCommand) SetLiveMemoryCap(memoryMB int64) error {
	if memoryMB <= 0 || memoryMB > 1048576 || uint64(memoryMB)<<20 > uint64(^uintptr(0)) {
		return fmt.Errorf("invalid memory cap")
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.exited || rc.Stopping.Load() || !rc.SupportsLiveMemoryCap() {
		return fmt.Errorf("live memory limits unavailable for this process owner")
	}
	if rc.limits.Method == "windows_job" {
		return setWindowsJobMemoryCap(rc.PID, memoryMB)
	}
	return setLinuxOwnedMemoryCap(rc.PID, memoryMB)
}

func setCgroupCPUCap(path string, cores float64) error {
	before, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fields := strings.Fields(string(before))
	if len(fields) != 2 {
		return fmt.Errorf("invalid cpu.max value")
	}
	period, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || period < 1000 || period > 1000000 {
		return fmt.Errorf("invalid cpu.max period")
	}
	quota := max(1000, int64(math.Round(float64(period)*cores)))
	writeAndVerify := func(value string) error {
		if err := os.WriteFile(path, []byte(value), 0); err != nil {
			return err
		}
		actual, err := os.ReadFile(path)
		if err == nil && strings.Join(strings.Fields(string(actual)), " ") != value {
			return fmt.Errorf("cpu.max readback differs from requested cap")
		}
		return err
	}
	if err := writeAndVerify(fmt.Sprintf("%d %d", quota, period)); err != nil {
		if rollback := writeAndVerify(strings.Join(fields, " ")); rollback != nil {
			return errors.Join(ErrLimitStateUnknown, err, fmt.Errorf("restore previous cpu.max: %w", rollback))
		}
		return err
	}
	return nil
}

// DetectLinuxLimiter returns the detected Linux limiter tier.
func DetectLinuxLimiter() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	linuxLimiterOnce.Do(func() {
		linuxLimiterType = detectLinuxLimiter()
	})
	return linuxLimiterType
}
