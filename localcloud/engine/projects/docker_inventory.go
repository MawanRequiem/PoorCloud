package projects

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type DockerObject struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Status         string `json:"status"`
	Image          string `json:"image,omitempty"`
	Daemon         string `json:"daemon"`
	LinkedProjects int    `json:"linkedProjects"`
	Owned          bool   `json:"owned"`
}

type DockerLink struct {
	Daemon      string `json:"daemon"`
	ContainerID string `json:"containerID"`
	Name        string `json:"name"`
}

var dockerLinkMu sync.Mutex

func dockerLinkCount(object DockerObject) int {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	count := 0
	for _, p := range registry.projects {
		for _, link := range p.Config.DockerLinks {
			if link.Daemon == object.Daemon && link.ContainerID == object.ID {
				count++
				break
			}
		}
	}
	return count
}

func SetDockerLink(ctx context.Context, projectID string, object DockerObject, linked bool) error {
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) || object.Daemon == "" || len(object.Daemon) > 512 || len(object.Name) > 256 {
		return fmt.Errorf("invalid Docker link identity")
	}
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	token, err := AcquireProjectAdmission(projectID, "Docker link edit")
	if err != nil {
		return err
	}
	defer token.Release()
	if linked {
		if _, err := inspectDockerActionContainer(ctx, object); err != nil {
			return err
		}
	}
	return changeProject(projectID, func(p *Project) error {
		links := p.Config.DockerLinks
		index := slices.IndexFunc(links, func(link DockerLink) bool { return link.Daemon == object.Daemon && link.ContainerID == object.ID })
		if linked && index < 0 {
			if len(links) >= 32 {
				return fmt.Errorf("project already has 32 Docker links")
			}
			p.Config.DockerLinks = append(links, DockerLink{Daemon: object.Daemon, ContainerID: object.ID, Name: object.Name})
		} else if !linked && index >= 0 {
			p.Config.DockerLinks = slices.Delete(links, index, index+1)
		}
		return nil
	})
}

var dockerFullID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func localDockerEndpoint(endpoint string) bool {
	if strings.HasPrefix(endpoint, "unix:///") {
		return !strings.ContainsAny(endpoint, "\x00\r\n?#")
	}
	return strings.HasPrefix(strings.ToLower(endpoint), "npipe:////./pipe/") && !strings.ContainsAny(endpoint, "\x00\r\n?#")
}

var (
	errDockerOutputLimit  = errors.New("Docker response exceeds inventory limit")
	errComposeUnavailable = errors.New("Docker Compose is unavailable; install or repair the Compose v2 plugin")
)

type dockerOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (out *dockerOutput) Write(data []byte) (int, error) {
	if len(data) > 4<<20-out.buffer.Len() {
		out.overflow = true
		return 0, errDockerOutputLimit
	}
	return out.buffer.Write(data)
}

// Retain only enough stderr to classify common Docker failures. Never return it.
type dockerDiagnostics struct{ buffer bytes.Buffer }

func (out *dockerDiagnostics) Write(data []byte) (int, error) {
	out.buffer.Write(data[:min(len(data), 16<<10-out.buffer.Len())])
	return len(data), nil
}

func dockerCommandFailure(err error, stderr string, composeProbe bool) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("Docker CLI was not found on PATH; install Docker or add it to PATH")
	}
	if errors.Is(err, os.ErrPermission) {
		return errors.New("Docker access denied; check access to the Docker CLI and local daemon")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if composeProbe {
			return errComposeUnavailable
		}
		// ponytail: Docker CLI has no structured error codes. Classify known
		// messages only; unknown or localized failures get a generic diagnostic.
		message := strings.ToLower(stderr)
		switch {
		case strings.Contains(message, "permission denied"),
			strings.Contains(message, "access is denied"),
			strings.Contains(message, "access denied"),
			strings.Contains(message, "authorization denied"):
			return errors.New("Docker access denied; check permissions for the local Docker daemon")
		case strings.Contains(message, "cannot connect to the docker daemon"),
			strings.Contains(message, "failed to connect to the docker api"),
			strings.Contains(message, "error during connect"),
			strings.Contains(message, "is the docker daemon running"):
			return errors.New("Docker daemon is unreachable; start Docker or select a running local Docker context")
		}
	}
	return errors.New("Docker command failed; check the local Docker configuration")
}

