package core

import (
	"fmt"
	"math"
)

type HostProtection struct {
	Mode                 string  `json:"mode"` // Empty means warn for existing installations.
	CPUHeadroom          float64 `json:"cpuHeadroom"`
	MemoryHeadroomMB     int64   `json:"memoryHeadroomMB"`
	CPUWarningPercent    int     `json:"cpuWarningPercent"`
	MemoryWarningPercent int     `json:"memoryWarningPercent"`
}

func (p HostProtection) Validate() error {
	switch p.Mode {
	case "", "warn", "strict", "unrestricted":
	default:
		return fmt.Errorf("invalid host allocation mode %q", p.Mode)
	}
	if math.IsNaN(p.CPUHeadroom) || math.IsInf(p.CPUHeadroom, 0) || p.CPUHeadroom < 0 || p.MemoryHeadroomMB < 0 {
		return fmt.Errorf("invalid host headroom")
	}
	if p.CPUWarningPercent < 0 || p.CPUWarningPercent > 100 || p.MemoryWarningPercent < 0 || p.MemoryWarningPercent > 100 {
		return fmt.Errorf("warning thresholds must be 1–100 percent, or 0 for unset")
	}
	return nil
}

type Allocation struct {
	CPU      float64
	MemoryMB int64
}

// CheckAllocation compares configured caps, not live usage or physical reservations.
// Only manual actions may acknowledge warnings. Unknown capacity blocks strict mode.
func (p HostProtection) CheckAllocation(capacity SystemInfo, limit Allocation, manualOverride bool) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.Mode == "unrestricted" || p.Mode != "strict" && manualOverride {
		return nil
	}
	if limit.CPU > 0 && capacity.CPUCores <= 0 || limit.MemoryMB > 0 && capacity.TotalRAMMB <= 0 {
		return fmt.Errorf("host capacity unavailable; cannot verify %.2f CPU / %d MB of configured limits", limit.CPU, limit.MemoryMB)
	}
	if limit.CPU > max(0, float64(capacity.CPUCores)-p.CPUHeadroom) || limit.MemoryMB > max(0, capacity.TotalRAMMB-p.MemoryHeadroomMB) {
		return fmt.Errorf("configured limits (%.2f CPU / %d MB) exceed host capacity after headroom", limit.CPU, limit.MemoryMB)
	}
	return nil
}
