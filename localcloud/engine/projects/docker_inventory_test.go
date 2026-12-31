package projects

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDockerContainerDetails(t *testing.T) {
	id := strings.Repeat("a", 64)
	object := DockerObject{ID: id, Kind: "container", Daemon: "daemon"}
	owner, daemon := false, "daemon"
	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "context":
			return []byte("unix:///var/run/docker.sock"), nil
		case args[2] == "info":
			return []byte(daemon), nil
		case args[2] == "container" && args[3] == "inspect":
			owned := "false"
			if owner {
				owned = "true"
			}
			return []byte(`{"id":"` + id + `","owned":` + owned + `,"running":true,"memory":1024,"nanoCPUs":500000000,"cpuQuota":20000,"cpuPeriod":100000,"ports":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}],"90/tcp":null},"mounts":[{"Type":"bind","Source":"/source","Destination":"/data","RW":false}],"Env":["SECRET=hidden"]}`), nil
		case args[2] == "stats":
			return []byte(`{"ID":"` + id + `","CPUPerc":"1.25%","MemUsage":"2MiB / 1GiB"}`), nil
		default:
			t.Fatalf("unexpected command: %v", args)
			return nil, nil
		}
	})
	log := func(context.Context, string, string) (string, bool, error) { return "stdout\nstderr\n", true, nil }
	detail, err := run.containerDetails(t.Context(), object, log)
	if err != nil || detail.Logs != "stdout\nstderr\n" || !detail.LogsTruncated || !detail.StatsAvailable || detail.CPUPercent != 1.25 || detail.MemoryUsageBytes != 2<<20 || detail.MemoryLimitBytes != 1<<30 || detail.ConfiguredMemoryBytes != 1024 || detail.ConfiguredNanoCPUs != 500000000 || detail.ConfiguredCPUQuota != 20000 || detail.ConfiguredCPUPeriod != 100000 || len(detail.Ports) != 2 || detail.Ports[0].HostPort != "8080" || len(detail.Mounts) != 1 || !detail.Mounts[0].ReadOnly {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	unavailable := func(context.Context, string, string) (string, bool, error) {
		return "private diagnostic", false, errors.New("log driver unavailable")
	}
	if got, err := run.containerDetails(t.Context(), object, unavailable); err != nil || !got.LogsUnavailable || got.Logs != "" || !got.StatsAvailable {
		t.Fatalf("failed log snapshot: %+v, %v", got, err)
	}
	changed := func(context.Context, string, string) (string, bool, error) {
		daemon = "other"
		return "wrong daemon", false, nil
	}
	if got, err := run.containerDetails(t.Context(), object, changed); err == nil || got.Logs != "" {
		t.Fatal("returned logs after daemon change")
	}
	forbidden := func(context.Context, string, string) (string, bool, error) {
		t.Fatal("read logs without verified external ownership")
		return "", false, nil
	}
	if _, err := run.containerDetails(t.Context(), object, forbidden); err == nil {
		t.Fatal("changed daemon accepted")
	}
	owner, daemon = true, object.Daemon
	if _, err := run.containerDetails(t.Context(), object, forbidden); err == nil {
		t.Fatal("fresh owned container accepted")
	}
}

func TestDockerStatsRejectsUnknownMeasurements(t *testing.T) {
	for _, sample := range []string{
		`{"ID":"different","CPUPerc":"1%","MemUsage":"2MiB / 1GiB"}`,
		`{"ID":"fixture","CPUPerc":"NaN%","MemUsage":"2MiB / 1GiB"}`,
		`{"ID":"fixture","CPUPerc":"0%","MemUsage":"0B / --"}`,
		`{"ID":"fixture","CPUPerc":"0%","MemUsage":"-1MiB / 1GiB"}`,
	} {
		if _, _, _, ok := parseDockerStats([]byte(sample), "fixture"); ok {
			t.Fatalf("invalid measurement accepted: %s", sample)
		}
	}
}

func TestDockerInventoryMissingCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, _, err := ReadDockerInfrastructure(t.Context())
	if err == nil || !strings.Contains(err.Error(), "Docker CLI was not found") {
		t.Fatalf("missing CLI: %v", err)
	}
}

func TestDockerCapabilityDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		name, stderr, want string
		composeProbe       bool
	}{
		{"offline pipe", "failed to connect to the docker API at npipe:////./pipe/private-token: The system cannot find the file specified", "Docker daemon is unreachable", false},
		{"offline socket", "Cannot connect to the Docker daemon at unix:///private-token. Is the docker daemon running?", "Docker daemon is unreachable", false},
		{"denied pipe", "error during connect: open //./pipe/private-token: Access is denied.", "Docker access denied", false},
		{"denied socket", "permission denied while trying to connect to the Docker daemon socket at unix:///private-token", "Docker access denied", false},
		{"denied request", "Error response from daemon: authorization denied by plugin private-token", "Docker access denied", false},
		{"missing Compose", "docker: unknown command: docker compose private-token", "Docker Compose is unavailable", true},
		{"unknown failure", "private-token", "Docker command failed", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := dockerCommandFailure(&exec.ExitError{}, tt.stderr, tt.composeProbe)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "private-token") {
				t.Fatalf("diagnostic = %v, want safe %q", err, tt.want)
			}
		})
	}
}

func TestDockerInventoryLinkedProjectIDs(t *testing.T) {
	ResetForTesting(t.TempDir())
	t.Cleanup(func() { ResetForTesting(t.TempDir()) })

	first, err := RegisterProject(testScan("first consumer"), testConfig(3311, 512))
	if err != nil {
		t.Fatal(err)
	}
	second, err := RegisterProject(testScan("second consumer"), testConfig(3313, 512))
	if err != nil {
		t.Fatal(err)
	}
	otherDaemon, err := RegisterProject(testScan("other daemon consumer"), testConfig(3315, 512))
	if err != nil {
		t.Fatal(err)
	}
	containerID := strings.Repeat("a", 64)
	unrelatedID := strings.Repeat("b", 64)
	const daemon = "inventory-daemon"
	for id, links := range map[string][]DockerLink{
		first: {
			{Daemon: daemon, ContainerID: containerID},
			{Daemon: daemon, ContainerID: containerID},
		},
		second:      {{Daemon: daemon, ContainerID: containerID}},
		otherDaemon: {{Daemon: "different-daemon", ContainerID: containerID}},
	} {
		if err := changeProject(id, func(p *Project) error {
			p.Config.DockerLinks = links
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		switch args[2] {
		case "info":
			return []byte(daemon), nil
		case "container":
			return []byte(`{"ID":"` + containerID + `","Names":"shared"}` + "\n" + `{"ID":"` + unrelatedID + `","Names":"unrelated"}`), nil
		case "image", "volume", "network":
			return nil, nil
		case "compose":
			return nil, errComposeUnavailable
		default:
			return nil, errors.New("unexpected Docker command")
		}
	})
	objects, _, err := run.inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	type consumerDockerObject struct {
		ID               string   `json:"id"`
		Kind             string   `json:"kind"`
		Daemon           string   `json:"daemon"`
		LinkedProjectIDs []string `json:"linkedProjectIDs"`
	}
	wantIDs := []string{first, second}
	if wantIDs[0] > wantIDs[1] {
		wantIDs[0], wantIDs[1] = wantIDs[1], wantIDs[0]
	}
	seen := map[string]consumerDockerObject{}
	for _, object := range objects {
		encoded, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		var decoded consumerDockerObject
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Kind == "container" {
			seen[decoded.ID] = decoded
		}
	}
	shared, ok := seen[containerID]
	if !ok || shared.ID != containerID || shared.Daemon != daemon || len(shared.LinkedProjectIDs) != len(wantIDs) || shared.LinkedProjectIDs[0] != wantIDs[0] || shared.LinkedProjectIDs[1] != wantIDs[1] {
		t.Fatalf("shared container consumer = %+v, want daemon %q and linked IDs %v", shared, daemon, wantIDs)
	}
	unrelated, ok := seen[unrelatedID]
	if !ok || unrelated.ID != unrelatedID || unrelated.Daemon != daemon || len(unrelated.LinkedProjectIDs) != 0 {
		t.Fatalf("unrelated container consumer = %+v, want no linked IDs", unrelated)
	}
}

func TestDockerInventoryComposeAvailability(t *testing.T) {
	for _, tt := range []struct {
		name     string
		probeErr error
	}{
		{"unavailable", dockerCommandFailure(&exec.ExitError{}, "docker: unknown command: docker compose", true)},
		{"available with no stacks", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cli := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "context" {
					return []byte("unix:///var/run/docker.sock"), nil
				}
				switch args[2] {
				case "info":
					return []byte("local-daemon"), nil
				case "container":
					return []byte(`{"ID":"abc","Names":"db"}`), nil
				case "image", "volume", "network":
					return nil, nil
				case "compose":
					if args[3] == "version" {
						return []byte("2.40.0"), tt.probeErr
					}
					if args[3] == "ls" && tt.probeErr == nil {
						return []byte("[]"), nil
					}
				}
				return nil, errors.New("unexpected Docker command")
			})
			objects, composeAvailable, err := cli.inventory(t.Context())
			if err != nil || composeAvailable != (tt.probeErr == nil) || len(objects) != 1 || objects[0].ID != "abc" || objects[0].Kind != "container" || objects[0].Daemon != "local-daemon" {
				t.Fatalf("inventory = %+v, Compose available = %t, err = %v", objects, composeAvailable, err)
			}
		})
	}
}

