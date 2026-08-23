//go:build linux

package process

import (
	"os"
	"testing"
)

// Regression: /proc/[pid]/stat field indexes were computed with
// strings.Fields over the WHOLE line, but the comm field (2nd) can contain
// spaces and parentheses ("(Web Content)"), shifting every later field and
// silently reading garbage as CPU times.
func TestParseCPUTicksWithSpacesInComm(t *testing.T) {
	// Fields: pid=1, comm="(my proc name here)", state=R,
	// then fields 4..15; utime(field14)=100, stime(field15)=50.
	data := []byte("123 (my proc name here) R 1 2 3 4 5 6 7 8 9 10 100 50 0 0")

	ticks, err := parseCPUTicks(data)
	if err != nil {
		t.Fatal(err)
	}
	if ticks != 150 {
		t.Fatalf("parseCPUTicks = %d, want 150 (utime+stime)", ticks)
	}

	// Plain comm without spaces still parses.
	// After "pid (comm)": S=f3, fillers f4..f13, utime=30(f14), stime=20(f15).
	data = []byte("42 (node) S 1 1 1 0 -1 0 0 0 0 0 30 20 0 0 0 0 0 0")
	if ticks, err := parseCPUTicks(data); err != nil || ticks != 50 {
		t.Fatalf("plain comm: ticks=%d err=%v, want 50 nil", ticks, err)
	}
}

// Integration guard: parsing the live process must not error.
func TestParseCPUTicksLiveProcess(t *testing.T) {
	data, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Skip("no /proc available")
	}
	ticks, err := parseCPUTicks(data)
	if err != nil {
		t.Fatalf("live /proc/self/stat parse failed: %v", err)
	}
	if ticks < 0 {
		t.Fatalf("negative cpu ticks: %d", ticks)
	}
}
