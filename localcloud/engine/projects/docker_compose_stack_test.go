package projects

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestDockerInventoryMarksOnlyReceiptVerifiedComposeMembersOwned(t *testing.T) {
	const daemon = "daemon-1"
	id := strings.Repeat("e", 64)
	stackJSON := `[{"Name":"owned-stack","Status":"running(1)"},{"Name":"external-stack","Status":"running(1)"}]`
	for _, tc := range []struct {
		name   string
		verify func(context.Context, string, string, string) error
		owned  bool
	}{
		{"verified receipt", func(context.Context, string, string, string) error { return nil }, true},
		{"rejected receipt", func(context.Context, string, string, string) error { return errors.New("unverified") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
						return []byte(id + "\n"), nil
					}
					return []byte{}, nil
				case args[2] == "image" && args[3] == "ls", args[2] == "volume" && args[3] == "ls", args[2] == "network" && args[3] == "ls":
					return []byte{}, nil
				case args[2] == "compose" && args[3] == "version":
					return []byte("2.0"), nil
				case args[2] == "container" && args[3] == "inspect":
					return []byte(id + "|svc_01234567-89ab-cdef-0123-456789abcdef|owned-stack"), nil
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
				if object.Kind == "compose" {
					stacks = append(stacks, object)
				}
			}
			owned, external := map[string]bool{}, map[string]bool{}
			for _, stack := range stacks {
				if stack.Name == "owned-stack" {
					owned[stack.Name] = stack.Owned
				} else if stack.Name == "external-stack" {
					external[stack.Name] = stack.Owned
				}
			}
			if len(stacks) != 2 || owned["owned-stack"] != tc.owned || external["external-stack"] {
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
			err = dockerComposeStackAction(t.Context(), stacks[0], "stop", cli, func(context.Context, string, string, string) error {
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
	err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, func(context.Context, string, string, string) error { return nil })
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
			if err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, tc.action, cli, func(context.Context, string, string, string) error { return nil }); err == nil {
				t.Fatal("unsafe stack action accepted")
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
	if err := dockerComposeStackAction(t.Context(), DockerObject{ID: "stack-a", Kind: "compose", Daemon: daemon}, "stop", cli, func(context.Context, string, string, string) error { return nil }); err == nil {
		t.Fatal("container reassigned to another stack accepted")
	}
}
