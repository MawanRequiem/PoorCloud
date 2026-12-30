package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestDockerInventoryRequiresExactDaemonAndFullReceiptID(t *testing.T) {
	const (
		daemon   = "daemon-1"
		endpoint = "unix:///var/run/docker.sock"
		runID    = "svc_01234567-89ab-cdef-0123-456789abcdef"
		stackID  = "owned-stack"
	)
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name          string
		receiptDaemon string
		receiptID     string
		receipt       bool
		owned         bool
	}{
		{"exact daemon and full ID", daemon, id, true, true},
		{"different daemon", "daemon-2", id, true, false},
		{"missing receipt ID", daemon, "", true, false},
		{"missing receipt", daemon, id, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ResetForTesting(t.TempDir())
			storage := t.TempDir()
			core.SetStorageDir(storage)
			t.Cleanup(core.ResetStorageDir)
			if tc.receipt {
				dir := filepath.Join(storage, "docker-runs")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				receipt := dockerRun{Endpoint: endpoint, Daemon: tc.receiptDaemon, ID: tc.receiptID, ProjectID: "receipt-project", ServiceID: "web", RunID: runID, Fingerprint: strings.Repeat("b", 64), path: filepath.Join(dir, runID+".json")}
				if err := receipt.save(); err != nil {
					t.Fatal(err)
				}
			}
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte(endpoint), nil
				case len(args) > 2 && args[2] == "info":
					return []byte(daemon), nil
				case len(args) > 3 && args[2] == "container" && args[3] == "ls":
					if args[len(args)-1] == "{{.ID}}" {
						return []byte(id + "\n"), nil
					}
					return nil, nil
				case len(args) > 3 && args[2] == "compose" && args[3] == "version":
					return []byte("2.0"), nil
				case len(args) > 3 && args[2] == "compose" && args[3] == "ls":
					return []byte(`[{"Name":"owned-stack","Status":"running(1)"}]`), nil
				case len(args) > 3 && args[2] == "container" && args[3] == "inspect":
					return []byte(id + "|" + runID + "|" + stackID), nil
				case len(args) > 3 && (args[2] == "image" || args[2] == "volume" || args[2] == "network") && args[3] == "ls":
					return nil, nil
				default:
					t.Fatalf("unexpected command %v", args)
					return nil, nil
				}
			})
			inventory, _, err := cli.inventory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, object := range inventory {
				if object.Kind == "compose" && object.ID == stackID {
					if object.Owned != tc.owned {
						t.Fatalf("stack owned=%t, want %t", object.Owned, tc.owned)
					}
					return
				}
			}
			t.Fatal("Compose stack missing from inventory")
		})
	}
}

func TestDockerInventoryMarksOnlyReceiptVerifiedComposeMembersOwned(t *testing.T) {
	const daemon = "daemon-1"
	ids := []string{strings.Repeat("e", 64), strings.Repeat("f", 64)}
	ResetForTesting(t.TempDir())
	registry.projects["one"] = &Project{ProjectID: "one", Config: ProjectConfig{DockerLinks: []DockerLink{{Daemon: daemon, ContainerID: ids[0]}, {Daemon: daemon, ContainerID: ids[1]}}}}
	registry.projects["two"] = &Project{ProjectID: "two", Config: ProjectConfig{DockerLinks: []DockerLink{{Daemon: daemon, ContainerID: ids[1]}}}}
	registry.projects["other-daemon"] = &Project{ProjectID: "other-daemon", Config: ProjectConfig{DockerLinks: []DockerLink{{Daemon: "daemon-2", ContainerID: ids[0]}}}}
	stackJSON := `[{"Name":"owned-stack","Status":"running(2)"},{"Name":"external-stack","Status":"running(1)"}]`
	for _, tc := range []struct {
		name       string
		verify     func(string, string, string, string) error
		owned      bool
		linkedIDs  []string
		missingRun bool
		badLastID  bool
	}{
		{"verified receipt", func(daemonArg, endpointArg, _, _ string) error {
			if daemonArg != daemon || endpointArg != "unix:///var/run/docker.sock" {
				t.Errorf("receipt callback got daemon=%q endpoint=%q", daemonArg, endpointArg)
			}
			return nil
		}, true, []string{"one", "two"}, false, false},
		{"rejected receipt", func(string, string, string, string) error { return errors.New("unverified") }, false, []string{"one", "two"}, false, false},
		{"missing run labels", func(string, string, string, string) error { return nil }, false, []string{"one", "two"}, true, false},
		{"malformed last member identity", func(string, string, string, string) error { return nil }, false, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			currentProject := ""
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte("unix:///var/run/docker.sock"), nil
				case args[2] == "info":
					return []byte(daemon), nil
				case args[2] == "compose" && args[3] == "ls":
					return []byte(stackJSON), nil
				case args[2] == "container" && args[3] == "ls":
					if args[len(args)-1] == "{{.ID}}" {
						currentProject = "owned-stack"
						if strings.Contains(strings.Join(args, " "), "external-stack") {
							currentProject = "external-stack"
							return []byte(ids[0] + "\n"), nil
						}
						return []byte(strings.Join(ids, "\n") + "\n"), nil
					}
					return []byte{}, nil
				case args[2] == "image" && args[3] == "ls", args[2] == "volume" && args[3] == "ls", args[2] == "network" && args[3] == "ls":
					return []byte{}, nil
				case args[2] == "compose" && args[3] == "version":
					return []byte("2.0"), nil
				case args[2] == "container" && args[3] == "inspect":
					id := args[len(args)-1]
					project := currentProject
					if project == "external-stack" {
						project = "different-stack"
					}
					runID := "svc_01234567-89ab-cdef-0123-456789abcdef"
					if tc.missingRun {
						runID = ""
					}
					if tc.badLastID && id == ids[1] {
						id = "invalid"
					}
					return []byte(id + "|" + runID + "|" + project), nil
				default:
					t.Fatalf("unexpected command %v", args)
					return nil, nil
				}
			})
			inventory, _, err := cli.inventoryWithComposeReceipt(t.Context(), tc.verify)
			if err != nil {
				t.Fatal(err)
			}
			stacks := []DockerObject{}
			for _, object := range inventory {
				if object.Kind != "compose" {
					continue
				}
				stacks = append(stacks, object)
				if object.Name == "owned-stack" {
					if object.Owned != tc.owned || object.LinkedProjects != len(tc.linkedIDs) || !reflect.DeepEqual(object.LinkedProjectIDs, tc.linkedIDs) {
						t.Fatalf("owned stack=%+v, want owned=%t linked IDs=%v", object, tc.owned, tc.linkedIDs)
					}
				} else if object.Name == "external-stack" && (object.Owned || object.LinkedProjects != 0 || len(object.LinkedProjectIDs) != 0) {
					t.Fatalf("external stack=%+v, want unowned and unlinked", object)
				}
			}
			if len(stacks) != 2 {
				t.Fatalf("stacks=%+v", stacks)
			}
		})
	}
}

