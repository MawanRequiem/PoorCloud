package projects

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDockerBuildArgumentsUseSupportedCLIOptions(t *testing.T) {
	want := []string{"build", "--file", "-", "--tag", "image:reviewed", "--", "/tmp/context"}
	if got := dockerBuildArguments("image:reviewed", "/tmp/context"); !slices.Equal(got, want) {
		t.Fatalf("dockerBuildArguments() = %v, want %v", got, want)
	}
}
func TestDockerBuildReviewRejectsOutsideAndChangedDockerfile(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "Dockerfile")
	other := filepath.Join(outside, "Dockerfile")
	for _, path := range []string{file, other} {
		if err := os.WriteFile(path, []byte("FROM scratch\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := readDockerBuildSource(root, other); err == nil {
		t.Fatal("accepted Dockerfile outside build context")
	}
	first, err := readDockerBuildSource(root, file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("FROM scratch\nLABEL test=changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	review := DockerActionReview{Kind: "build", Context: first.root, Dockerfile: first.file, DockerfileSHA256: first.digest, source: first}
	if _, err := review.recheckBuildSource(); err == nil {
		t.Fatal("accepted Dockerfile changed after consent")
	}
}

func TestDockerImageReviewRequiresExplicitSafeReference(t *testing.T) {
	for _, ref := range []string{"--all-tags", "https://registry.example/image:latest", "user:pass@host/image:tag", "image", "alpine:*", "\"alpine:3\"", "foo:tag\n", "foo:tag;whoami"} {
		if validDockerActionImage(ref, "pull") {
			t.Fatalf("accepted ambiguous or unsafe reference %q", ref)
		}
	}
	for _, ref := range []string{"alpine:3.20", "localhost:5000/example/image:local", "ghcr.io/example/image:stable", "library/alpine@sha256:" + strings.Repeat("a", 64)} {
		if !validDockerActionImage(ref, "pull") {
			t.Fatalf("rejected reference %q", ref)
		}
	}
	if validDockerActionImage("alpine@sha256:"+strings.Repeat("a", 64), "build") {
		t.Fatal("accepted immutable digest as build tag")
	}
}

func TestDockerReviewIdentifiesRegistry(t *testing.T) {
	for image, want := range map[string]string{
		"ghcr.io/team/app:stable": "ghcr.io",
		"localhost:5000/app:dev":  "localhost:5000",
		"team/app:dev":            "docker.io",
		"app:dev":                 "docker.io",
	} {
		if got := dockerRegistryForImage(image); got != want {
			t.Errorf("dockerRegistryForImage(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestDockerPushRequiresExplicitRegistryAndLocalTag(t *testing.T) {
	for _, ref := range []string{"node:22", "team/node:22", "ghcr.io/team/node@sha256:" + strings.Repeat("a", 64)} {
		if validDockerActionImage(ref, "push") {
			t.Fatalf("accepted ambiguous publish target %q", ref)
		}
	}
	for _, ref := range []string{"ghcr.io/team/node:22", "localhost:5000/node:22"} {
		if !validDockerActionImage(ref, "push") {
			t.Fatalf("rejected explicit publish target %q", ref)
		}
	}
	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		if args[2] == "info" {
			return []byte("reviewed"), nil
		}
		if args[2] == "image" && args[3] == "ls" {
			return nil, nil
		}
		t.Fatalf("unexpected Docker command: %v", args)
		return nil, nil
	})
	review := DockerActionReview{Kind: "push", Image: "ghcr.io/team/node:22", Daemon: "reviewed", PreviousImage: "sha256:" + strings.Repeat("a", 64), endpoint: "unix:///var/run/docker.sock"}
	if _, err := run.recheckDockerAction(t.Context(), review); err == nil || !strings.Contains(err.Error(), "tag changed") {
		t.Fatalf("deleted reviewed tag must block the push: %v", err)
	}
}

func TestDockerOperationRechecksDaemonAndTagBeforeMutation(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct{ daemon, image string }{{"changed", id}, {"reviewed", "sha256:" + strings.Repeat("b", 64)}} {
		run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "context" {
				return []byte("unix:///var/run/docker.sock"), nil
			}
			if args[2] == "info" {
				return []byte(tc.daemon), nil
			}
			if args[2] == "image" && args[3] == "ls" {
				return []byte(tc.image + "\n"), nil
			}
			t.Fatalf("unexpected mutation or inspection: %v", args)
			return nil, errors.New("unexpected command")
		})
		review := DockerActionReview{Kind: "pull", Image: "test:latest", Daemon: "reviewed", PreviousImage: id, endpoint: "unix:///var/run/docker.sock"}
		if _, err := run.recheckDockerAction(t.Context(), review); err == nil {
			t.Fatalf("accepted changed target: %+v", tc)
		}
	}
}

// The fixture needs no base image, network or user-owned Docker resources.
func TestDockerNativeExplicitBuild(t *testing.T) {
	if os.Getenv("POORCLOUD_TEST_DOCKER_BUILD") != "1" {
		t.Skip("set POORCLOUD_TEST_DOCKER_BUILD=1 to build a disposable scratch image")
	}
	root := t.TempDir()
	file := filepath.Join(root, "Dockerfile")
	fixtureLabel := "io.poorcloud.test.fixture=" + uuid.NewString()
	if err := os.WriteFile(file, []byte("FROM scratch\nLABEL "+fixtureLabel+"\nCOPY fixture.txt /fixture.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	repo, tag := "poorcloud-build-fixture", uuid.NewString()
	registry := os.Getenv("POORCLOUD_TEST_DOCKER_REGISTRY")
	if registry != "" {
		if err := waitForTestRegistry(t.Context(), registry); err != nil {
			t.Fatal(err)
		}
	}
	image := repo + ":" + tag
	if registry != "" {
		image = registry + "/" + image
	}
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte(image), 0600); err != nil {
		t.Fatal(err)
	}
	review, err := ReviewDockerAction(t.Context(), "build", image, root, file, "")
	if err != nil {
		t.Fatal(err)
	}
	if review.PreviousImage != "" {
		t.Fatal("disposable tag is already present")
	}
	obsoleteReview, err := ReviewDockerAction(t.Context(), "build", image, root, file, "")
	if err != nil {
		t.Fatal(err)
	}
	if obsoleteReview.PreviousImage != "" {
		t.Fatal("disposable tag is already present")
	}
	run := dockerRunner(dockerCommand)
	var id string
	var idErr error
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := run.checkActionDaemon(ctx, review.endpoint, review.Daemon); err != nil {
			t.Errorf("fixture daemon changed: %v", err)
			return
		}
		if idErr == nil && composeImageID.MatchString(id) {
			currentID, err := run.currentImageTag(ctx, review.endpoint, image)
			if err != nil {
				t.Error(err)
				return
			}
			if currentID == "" {
				return
			}
			if currentID != id {
				t.Errorf("refusing to remove replacement fixture image %s; built image was %s", currentID, id)
				return
			}
			if err := DockerResourceAction(ctx, DockerObject{Kind: "image", ID: id, Daemon: review.Daemon}, "remove"); err != nil {
				t.Errorf("remove disposable fixture: %v", err)
			}
			return
		}
		data, err := run(ctx, "--host", review.endpoint, "image", "ls", "--no-trunc", "--filter", "label="+fixtureLabel, "--format", "{{.ID}}")
		if err != nil {
			t.Errorf("find labeled fixture image: %v", err)
			return
		}
		candidates := strings.Fields(string(data))
		if len(candidates) == 0 {
			return
		}
		if len(candidates) != 1 || !composeImageID.MatchString(candidates[0]) {
			t.Errorf("refusing cleanup: fixture label resolved to ambiguous or mutable image IDs: %v", candidates)
			return
		}
		inspect, err := run(ctx, "--host", review.endpoint, "image", "inspect", "--format", `{{.Id}}|{{index .Config.Labels "io.poorcloud.test.fixture"}}`, "--", candidates[0])
		if err != nil {
			t.Errorf("verify labeled fixture image: %v", err)
			return
		}
		inspectedID, label, _ := strings.Cut(strings.TrimSpace(string(inspect)), "|")
		if inspectedID != candidates[0] || !composeImageID.MatchString(inspectedID) || label != strings.TrimPrefix(fixtureLabel, "io.poorcloud.test.fixture=") {
			t.Errorf("refusing cleanup: fixture image identity or label did not match")
			return
		}
		if err := DockerResourceAction(ctx, DockerObject{Kind: "image", ID: inspectedID, Daemon: review.Daemon}, "remove"); err != nil {
			t.Errorf("remove labeled disposable fixture: %v", err)
		}
	})
	if err := executeDockerAction(t.Context(), *review); err != nil {
		t.Fatal(err)
	}
	id, idErr = run.currentImageTag(t.Context(), review.endpoint, image)
	if idErr != nil || !composeImageID.MatchString(id) {
		t.Fatalf("explicit build did not return the reviewed tag: %v", idErr)
	}
	if err := executeDockerAction(t.Context(), *obsoleteReview); err == nil || !strings.Contains(err.Error(), "local image tag changed") {
		t.Fatalf("obsolete build review did not reject changed local tag: %v", err)
	}
	if currentID, err := run.currentImageTag(t.Context(), review.endpoint, image); err != nil || currentID != id {
		t.Fatalf("obsolete build review changed the built tag: %v", err)
	}
	if registry != "" {
		publication, err := ReviewDockerAction(t.Context(), "push", image, "", "", "")
		if err != nil || publication.PreviousImage != id {
			t.Fatalf("review did not resolve the built image: %v", err)
		}
		if publication.Registry != registry {
			t.Fatalf("publication registry %q does not match fixture registry %q", publication.Registry, registry)
		}
		if err := executeDockerAction(t.Context(), *publication); err != nil {
			t.Fatal(err)
		}
		client := testRegistryClient()
		defer client.CloseIdleConnections()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, "http://"+registry+"/v2/"+repo+"/manifests/"+tag, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json")
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK || !composeImageID.MatchString(response.Header.Get("Docker-Content-Digest")) {
			t.Fatalf("registry did not serve the published manifest: %s", response.Status)
		}
	}
	if err := DockerResourceAction(t.Context(), DockerObject{Kind: "image", ID: id, Daemon: review.Daemon}, "remove"); err != nil {
		t.Fatal(err)
	}
	if id, err := run.currentImageTag(t.Context(), review.endpoint, image); err != nil || id != "" {
		t.Fatalf("fixture tag not removed: %v", err)
	}
}

func testRegistryClient() *http.Client {
	return &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func waitForTestRegistry(ctx context.Context, address string) error {
	invalidAddress := errors.New("registry fixture must use 127.0.0.1 with an explicit port")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return invalidAddress
	}
	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNumber == 0 || strconv.FormatUint(portNumber, 10) != port {
		return invalidAddress
	}

	client := testRegistryClient()
	defer client.CloseIdleConnections()
	url := "http://" + net.JoinHostPort(host, strconv.FormatUint(portNumber, 10)) + "/v2/"
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, url, nil)
		if err == nil {
			var response *http.Response
			response, err = client.Do(req)
			if response != nil {
				response.Body.Close()
				if response.StatusCode == http.StatusOK {
					cancel()
					return nil
				}
				if response.StatusCode < 500 {
					cancel()
					return fmt.Errorf("registry readiness returned non-retryable status %s", response.Status)
				}
				err = fmt.Errorf("registry readiness returned %s", response.Status)
			}
		}
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
		if attempt < 3 {
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return fmt.Errorf("registry readiness failed after 4 attempts: %w", lastErr)
}

func TestDockerResourceRemovalRejectsMutableOrChangedIdentity(t *testing.T) {
	for _, object := range []DockerObject{{Kind: "volume", ID: "named-volume", Daemon: "reviewed"}, {Kind: "network", ID: "short", Daemon: "reviewed"}, {Kind: "image", ID: "sha256:" + strings.Repeat("a", 64), Daemon: "reviewed"}} {
		run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "context" {
				return []byte("unix:///var/run/docker.sock"), nil
			}
			if args[2] == "info" {
				return []byte("reviewed"), nil
			}
			if args[3] == "inspect" {
				return []byte("sha256:" + strings.Repeat("b", 64)), nil
			}
			t.Fatalf("unexpected mutation: %v", args)
			return nil, errors.New("unexpected command")
		})
		if err := run.removeDockerResource(t.Context(), object); err == nil {
			t.Fatalf("accepted stale or mutable resource %+v", object)
		}
	}
}
