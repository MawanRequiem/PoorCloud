//go:build !linux

package process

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
