//go:build linux

package process

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// parseCPUTicks extracts utime+stime (in clock ticks) from /proc/[pid]/stat
// contents. The comm field may contain spaces and parentheses, so everything
// before the LAST ')' is skipped instead of naively splitting fields.
func parseCPUTicks(statData []byte) (int64, error) {
	closeParen := strings.LastIndex(string(statData), ")")
	if closeParen < 0 {
		return 0, fmt.Errorf("invalid stat format: no comm terminator")
	}
	fields := strings.Fields(string(statData)[closeParen+1:])
	if len(fields) < 13 {
		return 0, fmt.Errorf("invalid stat format")
	}
	utime, err := strconv.ParseInt(fields[11], 10, 64) // field 14
	if err != nil {
		return 0, err
	}
	stime, err := strconv.ParseInt(fields[12], 10, 64) // field 15
	if err != nil {
		return 0, err
	}
	return utime + stime, nil
}

func getProcessStats(pid int) (int64, int64, error) {
	// Memory usage from statm resident pages
	statmBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0, 0, err
	}
	statmFields := strings.Fields(string(statmBytes))
	if len(statmFields) < 2 {
		return 0, 0, fmt.Errorf("invalid statm format")
	}
	residentPages, err := strconv.ParseInt(statmFields[1], 10, 64)
	if err != nil {
		return 0, 0, err
	}
	pageSize := int64(os.Getpagesize())
	ramMB := (residentPages * pageSize) / 1024 / 1024

	// CPU times (utime + stime)
	statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, err
	}

	cpuTicks, err := parseCPUTicks(statBytes)
	if err != nil {
		return 0, 0, err
	}

	// utime + stime in clock ticks. Multiply by 10 to get approximate milliseconds
	cpuTimeMs := cpuTicks * 10

	return ramMB, cpuTimeMs, nil
}
