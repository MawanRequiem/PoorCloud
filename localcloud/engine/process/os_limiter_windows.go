//go:build windows

package process

import (
	"fmt"
	"golang.org/x/sys/windows"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// ponytail: direct kernel32 syscalls for Windows Job Objects. No external deps.

var (
	kernel32DLL                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject          = kernel32DLL.NewProc("CreateJobObjectW")
	procOpenProcess              = kernel32DLL.NewProc("OpenProcess")
	procAssignProcessToJobObject = kernel32DLL.NewProc("AssignProcessToJobObject")
	procSetInformationJobObject  = kernel32DLL.NewProc("SetInformationJobObject")
	procCloseHandle              = kernel32DLL.NewProc("CloseHandle")
	procTerminateJobObject       = kernel32DLL.NewProc("TerminateJobObject")
)

const (
	jobObjectExtendedLimitInformation  = 9
	jobObjectCpuRateControlInformation = 15

	jobObjectLimitJobMemory      = 0x00000200
	jobObjectLimitKillOnJobClose = 0x00002000

	cpuRateControlEnable  = 0x00000001
	cpuRateControlHardCap = 0x00000004

	processSetQuota  = 0x0100
	processTerminate = 0x0001
)

type jobObjectExtendedLimitInfo = windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION

type jobObjectCpuRateControlInfo struct {
	ControlFlags uint32
	CpuRate      uint32
}

var activeJobs sync.Map

// applyWindowsLimits creates a Job Object and assigns the process to it.
func applyWindowsLimits(pid int, memMB int64, cpuCores float64) LimiterResult {
	jobHandle, _, err := procCreateJobObject.Call(0, 0)
	if jobHandle == 0 {
		return LimiterResult{Status: "unavailable", Method: "windows_job", Error: fmt.Errorf("CreateJobObject failed: %w", err)}
	}

	processHandle, _, err := procOpenProcess.Call(
		uintptr(processSetQuota|processTerminate),
		0,
		uintptr(pid),
	)
	if processHandle == 0 {
		procCloseHandle.Call(jobHandle)
		return LimiterResult{Status: "unavailable", Method: "windows_job", Error: fmt.Errorf("OpenProcess failed for PID %d: %w", pid, err)}
	}

	ret, _, err := procAssignProcessToJobObject.Call(jobHandle, processHandle)
	if ret == 0 {
		procCloseHandle.Call(processHandle)
		procCloseHandle.Call(jobHandle)
		return LimiterResult{Status: "unavailable", Method: "windows_job", Error: fmt.Errorf("AssignProcessToJobObject failed: %w", err)}
	}

	// Always set Kill on Job Close independently of quotas so cleanup works reliably
	info := &jobObjectExtendedLimitInfo{}
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose

	if memMB > 0 {
		info.BasicLimitInformation.LimitFlags |= jobObjectLimitJobMemory
		info.JobMemoryLimit = uintptr(memMB * 1024 * 1024)
	}

	ret, _, err = procSetInformationJobObject.Call(
		jobHandle,
		jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(info)),
		uintptr(unsafe.Sizeof(*info)),
	)
	if ret == 0 {
		procCloseHandle.Call(processHandle)
		procCloseHandle.Call(jobHandle)
		return LimiterResult{Status: "unavailable", Method: "windows_job", Error: fmt.Errorf("SetInformationJobObject memory limit failed: %w", err)}
	}

	// CPU limit: rate in hundredths of a percent (1-10000) of entire machine
	if cpuCores > 0 {
		numCPU := float64(runtime.NumCPU())
		if numCPU < 1 {
			numCPU = 1
		}
		rate := uint32(math.Round((cpuCores / numCPU) * 10000.0))
		if rate < 1 {
			rate = 1
		}
		if rate > 10000 {
			rate = 10000
		}

		cpuInfo := &jobObjectCpuRateControlInfo{}
		cpuInfo.ControlFlags = cpuRateControlEnable | cpuRateControlHardCap
		cpuInfo.CpuRate = rate

		ret, _, err = procSetInformationJobObject.Call(
			jobHandle,
			jobObjectCpuRateControlInformation,
			uintptr(unsafe.Pointer(cpuInfo)),
			uintptr(unsafe.Sizeof(*cpuInfo)),
		)
		if ret == 0 {
			procCloseHandle.Call(processHandle)
			activeJobs.Store(pid, jobHandle)
			return LimiterResult{Status: "partial", Method: "windows_job", Error: fmt.Errorf("CPU limit could not be applied: %w", err)}
		}
	}

	procCloseHandle.Call(processHandle)
	activeJobs.Store(pid, jobHandle)

	fmt.Printf("[OS Limiter] Windows: Restricted PID %d to %d MB RAM, %0.1f CPU via Job Objects\n", pid, memMB, cpuCores)
	return LimiterResult{Status: "enforced", Method: "windows_job"}
}

// cleanupWindowsJob terminates all processes in the Job Object for the given PID.
func cleanupWindowsJob(pid int) {
	if h, ok := activeJobs.Load(pid); ok {
		handle := h.(uintptr)
		procTerminateJobObject.Call(handle, 1)
		procCloseHandle.Call(handle)
		activeJobs.Delete(pid)
	}
}
