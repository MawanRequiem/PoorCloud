//go:build !linux

package process

import "fmt"

func setLinuxOwnedCPUCap(_ int, _ float64) error {
	return fmt.Errorf("cgroups are unavailable on this platform")
}

func setLinuxOwnedMemoryCap(_ int, _ int64) error {
	return fmt.Errorf("cgroups are unavailable on this platform")
}

// applyLinuxLimits is a stub for non-Linux builds.
func applyLinuxLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	return LimiterResult{
		Status: "unavailable",
		Method: "none",
	}
}

// detectLinuxLimiter is a stub for non-Linux builds.
func detectLinuxLimiter() string {
	return ""
}
