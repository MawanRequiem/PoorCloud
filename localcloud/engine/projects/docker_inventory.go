package projects

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

type dockerOutput struct{ buffer bytes.Buffer }

func (out *dockerOutput) Write(data []byte) (int, error) {
	if len(data) > 4<<20-out.buffer.Len() {
		return 0, fmt.Errorf("Docker response exceeds inventory limit")
	}
	return out.buffer.Write(data)
}

func dockerCommand(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	// Ignore provider credentials and DOCKER_HOST/CONTEXT overrides. Context
	// inspection and subsequent connection use the same explicit local host.
	cmd.Env = []string{}
	for _, key := range []string{"PATH", "SystemRoot", "SYSTEMDRIVE", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	var out dockerOutput
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("Docker command unavailable: %w", err)
	}
	return out.buffer.Bytes(), nil
}

func dockerEndpoint(ctx context.Context) (string, error) {
	out, err := dockerCommand(ctx, "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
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
		out = append(out, DockerObject{ID: id, Name: name, Status: status, Image: raw.Image})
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

func dockerDaemonIdentity(ctx context.Context, endpoint string) (string, error) {
	data, err := dockerCommand(ctx, "--host", endpoint, "info", "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" || strings.ContainsAny(id, "\r\n") {
		return "", fmt.Errorf("Docker daemon did not report its identity")
	}
	return id, nil
}

func ListDockerInfrastructure(ctx context.Context) ([]DockerObject, error) {
	endpoint, err := dockerEndpoint(ctx)
	if err != nil {
		return nil, err
	}
	daemon, err := dockerDaemonIdentity(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	var inventory []DockerObject
	for _, kind := range []string{"container", "image", "volume", "network"} {
		args := []string{"--host", endpoint, kind, "ls", "--format", "{{json .}}"}
		if kind == "container" {
			args = append(args, "--all", "--no-trunc")
		} else if kind == "image" || kind == "network" {
			args = append(args, "--no-trunc")
		}
		output, err := dockerCommand(ctx, args...)
		if err != nil {
			return nil, err
		}
		objects, err := decodeDockerInventory(output)
		if err != nil {
			return nil, err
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
	if _, err := dockerCommand(ctx, "--host", endpoint, "compose", "version", "--short"); err == nil {
		data, err := dockerCommand(ctx, "--host", endpoint, "compose", "ls", "--all", "--format", "json")
		if err != nil {
			return nil, err
		}
		stacks, err := decodeDockerStacks(data)
		if err != nil {
			return nil, err
		}
		for i := range stacks {
			stacks[i].Daemon = daemon
		}
		inventory = append(inventory, stacks...)
	}
	current, err := dockerDaemonIdentity(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if current != daemon {
		return nil, fmt.Errorf("Docker daemon changed; refresh inventory")
	}
	return inventory, nil
}

func checkDockerDaemon(object DockerObject, current string) error {
	if object.Daemon == "" || object.Daemon != current {
		return fmt.Errorf("Docker daemon changed; refresh inventory")
	}
	return nil
}

func checkDockerActionTarget(object DockerObject, action string) error {
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) || action != "start" && action != "stop" {
		return fmt.Errorf("invalid container identity or action")
	}
	if dockerLinkCount(object) != 0 {
		return fmt.Errorf("container is linked to projects; unlink before changing its lifecycle")
	}
	return nil
}

// Explicit start/stop never deletes a resource. External and shared resources
// are not automatically changed by project lifecycle or cleanup.
func DockerContainerAction(ctx context.Context, object DockerObject, action string) error {
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	if err := checkDockerActionTarget(object, action); err != nil {
		return err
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
	endpoint, err := dockerEndpoint(ctx)
	if err != nil {
		return "", err
	}
	daemon, err := dockerDaemonIdentity(ctx, endpoint)
	if err != nil {
		return "", err
	}
	if err := checkDockerDaemon(object, daemon); err != nil {
		return "", err
	}
	current, err := dockerCommand(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.Id}}", object.ID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(current)) != object.ID {
		return "", fmt.Errorf("container identity changed; refresh inventory")
	}
	return endpoint, nil
}