type dockerRunner func(context.Context, ...string) ([]byte, error)

func newDockerCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "docker", args...)
	// Ignore provider credentials and DOCKER_HOST/CONTEXT overrides. Context
	// inspection and subsequent connection use the same explicit local host.
	// Windows Docker CLI uses ProgramFiles to discover system plugins.
	cmd.Env = []string{}
	for _, key := range []string{"PATH", "SystemRoot", "SYSTEMDRIVE", "ProgramFiles", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.WaitDelay = time.Second
	return cmd
}

func dockerCommand(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := newDockerCommand(ctx, args...)
	var out dockerOutput
	var stderr dockerDiagnostics
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if out.overflow {
			return nil, errDockerOutputLimit
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("Docker command interrupted: %w", ctx.Err())
		}
		composeProbe := len(args) >= 4 && args[0] == "--host" && args[2] == "compose" && args[3] == "version"
		return nil, dockerCommandFailure(err, stderr.buffer.String(), composeProbe)
	}
	return out.buffer.Bytes(), nil
}

func (run dockerRunner) endpoint(ctx context.Context) (string, error) {
	out, err := run(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return "", err
	}
	endpoint := strings.TrimSpace(string(out))
	if !localDockerEndpoint(endpoint) {
		return "", fmt.Errorf("select a local Unix socket or Windows named-pipe Docker context")
	}
	return endpoint, nil
}

func decodeDockerInventory(data []byte) ([]DockerObject, error) {
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(make([]byte, 4096), 64<<10)
	out := []DockerObject{}
	for scan.Scan() {
		var raw struct {
			ID         string
			Names      string
			Name       string
			Repository string
			Tag        string
			Status     string
			Image      string
			State      string
			Labels     string
		}
		if err := json.Unmarshal(scan.Bytes(), &raw); err != nil {
			return nil, err
		}
		name := raw.Names
		if name == "" {
			name = raw.Name
		}
		if name == "" && raw.Repository != "" {
			name = raw.Repository + ":" + raw.Tag
		}
		id := raw.ID
		if id == "" {
			id = raw.Name
		}
		if id == "" {
			return nil, fmt.Errorf("Docker object missing identity")
		}
		status := raw.Status
		if status == "" {
			status = raw.State
		}
		owned := slices.ContainsFunc(strings.Split(raw.Labels, ","), func(label string) bool { return strings.HasPrefix(label, "io.poorcloud.run=") })
		out = append(out, DockerObject{ID: id, Name: name, Status: status, Image: raw.Image, Owned: owned})
	}
	return out, scan.Err()
}

func decodeDockerStacks(data []byte) ([]DockerObject, error) {
	var rows []struct{ Name, Status string }
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	stacks := make([]DockerObject, 0, len(rows))
	for _, row := range rows {
		if row.Name == "" {
			return nil, fmt.Errorf("Compose stack missing identity")
		}
		stacks = append(stacks, DockerObject{ID: row.Name, Name: row.Name, Kind: "compose", Status: row.Status})
	}
	return stacks, nil
}

