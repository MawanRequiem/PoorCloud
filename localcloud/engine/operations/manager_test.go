package operations

import (
	"testing"
)

func TestManagerRetainsUnknownAndBoundsTerminalOperations(t *testing.T) {
	manager := NewManager()
	firstID := ""
	for index := 0; index < 101; index++ {
		handle, err := manager.Start(StartOperation{Kind: "build", ProjectID: "project"})
		if err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			firstID = handle.Snapshot().ID
		}
		if err := handle.Finish(StatusSucceeded, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := manager.Get(firstID); err == nil {
		t.Fatal("expected oldest non-unknown terminal operation to be evicted")
	}

	unknownIDs := make([]string, 0, 100)
	for index := 0; index < 100; index++ {
		handle, err := manager.Start(StartOperation{Kind: "deploy", ProjectID: "project"})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle.Finish(StatusUnknown, "ambiguous", "provider outcome unknown"); err != nil {
			t.Fatal(err)
		}
		unknownIDs = append(unknownIDs, handle.Snapshot().ID)
	}
	replaceable, err := manager.Start(StartOperation{Kind: "build", ProjectID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceable.Finish(StatusSucceeded, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range unknownIDs {
		if _, err := manager.Get(id); err != nil {
			t.Fatalf("unknown operation %s was evicted: %v", id, err)
		}
	}
}
