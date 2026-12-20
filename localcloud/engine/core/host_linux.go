package core

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func readHostCounters() (*cpuTimes, *int64) {
	var cpu *cpuTimes
	if file, err := os.Open("/proc/stat"); err == nil {
		line, err := bufio.NewReader(file).ReadSlice('\n')
		_ = file.Close()
		if err == nil {
			cpu = parseHostCPU(string(line))
		}
	}
	mem, _ := os.ReadFile("/proc/meminfo")
	return cpu, memoryAvailable(string(mem))
}

func parseHostCPU(line string) *cpuTimes {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return nil
	}
	var t cpuTimes
	// Guest times are included in user and nice; never add them twice.
	for i, value := range fields[1:min(9, len(fields))] {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return nil
		}
		if i == 3 || i == 4 {
			t.idle += n
		} else {
			t.busy += n
		}
	}
	return &t
}