func (run dockerRunner) daemonIdentity(ctx context.Context, endpoint string) (string, error) {
	data, err := run(ctx, "--host", endpoint, "info", "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" || strings.ContainsAny(id, "\r\n") {
		return "", fmt.Errorf("Docker daemon did not report its identity")
	}
	return id, nil
}

// ReadDockerInfrastructure reports Compose availability alongside the same inventory snapshot.
// A missing or unusable Compose plugin does not hide engine resources.
func ReadDockerInfrastructure(ctx context.Context) (objects []DockerObject, composeAvailable bool, err error) {
	return dockerRunner(dockerCommand).inventory(ctx)
}

func (run dockerRunner) inventory(ctx context.Context) ([]DockerObject, bool, error) {
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return nil, false, err
	}
	daemon, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		return nil, false, err
	}
	var inventory []DockerObject
	for _, kind := range []string{"container", "image", "volume", "network"} {
		args := []string{"--host", endpoint, kind, "ls", "--format", "{{json .}}"}
		if kind == "container" {
			args = append(args, "--all", "--no-trunc")
		} else if kind == "image" || kind == "network" {
			args = append(args, "--no-trunc")
		}
		output, err := run(ctx, args...)
		if err != nil {
			return nil, false, err
		}
		objects, err := decodeDockerInventory(output)
		if err != nil {
			return nil, false, err
		}
		for i := range objects {
			objects[i].Kind = kind
			objects[i].Daemon = daemon
			if kind == "container" {
				objects[i].LinkedProjects = dockerLinkCount(objects[i])
			}
		}
		inventory = append(inventory, objects...)
	}
	_, err = run(ctx, "--host", endpoint, "compose", "version", "--short")
	composeAvailable := err == nil
	if composeAvailable {
		data, err := run(ctx, "--host", endpoint, "compose", "ls", "--all", "--format", "json")
		if err != nil {
			return nil, false, err
		}
		stacks, err := decodeDockerStacks(data)
		if err != nil {
			return nil, false, err
		}
		for i := range stacks {
			stacks[i].Daemon = daemon
		}
		inventory = append(inventory, stacks...)
	} else if !errors.Is(err, errComposeUnavailable) {
		return nil, false, err
	}
	current, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		return nil, false, err
	}
	if current != daemon {
		return nil, false, fmt.Errorf("Docker daemon changed; refresh inventory")
	}
	return inventory, composeAvailable, nil
}

func checkDockerDaemon(object DockerObject, current string) error {
	if object.Daemon == "" || object.Daemon != current {
		return fmt.Errorf("Docker daemon changed; refresh inventory")
	}
	return nil
}

func checkDockerActionTarget(object DockerObject, action string) error {
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) || action != "start" && action != "stop" && action != "cleanup" {
		return fmt.Errorf("invalid container identity or action")
	}
	if dockerLinkCount(object) != 0 {
		return fmt.Errorf("container is linked to projects; unlink before changing its lifecycle")
	}
	return nil
}

// Start and stop never delete a resource. Cleanup is limited to abandoned
// PoorCloud runs with matching ownership receipts.
func DockerContainerAction(ctx context.Context, object DockerObject, action string) error {
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	if err := checkDockerActionTarget(object, action); err != nil {
		return err
	}
	if action == "cleanup" {
		return cleanupAbandonedDockerRun(ctx, object)
	}
	endpoint, err := inspectDockerActionContainer(ctx, object)
	if err != nil {
		return err
	}
	_, err = dockerCommand(ctx, "--host", endpoint, "container", action, object.ID)
	return err
}

func inspectDockerActionContainer(ctx context.Context, object DockerObject) (string, error) {
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) {
		return "", fmt.Errorf("invalid container identity")
	}
	run := dockerRunner(dockerCommand)
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return "", err
	}
	daemon, err := run.daemonIdentity(ctx, endpoint)
	if err != nil {
		return "", err
	}
	if err := checkDockerDaemon(object, daemon); err != nil {
		return "", err
	}
	current, err := dockerCommand(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.Id}}|{{index .Config.Labels \"io.poorcloud.run\"}}", object.ID)
	if err != nil {
		return "", err
	}
	id, owner, _ := strings.Cut(strings.TrimSpace(string(current)), "|")
	if id != object.ID {
		return "", fmt.Errorf("container identity changed; refresh inventory")
	}
	if owner != "" && owner != "<no value>" {
		return "", fmt.Errorf("PoorCloud owned container; stop the owning project or reconcile its receipt")
	}
	return endpoint, nil
}
