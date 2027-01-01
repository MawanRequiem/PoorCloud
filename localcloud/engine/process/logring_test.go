package process

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestLogRingCapacityAndTruncation(t *testing.T) {
	ResetLogStoreForTesting()

	projectID := "proj-log-1"
	runID := "run-1"

	// 1. Appending lines
	lines := []string{"line 1", "line 2", "line 3"}
	AppendProjectLogs(projectID, runID, lines)

	entries := GetProjectLogs(projectID)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if entries[0].Text != "line 1" || entries[0].Seq != 1 {
		t.Fatalf("unexpected entry 0: %+v", entries[0])
	}

	// 2. Line length truncation (MaxLineLength = 4096)
	longLine := strings.Repeat("a", 5000)
	AppendProjectLogs(projectID, runID, []string{longLine})

	entries = GetProjectLogs(projectID)
	if len(entries) != 4 {
		t.Fatalf("expected 4 entries, got %d", len(entries))
	}
	last := entries[3]
	if !strings.Contains(last.Text, "… (truncated)") {
		t.Fatalf("expected truncated marker, got: %s", last.Text[:50])
	}
	if len(last.Text) > MaxLineLength+len("… (truncated)") {
		t.Fatalf("line length too large: %d", len(last.Text))
	}

	// 3. MaxLinesPerProject capacity enforcement (1000 lines)
	bulk := make([]string, 1200)
	for i := 0; i < 1200; i++ {
		bulk[i] = fmt.Sprintf("bulk %d", i)
	}
	AppendProjectLogs(projectID, runID, bulk)

	entries = GetProjectLogs(projectID)
	if len(entries) > MaxLinesPerProject {
		t.Fatalf("entries count %d exceeds MaxLinesPerProject (%d)", len(entries), MaxLinesPerProject)
	}
	if entries[len(entries)-1].Text != "bulk 1199" {
		t.Fatalf("last entry want 'bulk 1199', got %q", entries[len(entries)-1].Text)
	}

	// 4. Clear logs
	ClearProjectLogs(projectID)
	entries = GetProjectLogs(projectID)
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(entries))
	}
}

func TestLogRingConcurrentAccess(t *testing.T) {
	ResetLogStoreForTesting()

	var wg sync.WaitGroup
	for p := 0; p < 5; p++ {
		pid := fmt.Sprintf("p-%d", p)
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				lines := []string{fmt.Sprintf("w%d-1", worker), fmt.Sprintf("w%d-2", worker)}
				AppendProjectLogs(pid, "run", lines)
				_ = GetProjectLogs(pid)
			}(w)
		}
	}
	wg.Wait()
}

func TestServiceLogRingsRemainIsolatedAndAggregate(t *testing.T) {
	ResetLogStoreForTesting()

	AppendServiceLogs("project", "frontend", "run-fe", []string{"frontend line"})
	AppendServiceLogs("project", "backend", "run-be", []string{"backend line"})

	frontend := GetServiceLogs("project", "frontend")
	if len(frontend) != 1 || frontend[0].Text != "frontend line" || frontend[0].ServiceID != "frontend" {
		t.Fatalf("unexpected frontend service logs: %+v", frontend)
	}
	backend := GetServiceLogs("project", "backend")
	if len(backend) != 1 || backend[0].Text != "backend line" || backend[0].ServiceID != "backend" {
		t.Fatalf("unexpected backend service logs: %+v", backend)
	}

	all := GetProjectLogs("project")
	if len(all) != 2 || all[0].Seq >= all[1].Seq {
		t.Fatalf("project logs should aggregate in sequence order: %+v", all)
	}
	ClearServiceLogs("project", "frontend")
	if got := GetServiceLogs("project", "frontend"); len(got) != 0 {
		t.Fatalf("frontend logs remain after service clear: %+v", got)
	}
	if got := GetServiceLogs("project", "backend"); len(got) != 1 {
		t.Fatalf("backend logs were affected by frontend clear: %+v", got)
	}
	ClearProjectLogs("project")
	if got := GetProjectLogs("project"); len(got) != 0 {
		t.Fatalf("project logs remain after project clear: %+v", got)
	}
}