func TestDockerOutputBounds(t *testing.T) {
	data := make([]byte, 4<<20)
	var stdout dockerOutput
	if n, err := stdout.Write(data); n != len(data) || err != nil {
		t.Fatalf("stdout limit rejected: %d, %v", n, err)
	}
	if _, err := stdout.Write(data[:1]); !errors.Is(err, errDockerOutputLimit) {
		t.Fatalf("stdout over limit: %v", err)
	}
	var logs externalDockerLog
	if n, err := logs.Write(data[:dockerLogLimit+1]); err != nil || n != dockerLogLimit+1 || logs.buffer.Len() != dockerLogLimit || !logs.truncated {
		t.Fatalf("external logs: consumed %d, retained %d, truncated %t, err = %v", n, logs.buffer.Len(), logs.truncated, err)
	}
	var stderr dockerDiagnostics
	if n, err := stderr.Write(data); n != len(data) || err != nil || stderr.buffer.Len() != 16<<10 {
		t.Fatalf("stderr: consumed %d, retained %d, err = %v", n, stderr.buffer.Len(), err)
	}
}

func TestDockerNativeContainerDetails(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("set POORCLOUD_TEST_DOCKER to a local disposable test image")
	}
	ctx := t.Context()
	run := dockerRunner(dockerCommand)
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	// Docker 28 rejects read-only anonymous volumes.
	volume := "poorcloud-details-" + uuid.NewString()
	volumeReview, err := ReviewDockerAction(ctx, "volume", "", "", "", volume)
	if err != nil {
		t.Fatal(err)
	}
	if volumeReview.Daemon != daemon {
		t.Fatalf("volume review daemon = %q, want %q", volumeReview.Daemon, daemon)
	}
	if _, err := run(ctx, "--host", endpoint, "volume", "create", "--", volume); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if current, err := run.daemonIdentity(ctx, endpoint); err != nil || current != daemon {
			t.Errorf("fixture volume %s left in place: daemon changed", volume)
			return
		}
		if _, err := run(ctx, "--host", endpoint, "volume", "rm", "--", volume); err != nil {
			t.Error(err)
		}
	})
	if err := executeDockerAction(ctx, *volumeReview); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("stale volume review refusal = %v", err)
	}
	if err := DockerResourceAction(ctx, DockerObject{ID: volume, Kind: "volume", Daemon: daemon}, "remove"); err == nil || !strings.Contains(err.Error(), "full immutable image or network ID") {
		t.Fatalf("volume removal refusal = %v", err)
	}
	created, err := run(ctx, "--host", endpoint, "container", "run", "--detach", "--pull=never", "--network=bridge", "--memory=64m", "--cpus=0.5", "--read-only", "--mount=type=volume,source="+volume+",destination=/scratch,readonly", "--publish=127.0.0.1::8080", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=/bin/sh", "--", image, "-c", "echo detail-stdout; echo detail-stderr >&2; sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(created))
	if !dockerFullID.MatchString(id) {
		t.Fatal("invalid fixture ID")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if current, err := run.daemonIdentity(ctx, endpoint); err != nil || current != daemon {
			t.Errorf("fixture %s left in place: daemon changed", id)
			return
		}
		if _, err := run(ctx, "--host", endpoint, "container", "rm", "--force", "--volumes", id); err != nil {
			t.Error(err)
		}
	})
	if err := DockerContainerAction(ctx, DockerObject{ID: id, Kind: "container", Daemon: daemon + "-wrong"}, "stop"); err == nil || !strings.Contains(err.Error(), "daemon changed") {
		t.Fatalf("wrong-daemon stop refusal = %v", err)
	}
	detail, err := ReadDockerContainerDetails(ctx, DockerObject{ID: id, Kind: "container", Daemon: daemon})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Logs, "detail-stdout") || !strings.Contains(detail.Logs, "detail-stderr") || !detail.StatsAvailable || detail.ConfiguredMemoryBytes != 64<<20 || detail.ConfiguredNanoCPUs != 500000000 || len(detail.Ports) != 1 || detail.Ports[0].HostIP != "127.0.0.1" || detail.Ports[0].HostPort == "" || len(detail.Mounts) != 1 || !detail.Mounts[0].ReadOnly {
		t.Fatalf("unexpected container details: %+v", detail)
	}
}

