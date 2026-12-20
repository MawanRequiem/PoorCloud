package core

import "testing"

func TestActivityJournalsKeepDeploymentAndLifecycleSeparate(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	if err := RecordActivity("events", Activity{ProjectID: "p", ServiceID: "api", Kind: "service-retry", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := RecordActivity("deployments", Activity{ProjectID: "p", OperationID: "attempt-1", Kind: "vercel", Status: "unknown"}); err != nil {
		t.Fatal(err)
	}
	if err := RecordActivity("deployments", Activity{ProjectID: "p", OperationID: "attempt-1", Kind: "vercel", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	events, err := ListActivity("events", "p")
	if err != nil || len(events) != 1 || events[0].ServiceID != "api" || events[0].Status != "failed" {
		t.Fatalf("events: %+v, %v", events, err)
	}
	deployments, err := ListActivity("deployments", "p")
	if err != nil || len(deployments) != 2 || deployments[0].Status != "succeeded" || deployments[1].Status != "unknown" {
		t.Fatalf("deployments: %+v, %v", deployments, err)
	}
}
