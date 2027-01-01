package projects

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type DockerObject struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Kind             string   `json:"kind"`
	Status           string   `json:"status"`
	Image            string   `json:"image,omitempty"`
	Daemon           string   `json:"daemon"`
	LinkedProjects   int      `json:"linkedProjects"`
	LinkedProjectIDs []string `json:"linkedProjectIDs,omitempty"`
	MemberIDs        []string `json:"memberIDs,omitempty"`
	Owned            bool     `json:"owned"`
}

type DockerLink struct {
	Daemon           string `json:"daemon"`
	ContainerID      string `json:"containerID"`
	Name             string `json:"name"`
	StartWithProject bool   `json:"startWithProject,omitempty"`
}

type DockerContainerPort struct {
	ContainerPort string `json:"containerPort"`
	HostIP        string `json:"hostIP"`
	HostPort      string `json:"hostPort"`
}

type DockerContainerMount struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly"`
}

type DockerContainerDetails struct {
	Logs                  string                 `json:"logs"`
	LogsTruncated         bool                   `json:"logsTruncated"`
	LogsUnavailable       bool                   `json:"logsUnavailable"`
	StatsAvailable        bool                   `json:"statsAvailable"`
	CPUPercent            float64                `json:"cpuPercent"`
	MemoryUsageBytes      uint64                 `json:"memoryUsageBytes"`
	MemoryLimitBytes      uint64                 `json:"memoryLimitBytes"`
	ConfiguredMemoryBytes int64                  `json:"configuredMemoryBytes"`
	ConfiguredNanoCPUs    int64                  `json:"configuredNanoCPUs"`
	ConfiguredCPUQuota    int64                  `json:"configuredCPUQuota"`
	ConfiguredCPUPeriod   int64                  `json:"configuredCPUPeriod"`
	Ports                 []DockerContainerPort  `json:"ports"`
	Mounts                []DockerContainerMount `json:"mounts"`
}

// Request only selected fields; never retrieve or expose the container environment.
const containerDetailsFormat = `{{$owned := false}}{{range $key, $value := .Config.Labels}}{{if eq $key "io.poorcloud.run"}}{{$owned = true}}{{end}}{{end}}{"id":{{json .Id}},"owned":{{$owned}},"running":{{json .State.Running}},"memory":{{json .HostConfig.Memory}},"nanoCPUs":{{json .HostConfig.NanoCpus}},"cpuQuota":{{json .HostConfig.CpuQuota}},"cpuPeriod":{{json .HostConfig.CpuPeriod}},"ports":{{json .NetworkSettings.Ports}},"mounts":{{json .Mounts}}}`

// ReadDockerContainerDetails never changes Docker resources or stores their logs.
func ReadDockerContainerDetails(ctx context.Context, object DockerObject) (DockerContainerDetails, error) {
	return dockerRunner(dockerCommand).containerDetails(ctx, object, readExternalDockerLogs)
}