func TestDockerComposeStackActionRequiresReceiptOwnership(t *testing.T) {
	const daemon = "daemon-1"
	const runID = "svc_01234567-89ab-cdef-0123-456789abcdef"
	id := strings.Repeat("d", 64)
	for _, tc := range []struct {
		name    string
		status  string
		want    bool
		changed bool
	}{
		{"running member without active receipt", "running(1)", false, false},
		{"stopped member with fresh receipt", "exited(1)", true, false},
		{"ownership changed before command", "exited(1)", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ResetForTesting(t.TempDir())
			stacks, err := decodeDockerStacks([]byte(`[{"Name":"stack-a","Status":"` + tc.status + `"}]`))
			if err != nil || len(stacks) != 1 {
				t.Fatalf("decode: %v, %v", stacks, err)
			}
			stacks[0].Daemon = daemon
			if tc.want && stacks[0].Owned {
				t.Fatal("decoder manufactured ownership")
			}
			var acted []string
			inspectCalls := 0
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte("unix:///var/run/docker.sock"), nil
				case args[2] == "info":
					return []byte(daemon), nil
				case args[2] == "container" && args[3] == "ls":
					return []byte(id + "\n"), nil
				case args[2] == "container" && args[3] == "inspect":
					inspectCalls++
					if tc.changed && inspectCalls == 2 {
						return []byte(id + "|" + runID + "|other-stack"), nil
					}
					return []byte(id + "|" + runID + "|stack-a"), nil
				case args[2] == "container" && args[3] == "stop":
					acted = append(acted, args[4])
					return nil, nil
				default:
					t.Fatalf("unexpected command %v", args)
					return nil, nil
				}
			})
			var receiptCalls int
			err = dockerComposeStackAction(t.Context(), stacks[0], "stop", cli, func(string, string, string, string) error {
				receiptCalls++
				if tc.name == "running member without active receipt" {
					return errors.New("active receipt")
				}
				return nil
			})
			if got := len(acted) != 0; got != tc.want {
				t.Fatalf("acted=%v err=%v", acted, err)
			}
			if tc.want && (err != nil || receiptCalls != 2) {
				t.Fatalf("receipt calls=%d err=%v", receiptCalls, err)
			}
			if !tc.want && err == nil {
				t.Fatalf("unsafe stack action accepted: receipt calls=%d", receiptCalls)
			}
		})
	}
}

