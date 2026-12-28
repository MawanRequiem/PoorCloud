package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/operations"
)

// DockerActionReview identifies an explicit request, not an instruction to run
// a command supplied by the frontend. Only the native application retains the
// original review; the renderer receives the display fields and a one-shot ID.
type DockerActionReview struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Image            string `json:"image,omitempty"`
	Registry         string `json:"registry,omitempty"`
	Context          string `json:"context,omitempty"`
	Dockerfile       string `json:"dockerfile,omitempty"`
	DockerfileSHA256 string `json:"dockerfileSHA256,omitempty"`
	Daemon           string `json:"daemon"`
	PreviousImage    string `json:"previousImage,omitempty"`
	Name             string `json:"name,omitempty"`
	endpoint         string
	source           dockerBuildSource
}

type dockerBuildSource struct {
	root, file, digest string
	rootInfo, fileInfo os.FileInfo
	data               []byte
}

const maxDockerfileSize = 1 << 20

func canonicalDockerBuildPath(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return "", errors.New("select an absolute local Docker build path")
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || strings.HasPrefix(filepath.ToSlash(canonical), "//") {
		return "", errors.New("cannot resolve local Docker build path")
	}
	return canonical, nil
}

func readDockerBuildSource(root, file string) (dockerBuildSource, error) {
	var source dockerBuildSource
	var err error
	source.root, err = canonicalDockerBuildPath(root)
	if err != nil {
		return source, err
	}
	source.file, err = canonicalDockerBuildPath(file)
	if err != nil {
		return source, err
	}
	relative, err := filepath.Rel(source.root, source.file)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return source, errors.New("Dockerfile must be inside the selected build context")
	}
	dir, err := os.OpenRoot(source.root)
	if err != nil {
		return source, errors.New("cannot open Docker build context")
	}
	defer dir.Close()
	source.rootInfo, err = dir.Stat(".")
	if err != nil {
		return source, errors.New("cannot inspect Docker build context")
	}
	info, err := dir.Stat(relative)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxDockerfileSize {
		return source, errors.New("select a regular Dockerfile no larger than 1 MiB")
	}
	opened, err := dir.Open(relative)
	if err != nil {
		return source, errors.New("cannot open selected Dockerfile")
	}
	defer opened.Close()
	source.fileInfo, err = opened.Stat()
	if err != nil || !source.fileInfo.Mode().IsRegular() || !os.SameFile(info, source.fileInfo) {
		return source, errors.New("Dockerfile changed while it was being reviewed")
	}
	source.data, err = io.ReadAll(io.LimitReader(opened, maxDockerfileSize+1))
	if err != nil || len(source.data) == 0 || len(source.data) > maxDockerfileSize {
		return source, errors.New("Dockerfile must contain 1 byte to 1 MiB")
	}
	source.digest = fmt.Sprintf("%x", sha256.Sum256(source.data))
	return source, nil
}

func (review DockerActionReview) recheckBuildSource() ([]byte, error) {
	current, err := readDockerBuildSource(review.Context, review.Dockerfile)
	if err != nil {
		return nil, err
	}
	if current.root != review.Context || current.file != review.Dockerfile || current.digest != review.DockerfileSHA256 ||
		!os.SameFile(review.source.rootInfo, current.rootInfo) || !os.SameFile(review.source.fileInfo, current.fileInfo) {
		return nil, errors.New("Docker build context or Dockerfile changed; select and review again")
	}
	return current.data, nil
}

