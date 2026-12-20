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
	"strings"
	"time"
)

type DockerObject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Image  string `json:"image,omitempty"`
}

var dockerFullID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func localDockerEndpoint(endpoint string) bool {
	if strings.HasPrefix(endpoint, "unix:///") {
		return !strings.ContainsAny(endpoint, "\x00\r\n?#")
	}
	return strings.HasPrefix(strings.ToLower(endpoint), "npipe:////./pipe/") && !strings.ContainsAny(endpoint, "\x00\r\n?#")
}

func dockerCommand(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	// Ignore provider credentials and DOCKER_HOST/CONTEXT overrides. Context
	// inspection and subsequent connection use the same explicit local host.
	for _, key := range []string{"PATH", "SystemRoot", "SYSTEMDRIVE", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Docker command unavailable: %w", err)
	}
	if len(out) > 4<<20 {
		return nil, fmt.Errorf("Docker response exceeds inventory limit")
	}
	return out, nil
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

func ListDockerInfrastructure(ctx context.Context) ([]DockerObject, error) {
	endpoint, err := dockerEndpoint(ctx)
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
		}
		inventory = append(inventory, objects...)
	}
	return inventory, nil
}

// Explicit start/stop never deletes a resource. External and shared resources
// are not automatically changed by project lifecycle or cleanup.
func DockerContainerAction(ctx context.Context, id, action string) error {
	if !dockerFullID.MatchString(id) || action != "start" && action != "stop" {
		return fmt.Errorf("invalid container identity or action")
	}
	endpoint, err := dockerEndpoint(ctx)
	if err != nil {
		return err
	}
	current, err := dockerCommand(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.Id}}", id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(current)) != id {
		return fmt.Errorf("container identity changed; refresh inventory")
	}
	_, err = dockerCommand(ctx, "--host", endpoint, "container", action, id)
	return err
}
