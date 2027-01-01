//go:build !windows

package process

import "fmt"

func cleanupWindowsJob(int) {}

func setWindowsJobCPUCap(_ int, _ float64) error {
	return fmt.Errorf("Windows Job Objects are unavailable on this platform")
}

func setWindowsJobMemoryCap(_ int, _ int64) error {
	return fmt.Errorf("Windows Job Objects are unavailable on this platform")
}

// applyWindowsLimits is a stub for non-Windows builds.
func applyWindowsLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	return LimiterResult{
		Status: "unavailable",
		Method: "none",
	}
}
