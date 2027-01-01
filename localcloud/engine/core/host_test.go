package core

import "testing"

func TestHostCPUDelta(t *testing.T) {
	old := cpuTimes{busy: 100, idle: 100}
	if got := cpuLoad(old, cpuTimes{busy: 125, idle: 175}); got == nil || *got != 25 {
		t.Fatalf("load = %v", got)
	}
	for _, sample := range []cpuTimes{old, {busy: 99, idle: 200}, {busy: 200, idle: 99}} {
		if cpuLoad(old, sample) != nil {
			t.Fatalf("invalid delta accepted: %+v", sample)
		}
	}
}

func TestHostMemoryAvailability(t *testing.T) {
	if got := memoryAvailable("MemTotal: 8192 kB\nMemAvailable: 6144 kB\n"); got == nil || *got != 6 {
		t.Fatalf("available = %v", got)
	}
	if memoryAvailable("MemFree: 100 kB\n") != nil {
		t.Fatal("free memory is not an estimate of available memory")
	}
	if got := memoryAvailable("MemAvailable: 0 kB\n"); got == nil || *got != 0 {
		t.Fatal("zero available memory is a valid reading")
	}
}

func TestHostAllocationModes(t *testing.T) {
	capacity := SystemInfo{CPUCores: 8, TotalRAMMB: 16384}
	for _, tc := range []struct {
		name, mode        string
		capacity          SystemInfo
		limit             Allocation
		override, blocked bool
	}{
		{"exact boundary", "strict", capacity, Allocation{6, 12288}, false, false},
		{"strict cannot be overridden", "strict", capacity, Allocation{6, 12289}, true, true},
		{"missing capacity", "strict", SystemInfo{}, Allocation{1, 512}, true, true},
		{"unattended warning", "", capacity, Allocation{7, 512}, false, true},
		{"manual acknowledgement", "warn", capacity, Allocation{7, 512}, true, false},
		{"unrestricted", "unrestricted", capacity, Allocation{7, 512}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := HostProtection{Mode: tc.mode, CPUHeadroom: 2, MemoryHeadroomMB: 4096}
			if err := p.CheckAllocation(tc.capacity, tc.limit, tc.override); (err != nil) != tc.blocked {
				t.Fatalf("blocked=%t, want %t (err=%v)", err != nil, tc.blocked, err)
			}
		})
	}
}