func TestDockerComposeStackActionUsesOnlyFreshOwnedContainerIDs(t *testing.T) {
	const daemon = "daemon-1"
	id := strings.Repeat("a", 64)
	var calls [][]string
	var acted []string
	cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		switch {
		case args[0] == "context":
			return []byte("unix:///var/run/docker.sock"), nil
		case args[2] == "info":
			return []byte(daemon), nil
		case args[2] == "container" && args[3] == "ls":
			if strings.Contains(strings.Join(args, " "), "stack-a") {
				return []byte(id + "\n"), nil
			}
			return nil, errors.New("missing stack filter")
		case args[2] == "container" && args[3] == "inspect":
			return []byte(id + "|svc_01234567-89ab-cdef-0123-456789abcdef|stack-a"), nil
		case args[2] == "container" && args[3] == "stop":
			acted = append(acted, args[4])
			return nil, nil
		default:
			t.Fatalf("unexpected command %v", args)
			return nil, nil
		}
	})
	err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, func(string, string, string, string) error { return nil })
	if err != nil || !reflect.DeepEqual(acted, []string{id}) {
		t.Fatalf("acted=%v err=%v", acted, err)
	}
	for _, args := range calls {
		if args[2] == "compose" {
			t.Fatalf("used Compose argv: %v", args)
		}
	}
}

func TestDockerComposeStackActionRejectsUnownedOrStaleStack(t *testing.T) {
	const daemon = "daemon-1"
	id := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, currentDaemon, action string
		owned                       bool
	}{
		{"stale daemon", "daemon-2", "stop", true}, {"unowned container", daemon, "stop", false}, {"invalid action", daemon, "restart", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte("unix:///var/run/docker.sock"), nil
				case args[2] == "info":
					return []byte(tc.currentDaemon), nil
				case args[2] == "container" && args[3] == "ls":
					return []byte(id + "\n"), nil
				case args[2] == "container" && args[3] == "inspect":
					if tc.owned {
						return []byte(id + "|svc_01234567-89ab-cdef-0123-456789abcdef|stack-a"), nil
					}
					return []byte(id + "||stack-a"), nil
				default:
					t.Fatalf("unexpected mutation %v", args)
					return nil, nil
				}
			})
			if err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, tc.action, cli, func(string, string, string, string) error { return nil }); err == nil {
				t.Fatal("unsafe stack action accepted")
			}
		})
	}
}

func TestDockerComposeStackActionRejectsFreshlyLinkedMemberBeforeMutation(t *testing.T) {
	const daemon = "daemon-1"
	const runID = "svc_01234567-89ab-cdef-0123-456789abcdef"
	ids := []string{strings.Repeat("1", 64), strings.Repeat("2", 64)}
	for _, action := range []string{"start", "stop"} {
		t.Run(action, func(t *testing.T) {
			ResetForTesting(t.TempDir())
			registry.mu.Lock()
			registry.projects["linked-project"] = &Project{ProjectID: "linked-project", Config: ProjectConfig{DockerLinks: []DockerLink{{Daemon: daemon, ContainerID: ids[1]}}}}
			registry.mu.Unlock()
			var acted []string
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				switch {
				case args[0] == "context":
					return []byte("unix:///var/run/docker.sock"), nil
				case args[2] == "info":
					return []byte(daemon), nil
				case args[2] == "container" && args[3] == "ls":
					return []byte(strings.Join(ids, "\n") + "\n"), nil
				case args[2] == "container" && args[3] == "inspect":
					return []byte(args[len(args)-1] + "|" + runID + "|stack-a"), nil
				case args[2] == "container" && args[3] == action:
					acted = append(acted, args[4])
					return nil, nil
				default:
					t.Fatalf("unexpected command %v", args)
					return nil, nil
				}
			})
			object := DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}
			if err := dockerComposeStackAction(t.Context(), object, action, cli, func(string, string, string, string) error { return nil }); err == nil {
				t.Fatal("stack action accepted a linked member")
			}
			if len(acted) != 0 {
				t.Fatalf("mutated members before rejecting linked stack: %v", acted)
			}
			registry.mu.Lock()
			registry.projects = map[string]*Project{}
			registry.mu.Unlock()
			if err := dockerComposeStackAction(t.Context(), object, action, cli, func(string, string, string, string) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(acted, ids) {
				t.Fatalf("acted=%v, want %v", acted, ids)
			}
		})
	}
}
func TestDockerComposeStackActionRejectsContainerMovedToAnotherComposeProject(t *testing.T) {
	const daemon = "daemon-1"
	id := strings.Repeat("c", 64)
	cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "context":
			return []byte("unix:///var/run/docker.sock"), nil
		case args[2] == "info":
			return []byte(daemon), nil
		case args[2] == "container" && args[3] == "ls":
			return []byte(id + "\n"), nil
		case args[2] == "container" && args[3] == "inspect":
			return []byte(id + "|svc_01234567-89ab-cdef-0123-456789abcdef|stack-b"), nil
		default:
			t.Fatalf("unexpected command %v", args)
			return nil, nil
		}
	})
	if err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, func(string, string, string, string) error { return nil }); err == nil {
		t.Fatal("container reassigned to another stack accepted")
	}
}
