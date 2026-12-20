//go:build !windows

package process

// applyWindowsLimits is a stub for non-Windows builds.
func applyWindowsLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	return LimiterResult{
		Status: "unavailable",
		Method: "none",
	}
}
