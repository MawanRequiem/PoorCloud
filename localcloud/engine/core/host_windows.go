package core

import (
	"syscall"
	"unsafe"
)

var getSystemTimes = kernel32.NewProc("GetSystemTimes")

func readHostCounters() (*cpuTimes, *int64) {
	var idle, kernel, user syscall.Filetime
	var cpu *cpuTimes
	ok, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	ticks := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	if ok != 0 && ticks(kernel) >= ticks(idle) {
		cpu = &cpuTimes{busy: ticks(kernel) - ticks(idle) + ticks(user), idle: ticks(idle)}
	}
	var mem memoryStatusEx
	mem.Length = uint32(unsafe.Sizeof(mem))
	ok, _, _ = procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&mem)))
	if ok == 0 {
		return cpu, nil
	}
	available := int64(mem.AvailPhys / 1024 / 1024)
	return cpu, &available
}