func TestDockerNativeReadOnlyInventory(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_DOCKER_READ_ONLY") != "1" {
		t.Skip("set POORCLOUD_TEST_DOCKER_READ_ONLY=1 to query the local Docker daemon")
	}
	objects, composeAvailable, err := ReadDockerInfrastructure(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("POORCLOUD_TEST_DOCKER_COMPOSE") == "1" && !composeAvailable {
		t.Fatal("installed Compose plugin was not detected by the inventory")
	}
	for _, object := range objects {
		if object.ID == "" || object.Daemon == "" {
			t.Fatal("local Docker returned an object without identity")
		}
	}
	t.Logf("read-only inventory: %d objects, Compose available: %t", len(objects), composeAvailable)
}

// Run explicitly with POORCLOUD_TEST_DOCKER set to an already-local test image
// that provides /bin/sleep. The test never pulls or mounts anything.
func newDockerLinkFixture(t *testing.T, image, composeProject string) (DockerObject, func(string)) {
	t.Helper()
	ctx := t.Context()
	run := dockerRunner(dockerCommand)
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--host", endpoint, "container", "create", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges"}
	if composeProject != "" {
		args = append(args, "--label", "com.docker.compose.project="+composeProject,
			"--label", "com.docker.compose.service=fixture",
			"--label", "com.docker.compose.config-hash=test",
			"--label", "com.docker.compose.oneoff=False",
			"--label", "com.docker.compose.project.config_files=/tmp/poorcloud-external-compose.yml")
	}
	args = append(args, "--entrypoint=/bin/sleep", "--", image, "120")
	created, err := dockerCommand(ctx, args...)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(created))
	if !dockerFullID.MatchString(id) {
		t.Fatalf("fixture did not return a full ID: %q", id)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if current, err := run.daemonIdentity(cleanupCtx, endpoint); err != nil || current != daemon {
			t.Errorf("Docker fixture %s left in place: daemon changed or unavailable: %v", id, err)
			return
		}
		if _, err := dockerCommand(cleanupCtx, "--host", endpoint, "container", "rm", "--force", id); err != nil {
			t.Errorf("remove Docker fixture %s: %v", id, err)
		}
	})
	inventory, _, err := ReadDockerInfrastructure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range inventory {
		if object.Kind == "container" && object.ID == id && object.Daemon == daemon {
			checkRunning := func(want string) {
				t.Helper()
				got, err := dockerCommand(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.State.Running}}", id)
				if err != nil || strings.TrimSpace(string(got)) != want {
					t.Fatalf("running = %q, want %s: %v", got, want, err)
				}
			}
			checkRunning("false")
			return object, checkRunning
		}
	}
	t.Fatal("fixture missing from reviewed inventory")
	return DockerObject{}, nil
}

