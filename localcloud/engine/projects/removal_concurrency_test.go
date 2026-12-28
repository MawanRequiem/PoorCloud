package projects

import (
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestPendingRemovalConcurrentRecordsPreserveIndependentProjects(t *testing.T) {
	setupRemovalTest(t)
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = uuid.NewString()
	}

	runTogether := func(operations []func() error) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, operation := range operations {
			operation := operation
			wg.Go(func() {
				<-start
				if err := operation(); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		wg.Wait()
	}

	writes := make([]func() error, len(ids))
	for i, id := range ids {
		id := id
		writes[i] = func() error { return recordPendingProjectRemoval(id, nil) }
	}
	runTogether(writes)
	got, err := pendingProjectRemovals()
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string(nil), ids...)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("pending removals after concurrent records = %v, want %v", got, want)
	}

	clears := make([]func() error, 0, len(ids)/2)
	for i := 1; i < len(ids); i += 2 {
		id := ids[i]
		clears = append(clears, func() error { return clearPendingProjectRemoval(id) })
	}
	runTogether(clears)
	want = make([]string, 0, len(ids)/2)
	for i := 0; i < len(ids); i += 2 {
		want = append(want, ids[i])
	}
	got, err = pendingProjectRemovals()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("pending removals after concurrent clears = %v, want %v", got, want)
	}
}
