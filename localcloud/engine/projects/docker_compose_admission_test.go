package projects

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestDockerComposeStackActionHoldsProjectAdmissionThroughContainerStop(t *testing.T) {
	const (
		daemon    = "daemon-1"
		runID     = "svc_01234567-89ab-cdef-0123-456789abcdef"
		projectID = "project-admission-test"
		serviceID = "web"
		stackID   = "stack-a"
	)
	ResetForTesting(t.TempDir())
	storage, err := core.GetStorageDir()
	if err != nil {
		t.Fatal(err)
	}
	receipts := filepath.Join(storage, "docker-runs")
	if err := os.MkdirAll(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	receipt := dockerRun{Endpoint: "unix:///var/run/docker.sock", Daemon: daemon, ID: id, ProjectID: projectID, ServiceID: serviceID, RunID: runID, Fingerprint: strings.Repeat("b", 64)}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(receipts, runID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	admissionDenied := false
	cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case len(args) >= 2 && args[0] == "context":
			return []byte("unix:///var/run/docker.sock"), nil
		case len(args) >= 3 && args[2] == "info":
			return []byte(daemon), nil
		case len(args) >= 5 && args[2] == "container" && args[3] == "ls":
			return []byte(id + "\n"), nil
		case len(args) >= 7 && args[2] == "container" && args[3] == "inspect":
			return []byte(id + "|" + runID + "|" + stackID), nil
		case len(args) >= 5 && args[2] == "container" && args[3] == "stop":
			_, acquireErr := AcquireProjectAdmission(projectID, "competing stop")
			admissionDenied = acquireErr != nil
			if !admissionDenied {
				return nil, errors.New("project admission unexpectedly granted during container stop")
			}
			return nil, nil
		default:
			return nil, errors.New("unexpected Docker command: " + strings.Join(args, " "))
		}
	})
	object := DockerObject{ID: stackID, Kind: "compose", Daemon: daemon}
	if err := dockerComposeStackActionWithAdmission(t.Context(), object, "stop", cli, verifyDockerComposeReceipt, true); err != nil {
		t.Fatal(err)
	}
	if !admissionDenied {
		t.Fatal("project admission was not held during container stop")
	}
	token, err := AcquireProjectAdmission(projectID, "after stop")
	if err != nil {
		t.Fatalf("project admission remained held after action returned: %v", err)
	}
	token.Release()
}
