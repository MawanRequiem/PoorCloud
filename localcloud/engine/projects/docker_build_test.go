package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
	if err := os.WriteFile(file, []byte("FROM scratch\nCOPY fixture.txt /fixture.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	image := "poorcloud-build-fixture:" + uuid.NewString()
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
	run := dockerRunner(dockerCommand)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := run.checkActionDaemon(ctx, review.endpoint, review.Daemon); err != nil {
			t.Errorf("fixture daemon changed: %v", err)
			return
		}
		id, err := run.currentImageTag(ctx, review.endpoint, image)
		if err != nil {
			t.Error(err)
			return
		}
		if id != "" {
			if err := DockerResourceAction(ctx, DockerObject{Kind: "image", ID: id, Daemon: review.Daemon}, "remove"); err != nil {
				t.Errorf("remove disposable fixture: %v", err)
			}
		}
	})
	if err := executeDockerAction(t.Context(), *review); err != nil {
		t.Fatal(err)
	}
	id, err := run.currentImageTag(t.Context(), review.endpoint, image)
	if err != nil || !composeImageID.MatchString(id) {
		t.Fatalf("explicit build did not return the reviewed tag: %v", err)
	}
	if err := DockerResourceAction(t.Context(), DockerObject{Kind: "image", ID: id, Daemon: review.Daemon}, "remove"); err != nil {
		t.Fatal(err)
	}
	if id, err := run.currentImageTag(t.Context(), review.endpoint, image); err != nil || id != "" {
		t.Fatalf("fixture tag not removed: %v", err)
	}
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