func (run dockerRunner) containerDetails(ctx context.Context, object DockerObject, logs func(context.Context, string, string) (string, bool, error)) (DockerContainerDetails, error) {
	var detail DockerContainerDetails
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) {
		return detail, fmt.Errorf("invalid container identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	endpoint, err := run.endpoint(ctx)
	if err != nil {
		return detail, err
	}
	checkDaemon := func() error {
		id, err := run.daemonIdentity(ctx, endpoint)
		if err != nil {
			return err
		}
		return checkDockerDaemon(object, id)
	}
	if err := checkDaemon(); err != nil {
		return detail, err
	}
	data, err := run(ctx, "--host", endpoint, "container", "inspect", "--format", containerDetailsFormat, object.ID)
	if err != nil {
		return detail, err
	}
	var raw struct {
		ID                                    string
		Owned, Running                        bool
		Memory, NanoCPUs, CPUQuota, CPUPeriod int64
		Ports                                 map[string][]struct{ HostIP, HostPort string }
		Mounts                                []struct {
			Type, Source, Destination string
			RW                        bool
		}
	}
	if json.Unmarshal(data, &raw) != nil || raw.ID != object.ID {
		return detail, fmt.Errorf("container identity changed or details unavailable; refresh inventory")
	}
	if raw.Owned {
		return detail, fmt.Errorf("PoorCloud owned container; use the owning project's redacted logs")
	}
	detail.ConfiguredMemoryBytes, detail.ConfiguredNanoCPUs = raw.Memory, raw.NanoCPUs
	detail.ConfiguredCPUQuota, detail.ConfiguredCPUPeriod = raw.CPUQuota, raw.CPUPeriod
	detail.Ports = []DockerContainerPort{}
	for port, bindings := range raw.Ports {
		if len(bindings) == 0 {
			detail.Ports = append(detail.Ports, DockerContainerPort{ContainerPort: port})
		}
		for _, binding := range bindings {
			detail.Ports = append(detail.Ports, DockerContainerPort{port, binding.HostIP, binding.HostPort})
		}
	}
	slices.SortFunc(detail.Ports, func(a, b DockerContainerPort) int {
		if c := strings.Compare(a.ContainerPort, b.ContainerPort); c != 0 {
			return c
		}
		if c := strings.Compare(a.HostIP, b.HostIP); c != 0 {
			return c
		}
		return strings.Compare(a.HostPort, b.HostPort)
	})
	detail.Mounts = make([]DockerContainerMount, 0, len(raw.Mounts))
	for _, mount := range raw.Mounts {
		detail.Mounts = append(detail.Mounts, DockerContainerMount{mount.Type, mount.Source, mount.Destination, !mount.RW})
	}
	if raw.Running {
		data, err := run(ctx, "--host", endpoint, "stats", "--no-stream", "--no-trunc", "--format", "{{json .}}", object.ID)
		if err == nil {
			detail.MemoryUsageBytes, detail.MemoryLimitBytes, detail.CPUPercent, detail.StatsAvailable = parseDockerStats(data, object.ID)
		}
	}
	if err := checkDaemon(); err != nil {
		return DockerContainerDetails{}, err
	}
	if text, truncated, err := logs(ctx, endpoint, object.ID); err != nil {
		detail.LogsUnavailable = true
	} else {
		detail.Logs, detail.LogsTruncated = text, truncated
	}
	if err := checkDaemon(); err != nil {
		return DockerContainerDetails{}, err
	}
	return detail, nil
}

func parseDockerStats(data []byte, id string) (usage, limit uint64, cpu float64, ok bool) {
	var sample struct{ ID, CPUPerc, MemUsage string }
	if json.Unmarshal(data, &sample) != nil || sample.ID != id {
		return
	}
	cpuText, percent := strings.CutSuffix(sample.CPUPerc, "%")
	cpu, err := strconv.ParseFloat(cpuText, 64)
	if !percent || err != nil || cpu < 0 || math.IsNaN(cpu) || math.IsInf(cpu, 0) {
		return 0, 0, 0, false
	}
	used, maximum, found := strings.Cut(sample.MemUsage, "/")
	if !found {
		return 0, 0, 0, false
	}
	usage, ok = parseDockerMemoryBytes(used)
	if !ok {
		return 0, 0, 0, false
	}
	limit, ok = parseDockerMemoryBytes(maximum)
	if !ok {
		return 0, 0, 0, false
	}
	return usage, limit, cpu, true
}

func parseDockerMemoryBytes(text string) (uint64, bool) {
	text = strings.TrimSpace(text)
	for power, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"} {
		value, matched := strings.CutSuffix(text, unit)
		if !matched {
			continue
		}
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			continue
		}
		bytes := math.Ldexp(n, 10*power)
		if math.IsNaN(bytes) || bytes < 0 || bytes >= math.MaxUint64 {
			return 0, false
		}
		return uint64(bytes), true
	}
	return 0, false
}

const dockerLogLimit = 64 << 10

type externalDockerLog struct {
	buffer    bytes.Buffer
	truncated bool
}

func (out *externalDockerLog) Write(data []byte) (int, error) {
	n := min(len(data), dockerLogLimit-out.buffer.Len())
	out.buffer.Write(data[:n])
	out.truncated = out.truncated || n < len(data)
	return len(data), nil
}

func readExternalDockerLogs(ctx context.Context, endpoint, id string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := newDockerCommand(ctx, "--host", endpoint, "container", "logs", "--tail", "200", id)
	var out externalDockerLog
	// Docker sends container stdout and stderr to separate CLI streams. Using
	// the same writer serializes both streams, without exposing CLI diagnostics on failure.
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", false, fmt.Errorf("Docker logs unavailable")
	}
	return strings.ToValidUTF8(out.buffer.String(), ""), out.truncated, nil
}

var dockerLinkMu sync.Mutex

func dockerLinkUsage(object DockerObject) (count int, reserved bool) {
	return dockerLinkUsageWithIDs(object, nil)
}

func dockerLinkUsageWithIDs(object DockerObject, projectIDs *[]string) (count int, reserved bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	for projectID, p := range registry.projects {
		for _, link := range p.Config.DockerLinks {
			if link.Daemon == object.Daemon && link.ContainerID == object.ID {
				count++
				reserved = reserved || link.StartWithProject
				if projectIDs != nil {
					*projectIDs = append(*projectIDs, projectID)
				}
				break
			}
		}
	}
	if projectIDs != nil {
		slices.Sort(*projectIDs)
	}
	return count, reserved
}

