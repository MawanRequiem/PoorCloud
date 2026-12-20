package process

import (
	"os"
	"testing"
)

func TestApplyLimitsCurrentProcess(t *testing.T) {
	pid := os.Getpid()
	res := ApplyLimits(pid, 2048, 2.0)
	if res.Status != "enforced" && res.Status != "partial" && res.Status != "unavailable" {
		t.Fatalf("unexpected limiter status: %s", res.Status)
	}
	if res.Method == "" {
		t.Fatalf("expected non-empty limiter method")
	}
}

func TestApplyLimitsInvalidPID(t *testing.T) {
	// A nonexistent PID should return an error or handle gracefully
	res := ApplyLimits(-99999, 1024, 1.0)
	if res.Status == "enforced" {
		t.Fatalf("did not expect enforced status on invalid PID -99999")
	}
}
