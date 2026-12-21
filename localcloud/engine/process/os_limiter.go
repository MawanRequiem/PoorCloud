package process

import (
	"fmt"
	"runtime"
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
