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
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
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

func TestDockerComposeStackActionRejectsInvalidReceiptsWithoutMutation(t *testing.T) {
	const (
		daemon    = "daemon-1"
		runID     = "svc_01234567-89ab-cdef-0123-456789abcdef"
		projectID = "receipt-project"
	)
	id := strings.Repeat("a", 64)
	goodReceipt := dockerRun{Endpoint: "unix:///var/run/docker.sock", Daemon: daemon, ID: id, ProjectID: projectID, ServiceID: "web", RunID: runID, Fingerprint: strings.Repeat("b", 64)}
	marshalReceipt := func(change func(*dockerRun)) []byte {
		receipt := goodReceipt
		change(&receipt)
		b, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []struct {
		name    string
		receipt []byte
		active  bool
	}{
		{"missing receipt", nil, false},
		{"malformed receipt", []byte("{"), false},
		{"mismatched receipt ID", marshalReceipt(func(receipt *dockerRun) { receipt.ID = strings.Repeat("c", 64) }), false},
		{"mismatched endpoint", marshalReceipt(func(receipt *dockerRun) { receipt.Endpoint = "tcp://127.0.0.1:2375" }), false},
		{"mismatched daemon", marshalReceipt(func(receipt *dockerRun) { receipt.Daemon = "daemon-2" }), false},
		{"empty daemon", marshalReceipt(func(receipt *dockerRun) { receipt.Daemon = "" }), false},
		{"empty container ID", marshalReceipt(func(receipt *dockerRun) { receipt.ID = "" }), false},
		{"active service", marshalReceipt(func(_ *dockerRun) {}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ResetForTesting(t.TempDir())
			core.SetStorageDir(t.TempDir())
			t.Cleanup(core.ResetStorageDir)
			if tc.receipt != nil {
				storage, err := core.GetStorageDir()
				if err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(storage, "docker-runs")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, runID+".json"), tc.receipt, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.active {
				registry.mu.Lock()
				registry.projects[projectID] = &Project{ProjectID: projectID, serviceRuns: map[string]*managedService{"web": {runID: runID, docker: &dockerRun{}}}}
				registry.mu.Unlock()
			}
			mutations := 0
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte("unix:///var/run/docker.sock"), nil
				case args[2] == "info":
					return []byte(daemon), nil
				case args[2] == "container" && args[3] == "ls":
					return []byte(id + "\n"), nil
				case args[2] == "container" && args[3] == "inspect":
					return []byte(id + "|" + runID + "|stack-a"), nil
				case args[2] == "container" && args[3] == "stop":
					mutations++
					return nil, nil
				default:
					return nil, errors.New("unexpected Docker command")
				}
			})
			err := dockerComposeStackActionWithAdmission(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, verifyDockerComposeReceipt, true)
			if err == nil || mutations != 0 {
				t.Fatalf("%s: mutations=%d err=%v", tc.name, mutations, err)
			}
		})
	}
}

func TestDockerComposeStackActionReleasesAdmissionAfterDockerError(t *testing.T) {
	const (
		daemon    = "daemon-1"
		runID     = "svc_01234567-89ab-cdef-0123-456789abcdef"
		projectID = "receipt-project"
	)
	ResetForTesting(t.TempDir())
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	storage, err := core.GetStorageDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(storage, "docker-runs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	receipt := dockerRun{Endpoint: "unix:///var/run/docker.sock", Daemon: daemon, ID: strings.Repeat("a", 64), ProjectID: projectID, ServiceID: "web", RunID: runID, Fingerprint: strings.Repeat("b", 64)}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "context":
			return []byte("unix:///var/run/docker.sock"), nil
		case args[2] == "info":
			return []byte(daemon), nil
		case args[2] == "container" && args[3] == "ls":
			return []byte(receipt.ID + "\n"), nil
		case args[2] == "container" && args[3] == "inspect":
			return []byte(receipt.ID + "|" + runID + "|stack-a"), nil
		case args[2] == "container" && args[3] == "stop":
			return nil, errors.New("Docker stop failed")
		default:
			return nil, errors.New("unexpected Docker command")
		}
	})
	if err := dockerComposeStackActionWithAdmission(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, verifyDockerComposeReceipt, true); err == nil {
		t.Fatal("Docker command error was ignored")
	}
	token, err := AcquireProjectAdmission(projectID, "after Docker error")
	if err != nil {
		t.Fatalf("admission remained held after command error: %v", err)
	}
	token.Release()
}
