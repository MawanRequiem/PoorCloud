//go:build windows

package process

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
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
var windowsJobMu sync.Mutex // serializes updates with termination and handle close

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
		cpuInfo := windowsCPUCap(cpuCores)

		ret, _, err = procSetInformationJobObject.Call(
			jobHandle,
			jobObjectCpuRateControlInformation,
			uintptr(unsafe.Pointer(&cpuInfo)),
			uintptr(unsafe.Sizeof(cpuInfo)),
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

func windowsCPUCap(cores float64) jobObjectCpuRateControlInfo {
	rate := math.Round(cores * 10000 / float64(runtime.NumCPU()))
	return jobObjectCpuRateControlInfo{cpuRateControlEnable | cpuRateControlHardCap, uint32(min(10000, max(1, rate)))}
}

func setWindowsJobCPUCap(pid int, cores float64) error {
	windowsJobMu.Lock()
	defer windowsJobMu.Unlock()
	value, ok := activeJobs.Load(pid)
	if !ok {
		return fmt.Errorf("process has no owned Job Object")
	}
	job := windows.Handle(value.(uintptr))
	query := func() (info jobObjectCpuRateControlInfo, err error) {
		err = windows.QueryInformationJobObject(job, jobObjectCpuRateControlInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
		return
	}
	set := func(info jobObjectCpuRateControlInfo) error {
		_, err := windows.SetInformationJobObject(job, jobObjectCpuRateControlInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
		return err
	}
	before, err := query()
	if err != nil {
		return fmt.Errorf("read existing Job Object CPU limit: %w", err)
	}
	verify := func(want jobObjectCpuRateControlInfo) error {
		if err := set(want); err != nil {
			return err
		}
		got, err := query()
		if err == nil && got != want {
			err = fmt.Errorf("Job Object CPU limit readback differs from requested cap")
		}
		return err
	}
	if err := verify(windowsCPUCap(cores)); err != nil {
		if rollback := verify(before); rollback != nil {
			return errors.Join(ErrLimitStateUnknown, err, fmt.Errorf("restore previous Job Object CPU cap: %w", rollback))
		}
		return err
	}
	return nil
}

func setWindowsJobMemoryCap(pid int, memoryMB int64) error {
	windowsJobMu.Lock()
	defer windowsJobMu.Unlock()
	value, ok := activeJobs.Load(pid)
	if !ok {
		return fmt.Errorf("process has no owned Job Object")
	}
	job := windows.Handle(value.(uintptr))
	query := func() (info jobObjectExtendedLimitInfo, err error) {
		err = windows.QueryInformationJobObject(job, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
		return
	}
	before, err := query()
	if err != nil {
		return err
	}
	cap := uintptr(memoryMB) << 20
	// ponytail: documented peak commit is a conservative upper bound on current
	// usage. Reductions below peak require restart until a documented live
	// job-wide current-commit query is available.
	if cap < before.PeakJobMemoryUsed {
		return fmt.Errorf("requested RAM cap is below observed peak job commit; restart required")
	}
	if before.BasicLimitInformation.LimitFlags&jobObjectLimitJobMemory == 0 {
		return fmt.Errorf("job memory limit was not enabled")
	}
	verify := func(want uintptr) error {
		info, err := query()
		if err != nil {
			return err
		}
		if want < info.PeakJobMemoryUsed {
			return fmt.Errorf("RAM cap is below observed peak job commit")
		}
		info.JobMemoryLimit = want
		if _, err := windows.SetInformationJobObject(job, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			return err
		}
		actual, err := query()
		if err == nil && actual.JobMemoryLimit != want {
			return fmt.Errorf("Job Object RAM cap readback differs")
		}
		return err
	}
	if err := verify(cap); err != nil {
		actual, queryErr := query()
		if queryErr == nil && actual.JobMemoryLimit == before.JobMemoryLimit {
			return err
		}
		if rollback := verify(before.JobMemoryLimit); rollback != nil {
			return errors.Join(ErrLimitStateUnknown, err, rollback)
		}
		return err
	}
	return nil
}

// cleanupWindowsJob terminates all processes in the Job Object for the given PID.
func cleanupWindowsJob(pid int) {
	windowsJobMu.Lock()
	h, ok := activeJobs.LoadAndDelete(pid)
	windowsJobMu.Unlock()
	if !ok {
		return
	}
	job := windows.Handle(h.(uintptr))
	defer windows.CloseHandle(job)

	const maxPIDs = 4096
	type processIDList struct {
		Assigned uint32
		Count    uint32
		IDs      [maxPIDs]uintptr
	}
	buffer := new(processIDList)
	if err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(buffer)),
		uint32(unsafe.Sizeof(*buffer)),
		nil,
	); err != nil {
		_ = windows.TerminateJobObject(job, 1)
		return
	}
	count := min(int(buffer.Count), maxPIDs)
	handles := make([]windows.Handle, 0, count)
	defer func() {
		for _, handle := range handles {
			_ = windows.CloseHandle(handle)
		}
	}()
	for _, processID := range buffer.IDs[:count] {
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(processID))
		if err == nil {
			handles = append(handles, handle)
		}
	}

	// Open handles first: termination may complete quickly; one shared deadline
	// keeps total cleanup waiting bounded regardless of the number of processes.
	_ = windows.TerminateJobObject(job, 1)
	deadline := time.Now().Add(time.Second)
	for _, handle := range handles {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		milliseconds := uint32((remaining + time.Millisecond - 1) / time.Millisecond)
		_, _ = windows.WaitForSingleObject(handle, milliseconds)
	}
}