func dockerLinkCount(object DockerObject) int {
	count, _ := dockerLinkUsage(object)
	return count
}

func SetDockerLink(ctx context.Context, projectID string, object DockerObject, linked bool) error {
	return dockerRunner(dockerCommand).setDockerLink(ctx, projectID, object, linked)
}

func (run dockerRunner) setDockerLink(ctx context.Context, projectID string, object DockerObject, linked bool) error {
	if object.Kind == "compose" && linked {
		return run.linkComposeMembers(ctx, projectID, object, false)
	}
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
		if _, err := run.inspectDockerActionContainer(ctx, object); err != nil {
			return err
		}
	}
	_, reserved := dockerLinkUsage(object)
	return changeProject(projectID, func(p *Project) error {
		links := p.Config.DockerLinks
		index := slices.IndexFunc(links, func(link DockerLink) bool {
			return link.Daemon == object.Daemon && link.ContainerID == object.ID
		})
		if linked && reserved && index < 0 {
			return fmt.Errorf("startup policy must be disabled before sharing Docker link")
		}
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

func SetDockerLinkStartup(ctx context.Context, projectID string, object DockerObject, enabled bool) error {
	return dockerRunner(dockerCommand).setDockerLinkStartup(ctx, projectID, object, enabled)
}

func (run dockerRunner) setDockerLinkStartup(ctx context.Context, projectID string, object DockerObject, enabled bool) error {
	if object.Kind == "compose" && enabled {
		return run.linkComposeMembers(ctx, projectID, object, true)
	}
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) || object.Daemon == "" || len(object.Daemon) > 512 || len(object.Name) > 256 {
		return fmt.Errorf("invalid Docker link identity")
	}
	dockerLinkMu.Lock()
	defer dockerLinkMu.Unlock()
	token, err := AcquireProjectAdmission(projectID, "Docker link startup policy")
	if err != nil {
		return err
	}
	defer token.Release()
	if enabled {
		if dockerLinkCount(object) != 1 {
			return fmt.Errorf("startup requires dedicated Docker link")
		}
		if _, err := run.inspectDockerActionContainer(ctx, object); err != nil {
			return err
		}
	}
	return changeProject(projectID, func(p *Project) error {
		for i := range p.Config.DockerLinks {
			link := &p.Config.DockerLinks[i]
			if link.Daemon == object.Daemon && link.ContainerID == object.ID {
				link.StartWithProject = enabled
				return nil
			}
		}
		return fmt.Errorf("Docker link not found in project")
	})
}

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
	if errors.Is(err, exec.ErrDot) {
		return errors.New("Docker CLI requires an absolute directory on PATH")
	}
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
	cmd := hostToolCommand(ctx, "docker", args...)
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
	return run.inventoryWithComposeReceipt(ctx, verifyDockerComposeReceipt)
}

func (run dockerRunner) inventoryWithComposeReceipt(ctx context.Context, receipt func(daemon, endpoint, id, runID string) error) ([]DockerObject, bool, error) {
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
				objects[i].LinkedProjects, _ = dockerLinkUsageWithIDs(objects[i], &objects[i].LinkedProjectIDs)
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
			ids, discoveryErr := discoverDockerComposeMembers(ctx, stacks[i], daemon, run, receipt)
			stacks[i].MemberIDs = ids
			stacks[i].Owned = discoveryErr == nil && len(ids) > 0
			if len(ids) > 0 {
				stacks[i].LinkedProjectIDs = linkedDockerComposeProjectIDs(daemon, ids)
				stacks[i].LinkedProjects = len(stacks[i].LinkedProjectIDs)
			}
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

func linkedDockerComposeProjectIDs(daemon string, ids []string) []string {
	registry.mu.RLock()
	var projectIDs []string
	for projectID, project := range registry.projects {
		for _, link := range project.Config.DockerLinks {
			if link.Daemon == daemon {
				if _, found := slices.BinarySearch(ids, link.ContainerID); found {
					projectIDs = append(projectIDs, projectID)
					break
				}
			}
		}
	}
	registry.mu.RUnlock()
	slices.Sort(projectIDs)
	return projectIDs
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
	endpoint, err := dockerRunner(dockerCommand).inspectDockerActionContainer(ctx, object)
	if err != nil {
		return err
	}
	_, err = dockerCommand(ctx, "--host", endpoint, "container", action, object.ID)
	return err
}

func (run dockerRunner) inspectDockerActionContainer(ctx context.Context, object DockerObject) (string, error) {
	if object.Kind != "container" || !dockerFullID.MatchString(object.ID) {
		return "", fmt.Errorf("invalid container identity")
	}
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
	current, err := run(ctx, "--host", endpoint, "container", "inspect", "--format", "{{.Id}}|{{index .Config.Labels \"io.poorcloud.run\"}}", object.ID)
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
