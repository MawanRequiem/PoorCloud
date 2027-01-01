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

// getSingleProcessStats returns ramMB and cpuTimeMs for a single PID.
func getSingleProcessStats(pid int) (int64, int64, error) {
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

	statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, err
	}

	cpuTicks, err := parseCPUTicks(statBytes)
	if err != nil {
		return 0, 0, err
	}

	cpuTimeMs := cpuTicks * 10
	return ramMB, cpuTimeMs, nil
}

// getProcessStats aggregates resource usage for the process and its subprocesses
// belonging to the same process group (pgid = pid).
func getProcessStats(pid int) (int64, int64, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return getSingleProcessStats(pid)
	}

	pidStr := strconv.Itoa(pid)
	var totalPages int64
	var totalCpuTicks int64
	matched := 0

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		childPID := entry.Name()
		if len(childPID) == 0 || childPID[0] < '0' || childPID[0] > '9' {
			continue
		}

		statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%s/stat", childPID))
		if err != nil {
			continue
		}

		closeParen := strings.LastIndex(string(statBytes), ")")
		if closeParen < 0 {
			continue
		}
		fields := strings.Fields(string(statBytes)[closeParen+1:])
		if len(fields) < 13 {
			continue
		}

		// Field index 2 is pgrp
		if fields[2] != pidStr {
			continue
		}

		statmBytes, err := os.ReadFile(fmt.Sprintf("/proc/%s/statm", childPID))
		if err == nil {
			statmFields := strings.Fields(string(statmBytes))
			if len(statmFields) >= 2 {
				if pages, err := strconv.ParseInt(statmFields[1], 10, 64); err == nil {
					totalPages += pages
				}
			}
		}

		if cpuTicks, err := parseCPUTicks(statBytes); err == nil {
			totalCpuTicks += cpuTicks
		}
		matched++
	}

	if matched == 0 {
		return getSingleProcessStats(pid)
	}

	pageSize := int64(os.Getpagesize())
	ramMB := (totalPages * pageSize) / 1024 / 1024
	cpuTimeMs := totalCpuTicks * 10

	return ramMB, cpuTimeMs, nil
}