func TestDockerNativeLinkedContainerLifecycle(t *testing.T) {
	image := os.Getenv("POORCLOUD_TEST_DOCKER")
	if image == "" {
		t.Skip("set POORCLOUD_TEST_DOCKER to a local disposable test image")
	}
	r04Reset(t)
	ctx := t.Context()
	composeProject := ""
	if os.Getenv("POORCLOUD_TEST_DOCKER_COMPOSE") == "1" {
		composeProject = "poorcloud-test-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	object, checkRunning := newDockerLinkFixture(t, image, composeProject)
	target := object
	if composeProject != "" {
		inventory, _, err := ReadDockerInfrastructure(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range inventory {
			if item.Kind == "compose" && item.ID == composeProject && item.Daemon == object.Daemon && !item.Owned {
				if !slices.Equal(item.MemberIDs, []string{object.ID}) {
					t.Fatalf("external stack members = %v, want [%s]", item.MemberIDs, object.ID)
				}
				target = item
				break
			}
		}
		if target.Kind != "compose" || target.ID != composeProject || target.Daemon != object.Daemon {
			t.Fatalf("unowned external stack %q not found", composeProject)
		}
	}
	newProject := func() string {
		cfg := r04StaticConfig(t, t.TempDir(), true)
		cfg.Services = cfg.Services[:1]
		cfg.BackendEndpoint = nil
		cfg.Services[0].MemoryMB = 2048
		cfg.Run.MemoryMB = 2048
		return r04Register(t, cfg)
	}
	first, second := newProject(), newProject()
	inventoryCount := func(wantIDs ...string) {
		t.Helper()
		slices.Sort(wantIDs)
		inventory, _, err := ReadDockerInfrastructure(ctx)
		if err != nil {
			t.Fatal(err)
		}
		containers, composes := 0, 0
		for _, item := range inventory {
			if item.Kind == "container" && item.ID == object.ID && item.Daemon == object.Daemon {
				containers++
				if item.LinkedProjects != len(wantIDs) || !slices.Equal(item.LinkedProjectIDs, wantIDs) {
					t.Fatalf("fixture linked projects=%d IDs=%v, want %d and %v", item.LinkedProjects, item.LinkedProjectIDs, len(wantIDs), wantIDs)
				}
			}
			if composeProject != "" && item.Kind == "compose" && item.ID == composeProject && item.Daemon == object.Daemon {
				composes++
				if item.Owned || item.LinkedProjects != len(wantIDs) || !slices.Equal(item.LinkedProjectIDs, wantIDs) {
					t.Fatalf("external stack owned=%t linked projects=%d IDs=%v, want unowned, %d and %v", item.Owned, item.LinkedProjects, item.LinkedProjectIDs, len(wantIDs), wantIDs)
				}
			}
		}
		if containers != 1 {
			t.Fatalf("fixture container entries = %d, want exactly one", containers)
		}
		if composeProject != "" && composes != 1 {
			t.Fatalf("external compose entries = %d, want exactly one", composes)
		}
	}
	checkRunning("false")
	if err := SetDockerLink(ctx, first, target, true); err != nil {
		t.Fatal(err)
	}
	if err := SetDockerLinkStartup(ctx, first, target, true); err != nil {
		t.Fatal(err)
	}
	checkRunning("false")
	if err := SetDockerLink(ctx, second, target, true); err == nil {
		t.Fatal("second project joined dedicated opted-in container")
	}
	if err := StartApplication(first, ApplicationCallbacks{}); err != nil {
		t.Fatalf("start opted-in project: %v", err)
	}
	checkRunning("true")
	if err := StopApplication(first); err != nil {
		t.Fatal(err)
	}
	checkRunning("true")
	if err := DockerContainerAction(ctx, object, "stop"); err == nil || !strings.Contains(err.Error(), "linked to projects") {
		t.Fatalf("linked stop returned %v", err)
	}
	checkRunning("true")
	if err := SetDockerLinkStartup(ctx, first, object, false); err != nil {
		t.Fatal(err)
	}
	if err := SetDockerLink(ctx, second, target, true); err != nil {
		t.Fatal(err)
	}
	inventoryCount(first, second)
	if composeProject != "" {
		stack := DockerObject{ID: composeProject, Kind: "compose", Daemon: object.Daemon}
		if err := DockerComposeStackAction(ctx, stack, "stop"); err == nil {
			t.Fatal("stopped external stack shared with linked container")
		}
		checkRunning("true")
	}
	if err := SetDockerLinkStartup(ctx, first, target, true); err == nil {
		t.Fatal("enabled startup on shared container")
	}
	if err := SetDockerLinkStartup(ctx, second, target, true); err == nil {
		t.Fatal("enabled startup on shared container from second project")
	}
	for _, project := range []string{first, second} {
		if err := StartApplication(project, ApplicationCallbacks{}); err != nil {
			t.Fatalf("start project %s: %v", project, err)
		}
		checkRunning("true")
		if err := StopApplication(project); err != nil {
			t.Fatalf("stop project %s: %v", project, err)
		}
		checkRunning("true")
	}
	if err := RemoveProject(first); err != nil {
		t.Fatal(err)
	}
	checkRunning("true")
	inventoryCount(second)
	if err := StartApplication(second, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	checkRunning("true")
	if err := StopApplication(second); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProject(second); err != nil {
		t.Fatal(err)
	}
	checkRunning("true")
	inventoryCount()
	if err := DockerContainerAction(ctx, object, "stop"); err != nil {
		t.Fatalf("explicit stop after unlink: %v", err)
	}
	checkRunning("false")
	if err := DockerContainerAction(ctx, object, "start"); err != nil {
		t.Fatalf("explicit start after unlink: %v", err)
	}
	checkRunning("true")
	if err := DockerContainerAction(ctx, object, "stop"); err != nil {
		t.Fatalf("explicit stop after unlink: %v", err)
	}
	checkRunning("false")
}

func TestDockerActionRequiresReviewedDaemonAndIdentity(t *testing.T) {
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: "daemon-one"}
	for _, current := range []string{"daemon-two", ""} {
		if err := checkDockerDaemon(object, current); err == nil {
			t.Fatalf("accepted a different daemon: %q", current)
		}
	}
	if err := checkDockerDaemon(object, object.Daemon); err != nil {
		t.Fatal(err)
	}
	if err := checkDockerActionTarget(object, "start"); err != nil {
		t.Fatal(err)
	}
	if err := checkDockerActionTarget(object, "remove"); err == nil {
		t.Fatal("accepted deletion")
	}
	object.ID = object.ID[:12]
	if err := checkDockerActionTarget(object, "stop"); err == nil {
		t.Fatal("accepted abbreviated identity")
	}
}

func TestDockerLinkedContainerIsNotMutable(t *testing.T) {
	ResetForTesting(t.TempDir())
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: "local|daemon"}
	if count := dockerLinkCount(object); count != 0 {
		t.Fatalf("unlinked count = %d", count)
	}
	registry.mu.Lock()
	for _, id := range []string{"one", "two"} {
		registry.projects[id] = &Project{ProjectID: id, Config: ProjectConfig{DockerLinks: []DockerLink{{Daemon: object.Daemon, ContainerID: object.ID}}}}
	}
	registry.mu.Unlock()
	if count := dockerLinkCount(object); count != 2 {
		t.Fatalf("shared count = %d", count)
	}
	if err := checkDockerActionTarget(object, "stop"); err == nil {
		t.Fatal("linked container could be stopped")
	}
}

func TestDockerLinkProjectStartupPolicy(t *testing.T) {
	ResetForTesting(t.TempDir())
	projectID, err := RegisterProject(testScan("linked"), testConfig(3219, 512))
	if err != nil {
		t.Fatal(err)
	}
	secondID, err := RegisterProject(testScan("second consumer"), testConfig(3221, 512))
	if err != nil {
		t.Fatal(err)
	}
	const daemonID = "local-daemon"
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: daemonID, Name: "database"}
	var commands [][]string
	currentID, owner := object.ID, ""
	cli := dockerRunner(func(ctx context.Context, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		commands = append(commands, append([]string(nil), args...))
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		switch args[2] {
		case "info":
			return []byte(daemonID), nil
		case "container":
			if args[3] == "inspect" {
				return []byte(currentID + "|" + owner), nil
			}
			if args[3] == "start" {
				return nil, nil
			}
		}
		return nil, errors.New("unexpected Docker command")
	})
	link := func(id string, object DockerObject, linked bool) error {
		return cli.setDockerLink(context.Background(), id, object, linked)
	}
	if err := link(projectID, object, true); err != nil {
		t.Fatal(err)
	}
	if err := cli.setDockerLinkStartup(context.Background(), projectID, object, true); err != nil {
		t.Fatalf("dedicated opt-in: %v", err)
	}
	project, err := SnapshotProject(projectID)
	if err != nil || len(project.Config.DockerLinks) != 1 || !project.Config.DockerLinks[0].StartWithProject {
		t.Fatalf("dedicated startup preference = %+v, %v", project, err)
	}
	commands = nil
	owner = "external-run"
	if err := cli.startDockerLinks(context.Background(), projectID, project.Config.DockerLinks); err == nil {
		t.Fatal("started a container after an external ownership receipt appeared")
	}
	for _, args := range commands {
		if strings.Join(args, " ") == "--host unix:///var/run/docker.sock container start "+object.ID {
			t.Fatalf("started container with external ownership receipt: %q", commands)
		}
	}
	commands = nil
	owner = ""
	commands = nil
	if err := cli.startDockerLinks(context.Background(), projectID, project.Config.DockerLinks); err != nil {
		t.Fatalf("opted-in start: %v", err)
	}
	inspectIndex, startIndex := -1, -1
	for i, args := range commands {
		if len(args) >= 4 && args[2] == "container" && args[3] == "inspect" {
			inspectIndex = i
		}
		if strings.Join(args, " ") == "--host unix:///var/run/docker.sock container start "+object.ID {
			startIndex = i
		}
	}
	if len(commands) < 4 || commands[0][0] != "context" || commands[1][2] != "info" || inspectIndex < 2 || startIndex <= inspectIndex {
		t.Fatalf("start commands (expected live inspect before exact start): %q", commands)
	}
	commands = nil
	links := append([]DockerLink(nil), project.Config.DockerLinks...)
	links[0].StartWithProject = false
	if err := cli.startDockerLinks(context.Background(), projectID, links); err != nil || len(commands) != 0 {
		t.Fatalf("non-opted-in start: commands=%q err=%v", commands, err)
	}
	failingStart := dockerRunner(func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("simulated start failure")
	})
	if err := failingStart.startDockerLinks(context.Background(), projectID, project.Config.DockerLinks); err == nil {
		t.Fatal("reported successful startup after CLI failure")
	}
	project, err = SnapshotProject(projectID)
	if err != nil || !project.Config.DockerLinks[0].StartWithProject {
		t.Fatalf("failed start changed saved preference: %+v, %v", project, err)
	}

	if err := cli.setDockerLink(context.Background(), secondID, object, true); err == nil {
		t.Fatal("second consumer joined an opted-in dedicated resource")
	}
	if err := cli.setDockerLinkStartup(context.Background(), projectID, object, false); err != nil {
		t.Fatalf("shared startup disable: %v", err)
	}
	if err := cli.setDockerLink(context.Background(), secondID, object, true); err != nil {
		t.Fatalf("second consumer could not join after startup was disabled: %v", err)
	}
	if err := cli.setDockerLinkStartup(context.Background(), projectID, object, true); err == nil {
		t.Fatal("enabled startup after resource became shared")
	}
	project, err = SnapshotProject(projectID)
	if err != nil || project.Config.DockerLinks[0].StartWithProject {
		t.Fatalf("shared disable preference = %+v, %v", project, err)
	}

	// Unlink before testing daemon and identity drift on a dedicated link.
	if err := link(secondID, object, false); err != nil {
		t.Fatal(err)
	}
	if err := cli.setDockerLinkStartup(context.Background(), projectID, object, true); err != nil {
		t.Fatal(err)
	}
	changedDaemon := dockerRunner(func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		if args[2] == "info" {
			return []byte("changed-daemon"), nil
		}
		return nil, errors.New("unexpected Docker command")
	})
	if err := changedDaemon.setDockerLinkStartup(context.Background(), projectID, object, true); err == nil {
		t.Fatal("accepted changed daemon on enable")
	}
	wrongID := dockerRunner(func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		if args[2] == "info" {
			return []byte(daemonID), nil
		}
		if args[3] == "inspect" {
			return []byte(strings.Repeat("b", 64) + "|"), nil
		}
		return nil, errors.New("unexpected Docker command")
	})
	if err := wrongID.setDockerLinkStartup(context.Background(), projectID, object, true); err == nil {
		t.Fatal("accepted changed container ID on enable")
	}
	wrongOwner := dockerRunner(func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		if args[2] == "info" {
			return []byte(daemonID), nil
		}
		if args[3] == "inspect" {
			return []byte(object.ID + "|poorcloud-run"), nil
		}
		return nil, errors.New("unexpected Docker command")
	})
	if err := wrongOwner.setDockerLinkStartup(context.Background(), projectID, object, true); err == nil {
		t.Fatal("accepted owned container on enable")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cli.setDockerLinkStartup(canceled, projectID, object, true); err == nil {
		t.Fatal("accepted canceled enable")
	}

	if err := cli.setDockerLinkStartup(context.Background(), projectID, object, false); err != nil {
		t.Fatalf("offline disable: %v", err)
	}
	offline := dockerRunner(func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") })
	if err := offline.setDockerLinkStartup(context.Background(), projectID, object, false); err != nil {
		t.Fatalf("disable required Docker: %v", err)
	}
	project, err = SnapshotProject(projectID)
	if err != nil || project.Config.DockerLinks[0].StartWithProject {
		t.Fatalf("offline disable preference = %+v, %v", project, err)
	}
	for _, args := range commands {
		if len(args) >= 4 && args[2] == "container" && (args[3] == "stop" || args[3] == "rm" || args[3] == "remove") {
			t.Fatalf("link policy stopped or deleted resource: %q", args)
		}
	}
}

func TestDockerOptedInLegacyStartFailsBeforeServer(t *testing.T) {
	storage := t.TempDir()
	ResetForTesting(storage)
	root := t.TempDir()
	if err := os.WriteFile(root+"/package.json", []byte(`{"scripts":{"dev":"node server.js"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	scan := testScan("legacy-start")
	scan.ProjectPath = root
	cfg := testConfig(3223, 512)
	cfg.ProjectPath = root
	id, err := RegisterProject(scan, cfg)
	if err != nil {
		t.Fatal(err)
	}
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: "offline-daemon", Name: "database"}
	if err := changeProject(id, func(p *Project) error {
		p.Config.DockerLinks = []DockerLink{{Daemon: object.Daemon, ContainerID: object.ID, Name: object.Name, StartWithProject: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := StartProject(id, nil, nil, nil, nil, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "docker") {
		t.Fatalf("expected Docker admission failure, got %v", err)
	}
	project, err := SnapshotProject(id)
	if err != nil || project.Status != StatusError {
		t.Fatalf("failed Docker admission status = %+v, %v", project, err)
	}
	if err := SetDockerLinkStartup(context.Background(), id, object, false); err != nil {
		t.Fatalf("offline startup disable: %v", err)
	}
	project, err = SnapshotProject(id)
	if err != nil || project.Config.DockerLinks[0].StartWithProject {
		t.Fatalf("offline disable not saved: %+v, %v", project, err)
	}
}

func TestDockerOptedInLinkBlocksActionsAndUnlinkPreservesOtherProject(t *testing.T) {
	ResetForTesting(t.TempDir())
	first, err := RegisterProject(testScan("first"), testConfig(3225, 512))
	if err != nil {
		t.Fatal(err)
	}
	second, err := RegisterProject(testScan("second"), testConfig(3227, 512))
	if err != nil {
		t.Fatal(err)
	}
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: "offline-daemon", Name: "database"}
	for _, id := range []string{first, second} {
		if err := changeProject(id, func(p *Project) error {
			p.Config.DockerLinks = []DockerLink{{Daemon: object.Daemon, ContainerID: object.ID, Name: object.Name, StartWithProject: id == first}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"start", "stop", "cleanup"} {
		if err := checkDockerActionTarget(object, action); err == nil {
			t.Fatalf("%s allowed for opted-in linked container", action)
		}
	}
	if err := SetDockerLink(context.Background(), first, object, false); err != nil {
		t.Fatal(err)
	}
	if err := checkDockerActionTarget(object, "stop"); err == nil {
		t.Fatal("unlink cleared protection for another project")
	}
}
func TestDockerLinkSurvivesSettingsAndUnlinksOffline(t *testing.T) {
	storage := t.TempDir()
	ResetForTesting(storage)
	id, err := RegisterProject(testScan("linked"), testConfig(3219, 512))
	if err != nil {
		t.Fatal(err)
	}
	object := DockerObject{ID: strings.Repeat("a", 64), Kind: "container", Daemon: "offline-daemon", Name: "database"}
	// Seed a previously verified link; recovery and unlink must work without Docker.
	if err := changeProject(id, func(p *Project) error {
		p.Config.DockerLinks = []DockerLink{{Daemon: object.Daemon, ContainerID: object.ID, Name: object.Name}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	project, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	project.Config.DockerLinks = nil
	if err := UpdateProjectSettings(id, project.Config, project.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(storage)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	if err := checkDockerActionTarget(object, "stop"); err == nil {
		t.Fatal("settings save or reload lost protection for linked container")
	}
	if err := SetDockerLink(context.Background(), id, object, false); err != nil {
		t.Fatal(err)
	}
	ResetForTesting(storage)
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	if err := checkDockerActionTarget(object, "stop"); err != nil {
		t.Fatalf("offline unlink did not persist: %v", err)
	}
}

func TestDockerComposeInventoryKeepsStackIdentity(t *testing.T) {
	stacks, err := decodeDockerStacks([]byte(`[{"Name":"demo","Status":"running(2)","ConfigFiles":"/workspace/compose.yml"}]`))
	if err != nil || len(stacks) != 1 || stacks[0].ID != "demo" || stacks[0].Kind != "compose" || stacks[0].Status != "running(2)" || stacks[0].Owned {
		t.Fatalf("stacks: %+v, %v", stacks, err)
	}
	if stacks, err := decodeDockerStacks([]byte(`[{"Status":"running(1)"}]`)); err == nil {
		t.Fatalf("accepted unnamed stack: %+v", stacks)
	}
}

func TestDockerInventoryIdentityAndLocalEndpoint(t *testing.T) {
	for _, value := range []string{"tcp://127.0.0.1:2375", "ssh://user@host", "unix://relative"} {
		if localDockerEndpoint(value) {
			t.Fatalf("unsafe endpoint %s", value)
		}
	}
	for _, value := range []string{"unix:///var/run/docker.sock", "npipe:////./pipe/docker_engine"} {
		if !localDockerEndpoint(value) {
			t.Fatalf("local endpoint rejected %s", value)
		}
	}
	if _, err := decodeDockerInventory([]byte(`{"ID":"abc","Names":"db"}` + "\n" + `{"ID":"def","Names":"cache"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeDockerInventory([]byte(`{"Names":"db"}`)); err == nil {
		t.Fatal("missing object identity accepted")
	}
}
