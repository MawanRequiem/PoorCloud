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
