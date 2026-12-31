package projects

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestDockerComposeLinksAreAtomicAndOptIn(t *testing.T) {
	ResetForTesting(t.TempDir())
	projectID, err := RegisterProject(testScan("compose consumer"), testConfig(3231, 512))
	if err != nil {
		t.Fatal(err)
	}
	secondID, err := RegisterProject(testScan("second consumer"), testConfig(3233, 512))
	if err != nil {
		t.Fatal(err)
	}
	const daemon = "compose-daemon"
	members := []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}
	stack := DockerObject{ID: "external-stack", Name: "external-stack", Kind: "compose", Daemon: daemon, MemberIDs: members}
	current := slices.Clone(members)
	currentDaemon := daemon
	owned := map[string]bool{}
	stackLabelMismatch := false
	var commands [][]string
	cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		commands = append(commands, slices.Clone(args))
		if len(args) > 0 && args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		if len(args) > 2 && args[2] == "info" {
			return []byte(currentDaemon), nil
		}
		if len(args) >= 5 && args[2] == "container" && args[3] == "ls" {
			return []byte(strings.Join(current, "\n") + "\n"), nil
		}
		if len(args) >= 5 && args[2] == "container" && args[3] == "inspect" {
			id := args[len(args)-1]
			if !slices.Contains(current, id) {
				return nil, errors.New("member missing")
			}
			owner := "<no value>"
			if owned[id] {
				owner = "svc_123e4567-e89b-12d3-a456-426614174000"
			}
			if strings.Contains(strings.Join(args, " "), "com.docker.compose.project") {
				project := stack.ID
				if stackLabelMismatch && id == members[1] {
					project = "different-stack"
				}
				return []byte(id + "|" + owner + "|" + project), nil
			}
			return []byte(id + "|" + owner), nil
		}
		return nil, errors.New("unexpected Docker command")
	})
	link := func(id string, object DockerObject, enabled bool) error {
		return cli.setDockerLink(context.Background(), id, object, enabled)
	}
	projectLinks := func(id string) []DockerLink {
		t.Helper()
		p, err := SnapshotProject(id)
		if err != nil {
			t.Fatal(err)
		}
		return p.Config.DockerLinks
	}
	assertNoMutation := func() {
		t.Helper()
		for _, args := range commands {
			if slices.Contains(args, "start") || slices.Contains(args, "stop") || slices.Contains(args, "up") || slices.Contains(args, "down") {
				t.Fatalf("link policy mutated Docker: %q", args)
			}
		}
	}

	if err := link(projectID, stack, true); err != nil {
		t.Fatalf("link all members: %v", err)
	}
	links := projectLinks(projectID)
	if len(links) != 2 || links[0].ContainerID != members[0] || links[1].ContainerID != members[1] || links[0].Name != stack.Name || links[1].Name != stack.Name {
		t.Fatalf("linked members = %+v", links)
	}
	assertNoMutation()
	if err := cli.setDockerLinkStartup(context.Background(), projectID, stack, true); err != nil {
		t.Fatalf("enable startup for dedicated members: %v", err)
	}
	for _, l := range projectLinks(projectID) {
		if !l.StartWithProject {
			t.Fatalf("member startup not enabled: %+v", projectLinks(projectID))
		}
	}
	assertNoMutation()
	if err := link(secondID, stack, true); err == nil {
		t.Fatal("second consumer linked members with startup consent")
	}
	if len(projectLinks(secondID)) != 0 {
		t.Fatalf("blocked consumer partially linked: %+v", projectLinks(secondID))
	}
	for _, member := range members {
		object := DockerObject{ID: member, Kind: "container", Daemon: daemon, Name: stack.Name}
		if err := cli.setDockerLinkStartup(context.Background(), projectID, object, false); err != nil {
			t.Fatalf("disable startup consent for %s: %v", member, err)
		}
	}
	beforeFalseLink := slices.Clone(projectLinks(projectID))
	if err := link(projectID, stack, false); err == nil {
		t.Fatal("false Compose stack unlink succeeded")
	}
	if got := projectLinks(projectID); !slices.Equal(got, beforeFalseLink) {
		t.Fatalf("false Compose stack unlink changed links: got %+v, want %+v", got, beforeFalseLink)
	}
	if err := link(projectID, stack, true); err != nil {
		t.Fatalf("repeated link: %v", err)
	}
	if len(projectLinks(projectID)) != 2 {
		t.Fatalf("repeated link duplicated members: %+v", projectLinks(projectID))
	}
	if err := link(secondID, stack, true); err != nil {
		t.Fatalf("link second consumer after consent revoked: %v", err)
	}
	if err := cli.setDockerLinkStartup(context.Background(), projectID, stack, true); err == nil {
		t.Fatal("enabled startup for shared members")
	}
	if err := cli.setDockerLinkStartup(context.Background(), secondID, stack, true); err == nil {
		t.Fatal("enabled startup for shared members in second consumer")
	}
	for _, id := range []string{projectID, secondID} {
		for _, l := range projectLinks(id) {
			if l.StartWithProject {
				t.Fatalf("shared member retained startup consent in %s: %+v", id, l)
			}
		}
	}

	for _, tc := range []struct {
		name   string
		change func(*DockerObject)
		setup  func()
	}{
		{name: "last member missing", change: func(o *DockerObject) { o.MemberIDs = []string{members[0], strings.Repeat("c", 64)} }},
		{name: "last member stack mismatch", setup: func() { stackLabelMismatch = true }},
		{name: "duplicate member", change: func(o *DockerObject) { o.MemberIDs = []string{members[0], members[0]} }},
		{name: "too many members", change: func(o *DockerObject) {
			o.MemberIDs = slices.Clone(members)
			for i := range 31 {
				o.MemberIDs = append(o.MemberIDs, fmt.Sprintf("%064x", i+1))
			}
		}},
		{name: "membership changed", setup: func() { current = []string{members[0]} }},
		{name: "daemon changed", setup: func() { currentDaemon = "other-daemon" }},
		{name: "missing IDs", change: func(o *DockerObject) { o.MemberIDs = nil }},
		{name: "owned member", setup: func() { owned[members[1]] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ResetForTesting(t.TempDir())
			id, err := RegisterProject(testScan("atomic link"), testConfig(3235, 512))
			if err != nil {
				t.Fatal(err)
			}
			current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{}, false
			object := stack
			if tc.change != nil {
				tc.change(&object)
			}
			if tc.setup != nil {
				tc.setup()
			}
			commands = nil
			if err := link(id, object, true); err == nil {
				t.Fatal("invalid Compose membership linked")
			}
			if got := projectLinks(id); len(got) != 0 {
				t.Fatalf("failed validation partially saved links: %+v", got)
			}
		})
	}

	t.Run("membership changed during startup opt-in", func(t *testing.T) {
		ResetForTesting(t.TempDir())
		id, err := RegisterProject(testScan("atomic startup"), testConfig(3237, 512))
		if err != nil {
			t.Fatal(err)
		}
		current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{}, false
		for _, member := range members {
			if err := link(id, DockerObject{ID: member, Kind: "container", Daemon: daemon, Name: stack.Name}, true); err != nil {
				t.Fatal(err)
			}
		}
		current = []string{members[0]}
		beforeStartup := slices.Clone(projectLinks(id))
		if err := cli.setDockerLinkStartup(context.Background(), id, stack, true); err == nil {
			t.Fatal("enabled startup after Compose membership changed")
		}
		if got := projectLinks(id); !slices.Equal(got, beforeStartup) {
			t.Fatalf("membership change altered saved links: got %+v, want %+v", got, beforeStartup)
		}
		current = slices.Clone(members)
		if err := cli.setDockerLinkStartup(context.Background(), id, stack, true); err != nil {
			t.Fatalf("enable startup after restoring Compose membership: %v", err)
		}
		for _, saved := range projectLinks(id) {
			if !saved.StartWithProject {
				t.Fatalf("restored membership did not enable startup: %+v", projectLinks(id))
			}
		}
	})

	t.Run("32-link cap rejects Compose stack atomically", func(t *testing.T) {
		ResetForTesting(t.TempDir())
		id, err := RegisterProject(testScan("capped atomic consumer"), testConfig(3243, 512))
		if err != nil {
			t.Fatal(err)
		}
		current, currentDaemon, owned, stackLabelMismatch = nil, daemon, map[string]bool{}, false
		for i := range 31 {
			member := fmt.Sprintf("%064x", i+100)
			current = append(current, member)
			object := DockerObject{ID: member, Kind: "container", Daemon: daemon, Name: "unrelated"}
			if err := link(id, object, true); err != nil {
				t.Fatalf("save unrelated link %d: %v", i, err)
			}
		}
		current = slices.Clone(members)
		if err := link(id, stack, true); err == nil {
			t.Fatal("linked two-member stack beyond 32-link cap")
		}
		if got := projectLinks(id); len(got) != 31 {
			t.Fatalf("cap failure changed saved links: got %d, want 31", len(got))
		}
	})

	t.Run("partial Compose link cannot enable startup", func(t *testing.T) {
		ResetForTesting(t.TempDir())
		id, err := RegisterProject(testScan("partial startup consumer"), testConfig(3245, 512))
		if err != nil {
			t.Fatal(err)
		}
		current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{}, false
		first := DockerObject{ID: members[0], Kind: "container", Daemon: daemon, Name: stack.Name}
		if err := link(id, first, true); err != nil {
			t.Fatal(err)
		}
		before := slices.Clone(projectLinks(id))
		if err := cli.setDockerLinkStartup(context.Background(), id, stack, true); err == nil {
			t.Fatal("enabled startup with only one Compose member linked")
		}
		if got := projectLinks(id); !slices.Equal(got, before) || got[0].StartWithProject {
			t.Fatalf("partial startup request changed links: %+v", got)
		}
	})

	t.Run("canceled Compose link is not saved", func(t *testing.T) {
		ResetForTesting(t.TempDir())
		id, err := RegisterProject(testScan("canceled link consumer"), testConfig(3247, 512))
		if err != nil {
			t.Fatal(err)
		}
		current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{}, false
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := cli.setDockerLink(ctx, id, stack, true); err == nil {
			t.Fatal("saved Compose link from canceled request")
		}
		if got := projectLinks(id); len(got) != 0 {
			t.Fatalf("canceled request saved links: %+v", got)
		}
	})
	t.Run("mixed stack ownership blocks atomic link", func(t *testing.T) {
		for _, ownedIndex := range []int{0, 1} {
			t.Run(fmt.Sprintf("owned member %d", ownedIndex), func(t *testing.T) {
				ResetForTesting(t.TempDir())
				id, err := RegisterProject(testScan("mixed ownership consumer"), testConfig(3239+ownedIndex, 512))
				if err != nil {
					t.Fatal(err)
				}
				current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{members[ownedIndex]: true}, false
				if err := link(id, stack, true); err == nil {
					t.Fatal("linked mixed-ownership Compose stack")
				}
				if got := projectLinks(id); len(got) != 0 {
					t.Fatalf("mixed-ownership link partially saved: %+v", got)
				}
			})
		}
	})

	t.Run("reserved last member blocks atomic stack link", func(t *testing.T) {
		ResetForTesting(t.TempDir())
		firstID, err := RegisterProject(testScan("first atomic consumer"), testConfig(3239, 512))
		if err != nil {
			t.Fatal(err)
		}
		secondID, err := RegisterProject(testScan("second atomic consumer"), testConfig(3241, 512))
		if err != nil {
			t.Fatal(err)
		}
		current, currentDaemon, owned, stackLabelMismatch = slices.Clone(members), daemon, map[string]bool{}, false
		reserved := DockerObject{ID: members[1], Kind: "container", Daemon: daemon, Name: stack.Name}
		if err := link(secondID, reserved, true); err != nil {
			t.Fatalf("reserve last member in second project: %v", err)
		}
		if err := cli.setDockerLinkStartup(context.Background(), secondID, reserved, true); err != nil {
			t.Fatalf("enable startup for reserved member: %v", err)
		}
		if err := link(firstID, stack, true); err == nil {
			t.Fatal("linked stack despite last member being reserved")
		}
		if got := projectLinks(firstID); len(got) != 0 {
			t.Fatalf("reserved member caused partial first-project link: %+v", got)
		}
		if got := projectLinks(secondID); len(got) != 1 || got[0].ContainerID != members[1] || !got[0].StartWithProject {
			t.Fatalf("reservation changed: %+v", got)
		}
	})
}
