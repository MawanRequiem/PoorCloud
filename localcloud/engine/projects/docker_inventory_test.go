package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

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
	var stderr dockerDiagnostics
	if n, err := stderr.Write(data); n != len(data) || err != nil || stderr.buffer.Len() != 16<<10 {
		t.Fatalf("stderr: consumed %d, retained %d, err = %v", n, stderr.buffer.Len(), err)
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
func TestDockerNativeLinkedContainerLifecycle(t *testing.T) {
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
	created, err := dockerCommand(ctx, "--host", endpoint, "container", "create", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=/bin/sleep", "--", image, "120")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(created))
	if !dockerFullID.MatchString(id) {
		t.Fatalf("fixture did not return a full ID: %q", id)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if current, err := run.daemonIdentity(ctx, endpoint); err != nil || current != daemon {
			t.Errorf("Docker fixture %s left in place: daemon changed or unavailable: %v", id, err)
			return
		}
		if _, err := dockerCommand(ctx, "--host", endpoint, "container", "rm", "--force", id); err != nil {
			t.Errorf("remove Docker fixture %s: %v", id, err)
		}
	})
	var object DockerObject
	inventory, _, err := ReadDockerInfrastructure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range inventory {
		if candidate.Kind == "container" && candidate.ID == id {
			object = candidate
			break
		}
	}
	if object.Daemon != daemon {
		t.Fatal("fixture missing from reviewed inventory")
	}
	ResetForTesting(t.TempDir())
	project, err := RegisterProject(testScan("docker-fixture"), testConfig(3220, 512))
	if err != nil {
		t.Fatal(err)
	}
	checkRunning := func(want string) {
		t.Helper()
		got, err := dockerCommand(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.State.Running}}", id)
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Fatalf("running = %q, want %s: %v", got, want, err)
		}
	}
	if err := DockerContainerAction(ctx, object, "start"); err != nil {
		t.Fatal(err)
	}
	if err := SetDockerLink(ctx, project, object, true); err != nil {
		t.Fatal(err)
	}
	if err := DockerContainerAction(ctx, object, "stop"); err == nil || !strings.Contains(err.Error(), "linked to projects") {
		t.Fatalf("linked stop returned %v", err)
	}
	if err := RemoveProject(project); err != nil {
		t.Fatal(err)
	}
	checkRunning("true")
	if err := DockerContainerAction(ctx, object, "stop"); err != nil {
		t.Fatal(err)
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
	if err != nil || len(stacks) != 1 || stacks[0].ID != "demo" || stacks[0].Kind != "compose" || stacks[0].Status != "running(2)" {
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