// Accept a deliberate tag or immutable digest, never implicit latest, wildcards,
// options, registry URLs or embedded credentials. Docker validates repository syntax.
var dockerTaggedImage = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/)?(?:[a-z0-9][a-z0-9._-]*/)*[a-z0-9][a-z0-9._-]*:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
var dockerDigestImage = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/)?(?:[a-z0-9][a-z0-9._-]*/)*[a-z0-9][a-z0-9._-]*@sha256:[a-f0-9]{64}$`)
var dockerResourceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var dockerActionActive atomic.Bool

func dockerRegistryForImage(image string) string {
	repository := strings.SplitN(image, "@", 2)[0]
	first, _, hasSlash := strings.Cut(repository, "/")
	if hasSlash && (first == "localhost" || strings.ContainsAny(first, ".:")) {
		return first
	}
	if !hasSlash {
		return "docker.io"
	}
	return "docker.io"
}

func validDockerActionImage(image, kind string) bool {
	if kind == "push" {
		registry, _, ok := strings.Cut(image, "/")
		return ok && len(image) <= 512 && (registry == "localhost" || strings.ContainsAny(registry, ".:")) && dockerTaggedImage.MatchString(image)
	}
	return len(image) <= 512 && (dockerTaggedImage.MatchString(image) || kind == "pull" && dockerDigestImage.MatchString(image))
}

func (run dockerRunner) currentImageTag(ctx context.Context, endpoint, image string) (string, error) {
	if dockerDigestImage.MatchString(image) {
		return "", nil
	}
	data, err := run(ctx, "--host", endpoint, "image", "ls", "--no-trunc", "--filter", "reference="+image, "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	id := ""
	for _, candidate := range strings.Fields(string(data)) {
		if !composeImageID.MatchString(candidate) || id != "" && id != candidate {
			return "", errors.New("Docker image reference did not resolve to a unique local image")
		}
		id = candidate
	}
	return id, nil
}

func (run dockerRunner) checkCreateName(ctx context.Context, endpoint, kind, name string) error {
	data, err := run(ctx, "--host", endpoint, kind, "ls", "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	for _, existing := range strings.Fields(string(data)) {
		if existing == name {
			return errors.New("a Docker resource with this name already exists")
		}
	}
	return nil
}

// ReviewDockerAction inspects local state without mutating Docker or a registry.
func ReviewDockerAction(ctx context.Context, kind, image, root, file, name string) (*DockerActionReview, error) {
	review := DockerActionReview{Kind: kind, Image: image, Name: name, ID: uuid.NewString()}
	switch kind {
	case "build", "pull", "push":
		if !validDockerActionImage(image, kind) {
			if kind == "push" {
				return nil, errors.New("push requires an explicit registry and local image tag, such as ghcr.io/team/image:tag")
			}
			return nil, errors.New("enter an explicit image tag (repository:tag) or, for pull, a SHA-256 digest")
		}
		if kind == "pull" || kind == "push" {
			review.Registry = dockerRegistryForImage(image)
		}

		if kind == "build" {
			source, err := readDockerBuildSource(root, file)
			if err != nil {
				return nil, err
			}
			review.source = source
			review.source.data = nil
			review.Context, review.Dockerfile, review.DockerfileSHA256 = source.root, source.file, source.digest
		}
	case "volume", "network":
		if !dockerResourceName.MatchString(name) {
			return nil, errors.New("enter a Docker name using letters, digits, periods, underscores or hyphens")
		}
	default:
		return nil, errors.New("unknown Docker action")
	}
	run := dockerRunner(dockerCommand)
	var err error
	review.endpoint, err = run.endpoint(ctx)
	if err != nil {
		return nil, err
	}
	review.Daemon, err = run.daemonIdentity(ctx, review.endpoint)
	if err != nil {
		return nil, err
	}
	if kind == "build" || kind == "pull" || kind == "push" {
		review.PreviousImage, err = run.currentImageTag(ctx, review.endpoint, image)
		if err == nil && kind == "push" && review.PreviousImage == "" {
			return nil, errors.New("the selected registry tag is not available locally")
		}
	} else {
		err = run.checkCreateName(ctx, review.endpoint, kind, name)
	}
	if err != nil {
		return nil, err
	}
	if err := run.checkActionDaemon(ctx, review.endpoint, review.Daemon); err != nil {
		return nil, err
	}
	return &review, nil
}

func (run dockerRunner) checkActionDaemon(ctx context.Context, endpoint, daemon string) error {
	current, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		return err
	}
	if daemon == "" || current != daemon {
		return errors.New("Docker daemon changed; review the action again")
	}
	return nil
}

func (run dockerRunner) recheckDockerAction(ctx context.Context, review DockerActionReview) (string, error) {
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return "", err
	}
	if endpoint != review.endpoint {
		return "", errors.New("Docker context changed; review the action again")
	}
	if err := run.checkActionDaemon(ctx, endpoint, review.Daemon); err != nil {
		return "", err
	}
	switch review.Kind {
	case "build", "pull", "push":
		image, err := run.currentImageTag(ctx, endpoint, review.Image)
		if err != nil {
			return "", err
		}
		if image != review.PreviousImage {
			return "", errors.New("local image tag changed; review the action again")
		}
	case "volume", "network":
		if err := run.checkCreateName(ctx, endpoint, review.Kind, review.Name); err != nil {
			return "", err
		}
	default:
		return "", errors.New("unknown Docker action")
	}
	return endpoint, run.checkActionDaemon(ctx, endpoint, review.Daemon)
}

// Docker progress may include Dockerfile RUN output, credential-helper messages
// or arbitrary registry content. Discard stdout; retain bounded stderr solely
// for safe diagnostic classification, never expose the raw text.
func dockerBuildArguments(image, context string) []string {
	return []string{"build", "--file", "-", "--tag", image, "--", context}
}

func executeDockerAction(ctx context.Context, review DockerActionReview) error {
	run := dockerRunner(dockerCommand)
	endpoint, err := run.recheckDockerAction(ctx, review)
	if err != nil {
		return err
	}
	if err := run.checkActionDaemon(ctx, endpoint, review.Daemon); err != nil {
		return err
	}
	var dockerfile []byte
	var args []string
	switch review.Kind {
	case "build":
		dockerfile, err = review.recheckBuildSource()
		if err != nil {
			return err
		}
		// Use stdin for the reviewed Dockerfile bytes; never read a substituted
		// Dockerfile after review. The context remains a live local directory.
		args = dockerBuildArguments(review.Image, review.Context)
	case "pull", "push":
		args = []string{"image", review.Kind, "--", review.Image}
	case "volume":
		args = []string{"volume", "create", "--driver", "local", "--", review.Name}
	case "network":
		args = []string{"network", "create", "--driver", "bridge", "--", review.Name}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := newDockerCommand(ctx, append([]string{"--host", endpoint}, args...)...)
	if review.Kind == "build" {
		// ponytail: the classic Docker builder talks directly to --host. Do
		// not invoke an externally selected Buildx builder, which may be remote.
		// If the daemon drops classic build support, require a separately
		// reviewed local Buildx endpoint before enabling that path.
		cmd.Env = append(cmd.Env, "DOCKER_BUILDKIT=0")
		cmd.Stdin = bytes.NewReader(dockerfile)
	}
	cmd.Stdout = io.Discard
	var stderr dockerDiagnostics
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("Docker request interrupted; refresh inventory to check its outcome")
		}
		return dockerCommandFailure(err, stderr.buffer.String(), false)
	}
	return nil
}

func StartDockerActionOperation(review DockerActionReview) (operations.OperationState, error) {
	if !dockerActionActive.CompareAndSwap(false, true) {
		return operations.OperationState{}, errors.New("another Docker operation is active")
	}
	handle, err := projectOperations.Start(operations.StartOperation{Kind: "docker-" + review.Kind, Phase: "executing", ParentContext: getRootContext()})
	if err != nil {
		dockerActionActive.Store(false)
		return operations.OperationState{}, err
	}
	go func() {
		err := executeDockerAction(handle.Context(), review)
		dockerActionActive.Store(false)
		if err != nil {
			_ = handle.Finish(operationStatus(handle, err), "docker_action_failed", err.Error())
			return
		}
		_ = handle.Finish(operations.StatusSucceeded, "", "")
	}()
	return handle.Snapshot(), nil
}

// Volumes have only mutable names, not immutable removal IDs. Do not delete
// them here. Full image/network IDs are verified and removed without force.
func DockerResourceAction(ctx context.Context, object DockerObject, action string) error {
	if action != "remove" {
		return errors.New("unsupported Docker resource action")
	}
	return dockerRunner(dockerCommand).removeDockerResource(ctx, object)
}

func (run dockerRunner) removeDockerResource(ctx context.Context, object DockerObject) error {
	if !(object.Kind == "image" && composeImageID.MatchString(object.ID) || object.Kind == "network" && dockerFullID.MatchString(object.ID)) {
		return errors.New("resource removal requires a full immutable image or network ID")
	}
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return err
	}
	if err := run.checkActionDaemon(ctx, endpoint, object.Daemon); err != nil {
		return err
	}
	data, err := run(ctx, "--host", endpoint, object.Kind, "inspect", "--format", "{{.Id}}", "--", object.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(data)) != object.ID {
		return errors.New("Docker resource identity changed; refresh inventory")
	}
	if err := run.checkActionDaemon(ctx, endpoint, object.Daemon); err != nil {
		return err
	}
	args := []string{"--host", endpoint, object.Kind, "rm"}
	if object.Kind == "image" {
		args = append(args, "--no-prune")
	}
	_, err = run(ctx, append(args, "--", object.ID)...)
	return err
}
