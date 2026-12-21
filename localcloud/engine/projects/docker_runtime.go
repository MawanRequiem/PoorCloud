package projects

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"localcloud/engine/core"
	"localcloud/engine/process"
)

// A receipt is written before create. A daemon or ownership mismatch leaves
// the receipt intact, so an uncertain cleanup is never mistaken for a stop.
type dockerRun struct {
	Endpoint, Daemon, Name, ID, ProjectID, ServiceID, RunID, Fingerprint string
	path                                                                 string
}

func (d *dockerRun) labels() map[string]string {
	return map[string]string{"io.poorcloud.project": d.ProjectID, "io.poorcloud.service": d.ServiceID, "io.poorcloud.run": d.RunID, "io.poorcloud.fingerprint": d.Fingerprint}
}

func (d *dockerRun) save() error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return atomicWriteFile(d.path, data)
}

// Cleanup is explicit. Neither inventory nor startup adopts or removes orphans.
func cleanupAbandonedDockerRun(ctx context.Context, object DockerObject) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cli := dockerRunner(dockerCommand)
	endpoint, err := cli.endpoint(ctx)
	if err != nil {
		return err
	}
	daemon, err := cli.daemonIdentity(ctx, endpoint)
	if err != nil {
		return err
	}
	if err := checkDockerDaemon(object, daemon); err != nil {
		return err
	}
	data, err := cli(ctx, "--host", endpoint, "container", "inspect", "--format", `{{index .Config.Labels "io.poorcloud.run"}}`, object.ID)
	if err != nil {
		return err
	}
	runID := strings.TrimSpace(string(data))
	suffix, prefixed := strings.CutPrefix(runID, "svc_")
	id, err := uuid.Parse(suffix)
	if !prefixed || err != nil || id.String() != suffix {
		return fmt.Errorf("container does not have a PoorCloud run identity")
	}
	storage, err := core.GetStorageDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(storage, "docker-runs")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("cannot open Docker receipts: %w", err)
	}
	defer root.Close()
	receipt := runID + ".json"
	info, err := root.Lstat(receipt)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("no regular Docker receipt for this container")
	}
	file, err := root.Open(receipt)
	if err != nil {
		return err
	}
	data, err = io.ReadAll(io.LimitReader(file, 4097))
	file.Close()
	var d dockerRun
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &d) != nil || d.RunID != runID ||
		d.Endpoint != endpoint || d.Daemon != daemon || d.Name != "poorcloud-"+suffix ||
		d.ProjectID == "" || d.ServiceID == "" || !dockerFullID.MatchString(d.Fingerprint) || (d.ID != "" && d.ID != object.ID) {
		return fmt.Errorf("Docker receipt does not match the selected container")
	}
	token, err := AcquireProjectAdmission(d.ProjectID, "Docker receipt cleanup")
	if err != nil {
		return err
	}
	defer token.Release()
	registry.mu.RLock()
	project := registry.projects[d.ProjectID]
	var run *managedService
	if project != nil {
		run = project.serviceRuns[d.ServiceID]
	}
	owned := run != nil && run.runID == runID && run.docker != nil
	registry.mu.RUnlock()
	if owned {
		return fmt.Errorf("Docker container still belongs to an active project run; stop it from the project")
	}
	d.ID, d.path = object.ID, filepath.Join(dir, receipt)
	return d.stop(ctx)
}

type dockerInspectedMount struct {
	Type, Name, Source, Destination, Driver, Propagation string
	RW                                                   bool
}

type dockerRunInspection struct {
	ID     string `json:"Id"`
	Image  string
	Name   string
	Path   string
	Args   []string
	Config struct{ Labels map[string]string }
	Mounts []dockerInspectedMount
	State  struct {
		Running   bool
		OOMKilled bool
	}
	HostConfig struct {
		Memory, NanoCpus, PidsLimit int64
		Privileged                  bool
		NetworkMode                 string
		RestartPolicy               struct{ Name string }
		PortBindings                map[string][]struct{ HostIP, HostPort string }
		Binds                       []string
		Mounts                      []struct {
			Type, Source, Target string
			ReadOnly             bool
			BindOptions          map[string]json.RawMessage
		}
	}
}

func (d *dockerRun) inspect(ctx context.Context) (dockerRunInspection, error) {
	var state dockerRunInspection
	cli := dockerRunner(dockerCommand)
	daemon, err := cli.daemonIdentity(ctx, d.Endpoint)
	if err != nil {
		return state, err
	}
	if daemon != d.Daemon {
		return state, fmt.Errorf("Docker daemon changed; owned resource not modified")
	}
	target := d.ID
	if target == "" {
		target = d.Name
	}
	data, err := cli(ctx, "--host", d.Endpoint, "container", "inspect", target)
	if err != nil {
		return state, err
	}
	var rows []dockerRunInspection
	if json.Unmarshal(data, &rows) != nil || len(rows) != 1 {
		return state, fmt.Errorf("invalid Docker container inspection")
	}
	state = rows[0]
	if !dockerFullID.MatchString(state.ID) || d.ID != "" && state.ID != d.ID || state.Name != "/"+d.Name {
		return state, fmt.Errorf("Docker container identity changed; resource not modified")
	}
	for key, value := range d.labels() {
		if state.Config.Labels[key] != value {
			return state, fmt.Errorf("Docker container ownership changed; resource not modified")
		}
	}
	return state, nil
}

func verifyDockerRun(state dockerRunInspection, prepared dockerPrepared, cfg ServiceConfig) error {
	ports := state.HostConfig.PortBindings
	bindings := ports[strconv.Itoa(cfg.Docker.DeclaredContainerPort)+"/tcp"]
	expected := append(slices.Clone(prepared.Entrypoint), prepared.Command...)
	if state.Image != prepared.Image || len(expected) == 0 || state.Path != expected[0] || !slices.Equal(state.Args, expected[1:]) ||
		state.HostConfig.Privileged || (state.HostConfig.NetworkMode != "bridge" && state.HostConfig.NetworkMode != "default") ||
		state.HostConfig.RestartPolicy.Name != "no" || state.HostConfig.Memory != cfg.MemoryMB*1024*1024 ||
		state.HostConfig.NanoCpus != int64(cfg.CPUCores*1e9) || state.HostConfig.PidsLimit != 256 ||
		len(ports) != 1 || len(bindings) != 1 || bindings[0].HostIP != "127.0.0.1" || bindings[0].HostPort != strconv.Itoa(cfg.Port) {
		return fmt.Errorf("Docker inspection does not match reviewed image, command, limits or loopback port")
	}
	if len(state.Mounts) != len(prepared.Volumes)+len(prepared.BindMounts) || len(state.HostConfig.Binds) != 0 {
		return fmt.Errorf("Docker inspection contains unexpected mounts")
	}
	for _, mount := range prepared.Volumes {
		if !slices.ContainsFunc(state.Mounts, func(actual dockerInspectedMount) bool {
			return actual.Type == "volume" && actual.Driver == "local" && actual.Name == mount.Source && actual.Destination == mount.Target && actual.RW == !mount.ReadOnly
		}) {
			return fmt.Errorf("Docker inspection does not match reviewed volume mount")
		}
	}
	bindCount := 0
	for _, actual := range state.HostConfig.Mounts {
		if actual.Type != "bind" {
			continue
		}
		bindCount++
		if len(actual.BindOptions) != 1 || string(actual.BindOptions["NonRecursive"]) != "true" ||
			!slices.ContainsFunc(prepared.BindMounts, func(m DockerBindMount) bool {
				return actual.Target == m.Target && actual.Source == m.Source && actual.ReadOnly == m.ReadOnly
			}) {
			return fmt.Errorf("Docker inspection does not match non-recursive reviewed bind request")
		}
	}
	if bindCount != len(prepared.BindMounts) {
		return fmt.Errorf("Docker inspection is missing reviewed bind requests")
	}
	for _, mount := range prepared.BindMounts {
		if !slices.ContainsFunc(state.Mounts, func(actual dockerInspectedMount) bool {
			return actual.Type == "bind" && actual.Source == mount.Source && actual.Destination == mount.Target && actual.RW == !mount.ReadOnly && actual.Propagation == "rprivate"
		}) {
			return fmt.Errorf("Docker inspection does not match reviewed bind source, target or access mode; check daemon filesystem sharing")
		}
	}
	return nil
}

func (d *dockerRun) stop(ctx context.Context) error {
	state, err := d.inspect(ctx)
	if err == nil && state.State.Running {
		_, _ = dockerCommand(ctx, "--host", d.Endpoint, "container", "stop", "--time=2", state.ID)
		state, err = d.inspect(ctx)
	}
	if err == nil {
		_, err = dockerCommand(ctx, "--host", d.Endpoint, "container", "rm", "--force", state.ID)
	}
	if err != nil {
		// Failed inspection is not proof of absence. Query the same daemon for
		// the exact ID (even after rename), or the reserved name before create returns.
		cli := dockerRunner(dockerCommand)
		if daemon, probeErr := cli.daemonIdentity(ctx, d.Endpoint); probeErr != nil || daemon != d.Daemon {
			return err
		}
		filter := "name=^/" + d.Name + "$"
		if d.ID != "" {
			filter = "id=" + d.ID
		}
		data, probeErr := cli(ctx, "--host", d.Endpoint, "container", "ls", "--all", "--quiet", "--no-trunc", "--filter", filter)
		if probeErr != nil || len(bytes.TrimSpace(data)) != 0 {
			return err
		}
		if daemon, probeErr := cli.daemonIdentity(ctx, d.Endpoint); probeErr != nil || daemon != d.Daemon {
			return err
		}
	}
	if err := os.Remove(d.path); !os.IsNotExist(err) {
		return err
	}
	return nil
}

func dockerRunArgs(d *dockerRun, cfg ServiceConfig, prepared dockerPrepared, envFile string) []string {
	args := []string{"--host", d.Endpoint, "container", "create", "--pull=never", "--name", d.Name, "--network=bridge", "--restart=no", "--pids-limit=256", "--memory", strconv.FormatInt(cfg.MemoryMB*1024*1024, 10), "--cpus", strconv.FormatFloat(cfg.CPUCores, 'f', 9, 64), "--cap-drop=ALL", "--security-opt=no-new-privileges", "--publish", fmt.Sprintf("127.0.0.1:%d:%d/tcp", cfg.Port, cfg.Docker.DeclaredContainerPort), "--env-file", envFile}
	for key, value := range d.labels() {
		args = append(args, "--label", key+"="+value)
	}
	for _, mount := range prepared.Volumes {
		spec := "type=volume,source=" + mount.Source + ",target=" + mount.Target
		if mount.ReadOnly {
			spec += ",readonly"
		}
		args = append(args, "--mount", spec)
	}
	for _, mount := range prepared.BindMounts {
		spec := "type=bind,source=" + mount.Source + ",target=" + mount.Target + ",bind-recursive=disabled"
		if mount.ReadOnly {
			spec += ",readonly"
		}
		args = append(args, "--mount", spec)
	}
	argv := append(slices.Clone(prepared.Entrypoint), prepared.Command...)
	if len(argv) > 0 {
		args = append(args, "--entrypoint", argv[0], "--", prepared.Image)
		args = append(args, argv[1:]...)
	}
	return args
}

func ownedDockerVolumeName(projectID string, paths []string, source string) string {
	hash := sha256.Sum256([]byte(projectID + "\x00" + strings.Join(paths, "\x00") + "\x00" + source))
	return fmt.Sprintf("poorcloud-volume-%x", hash[:])
}

// Each Compose volume gets a stable project-local name. Only matching local
// volumes may be reused; stop and project removal never remove them.
func (run dockerRunner) prepareOwnedVolumes(ctx context.Context, d *dockerRun, volumes []DockerVolumeMount, paths []string) error {
	for i := range volumes {
		mount := &volumes[i]
		name := ownedDockerVolumeName(d.ProjectID, paths, mount.Source)
		labels := map[string]string{"io.poorcloud.project": d.ProjectID, "io.poorcloud.volume": name}
		daemon, err := run.daemonIdentity(ctx, d.Endpoint)
		if err != nil || daemon != d.Daemon {
			return fmt.Errorf("Docker daemon changed before volume preparation")
		}
		out, err := run(ctx, "--host", d.Endpoint, "volume", "ls", "--quiet", "--filter", "name=^"+name+"$")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(out)) == "" {
			args := []string{"--host", d.Endpoint, "volume", "create", "--driver", "local"}
			for key, value := range labels {
				args = append(args, "--label", key+"="+value)
			}
			if _, err := run(ctx, append(args, "--", name)...); err != nil {
				return err
			}
		}
		data, err := run(ctx, "--host", d.Endpoint, "volume", "inspect", "--", name)
		if err != nil {
			return err
		}
		var found []struct {
			Name, Driver, Scope string
			Labels, Options     map[string]string
		}
		if json.Unmarshal(data, &found) != nil || len(found) != 1 || found[0].Name != name || found[0].Driver != "local" || found[0].Scope != "local" || len(found[0].Options) != 0 || found[0].Labels["io.poorcloud.project"] != d.ProjectID || found[0].Labels["io.poorcloud.volume"] != name {
			return fmt.Errorf("Docker volume ownership or driver mismatch; resource not modified")
		}
		mount.Source = name
	}
	return nil
}

func startDockerRun(ctx context.Context, projectID string, run *managedService, config ProjectConfig, endpoint ServiceEndpointResolution) (*dockerRun, error) {
	cfg := run.config
	prepared, err := prepareDockerService(ctx, cfg, config)
	if err != nil {
		return nil, err
	}
	if len(prepared.BindMounts) != 0 && cfg.Docker.ReviewFingerprint == "" {
		return nil, fmt.Errorf("Docker bind mounts require a saved explicit review before starting")
	}
	if cfg.Docker.ReviewFingerprint != "" && prepared.Fingerprint != cfg.Docker.ReviewFingerprint {
		return nil, fmt.Errorf("Docker service changed since review; review it again before starting")
	}
	// Service environment wins over public Compose values; engine-owned keys last.
	env := maps.Clone(prepared.Environment)
	if env == nil {
		env = make(map[string]string)
	}
	// Docker CLI env files are plaintext and can survive abrupt termination.
	// Do not resolve vault values into a filesystem-backed launch path.
	if len(cfg.SecretRefs) != 0 {
		return nil, fmt.Errorf("Docker hosting with vault references requires a direct Engine API launch")
	}
	values, _, err := serviceEnvironment(projectID, cfg, false)
	if err != nil {
		return nil, err
	}
	maps.Copy(env, values)
	owned, err := endpointEnvironment(cfg, endpoint)
	if err != nil {
		return nil, err
	}
	maps.Copy(env, owned)
	env["HOST"], env["PORT"] = "0.0.0.0", strconv.Itoa(cfg.Docker.DeclaredContainerPort)
	storage, err := core.GetStorageDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(storage, "docker-runs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	// Keep application variables out of the Docker CLI's own environment.
	// ponytail: public bindings only in temporary env files. Use the local
	// Engine API before enabling vault references or multiline values.
	var body strings.Builder
	for key, value := range env {
		if strings.ContainsAny(key, "=\r\n\x00") || key == "" || strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("Docker environment requires single-line assignments")
		}
		body.WriteString(key + "=" + value + "\n")
	}
	file, err := os.CreateTemp(dir, ".env-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(body.String())
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	d := &dockerRun{Endpoint: prepared.Endpoint, Daemon: prepared.Daemon, Name: "poorcloud-" + strings.TrimPrefix(run.runID, "svc_"), ProjectID: projectID, ServiceID: cfg.ServiceID, RunID: run.runID, Fingerprint: prepared.Fingerprint, path: filepath.Join(dir, run.runID+".json")}
	if err := d.save(); err != nil {
		return nil, err
	}
	cleanup := func(cause error) (*dockerRun, error) {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := d.stop(cleanupCtx); err != nil {
			return d, fmt.Errorf("%v; Docker cleanup unverified, see Infrastructure", cause)
		}
		return nil, cause
	}
	if err := dockerRunner(dockerCommand).prepareOwnedVolumes(ctx, d, prepared.Volumes, cfg.Docker.AuthorizedComposePaths); err != nil {
		return cleanup(err)
	}
	data, err := dockerCommand(ctx, dockerRunArgs(d, cfg, prepared, file.Name())...)
	if err != nil {
		if len(prepared.BindMounts) != 0 {
			err = fmt.Errorf("Docker could not create the container with non-recursive bind mounts; check Docker compatibility and local filesystem sharing: %w", err)
		}
		return cleanup(err)
	}
	id := strings.TrimSpace(string(data))
	if !dockerFullID.MatchString(id) {
		return cleanup(fmt.Errorf("Docker create did not return a full container identity"))
	}
	d.ID = id
	if err := d.save(); err != nil {
		return cleanup(err)
	}
	state, err := d.inspect(ctx)
	if err != nil {
		return cleanup(err)
	}
	if err := verifyDockerRun(state, prepared, cfg); err != nil {
		return cleanup(err)
	}
	if len(prepared.BindMounts) != 0 {
		if err := revalidateDockerBinds(ctx, config, cfg, prepared.BindMounts); err != nil {
			return cleanup(err)
		}
	}
	if _, err := dockerCommand(ctx, "--host", d.Endpoint, "container", "start", d.ID); err != nil {
		if len(prepared.BindMounts) != 0 {
			err = fmt.Errorf("Docker could not start the container with reviewed bind mounts; check local filesystem sharing: %w", err)
		}
		return cleanup(err)
	}
	state, err = d.inspect(ctx)
	if err != nil {
		return cleanup(err)
	}
	if !state.State.Running {
		return cleanup(fmt.Errorf("Docker container exited during startup"))
	}
	if err := verifyDockerRun(state, prepared, cfg); err != nil {
		return cleanup(err)
	}
	return d, nil
}

func (d *dockerRun) logs(ctx context.Context) <-chan string {
	lines := make(chan string, 64)
	reader, writer := io.Pipe()
	cmd := newDockerCommand(ctx, "--host", d.Endpoint, "container", "logs", "--follow", "--tail=1000", d.ID)
	cmd.Stdout, cmd.Stderr = writer, writer
	go func() {
		err := cmd.Run()
		_ = writer.CloseWithError(err)
	}()
	go func() {
		defer close(lines)
		defer reader.Close()
		stop := context.AfterFunc(ctx, func() { _ = reader.Close() })
		defer stop()
		buffer := bufio.NewReaderSize(reader, process.MaxLineLength)
		continued := false
		for {
			chunk, err := buffer.ReadSlice('\n')
			if len(chunk) > 0 && !continued {
				select {
				case lines <- strings.TrimRight(string(chunk), "\r\n"):
				case <-ctx.Done():
					return
				}
			}
			continued = err == bufio.ErrBufferFull
			if err != nil && !continued {
				if err != io.EOF && ctx.Err() == nil {
					select {
					case lines <- "Docker log stream ended with an error":
					case <-ctx.Done():
					}
				}
				return
			}
		}
	}()
	return lines
}

// Missing or malformed Docker measurements are not zero readings.
func (d *dockerRun) resourceSample(ctx context.Context) (int64, float64, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := dockerCommand(ctx, "--host", d.Endpoint, "stats", "--no-stream", "--no-trunc", "--format", "{{json .}}", d.ID)
	if err != nil {
		return 0, 0, false
	}
	var sample struct{ ID, CPUPerc, MemUsage string }
	if json.Unmarshal(data, &sample) != nil || sample.ID != d.ID {
		return 0, 0, false
	}
	cpuText, percent := strings.CutSuffix(sample.CPUPerc, "%")
	cpu, err := strconv.ParseFloat(cpuText, 64)
	if !percent || err != nil || cpu < 0 || math.IsNaN(cpu) || math.IsInf(cpu, 0) {
		return 0, 0, false
	}
	usage, _, ok := strings.Cut(sample.MemUsage, "/")
	if !ok {
		return 0, 0, false
	}
	usage = strings.TrimSpace(usage)
	for power, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"} {
		value, matched := strings.CutSuffix(usage, unit)
		if !matched {
			continue
		}
		memory, err := strconv.ParseFloat(value, 64)
		if err != nil {
			continue // B also matches the end of the longer units.
		}
		mib := math.Ldexp(memory, 10*(power-2))
		if math.IsNaN(mib) || mib < 0 || mib >= math.MaxInt64 {
			return 0, 0, false
		}
		return int64(mib), cpu, true
	}
	return 0, 0, false
}

func watchDockerRun(projectID, appRunID string, run *managedService, d *dockerRun, cb ApplicationCallbacks) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastSample, nextHistorySample time.Time
	for {
		select {
		case <-run.ctx.Done():
			return
		case <-ticker.C:
		}
		state, err := d.inspect(run.ctx)
		if err == nil && state.State.Running {
			if time.Since(lastSample) >= 5*time.Second {
				lastSample = time.Now()
				if ram, cpu, ok := d.resourceSample(run.ctx); ok && recordManagedResource(projectID, appRunID, run, ram, cpu) {
					now := time.Now()
					if !now.Before(nextHistorySample) {
						nextHistorySample = now.Add(time.Minute)
						_ = core.RecordServiceSample(projectID, run.config.ServiceID, run.runID, now, &cpu, ram)
					}
					cb.OnResource(projectID, run.config.ServiceID, ram, cpu, now.UnixMilli())
				}
			}
			continue
		}
		registry.mu.Lock()
		p := registry.projects[projectID]
		if !ownsServiceLocked(p, appRunID, run) || p.stopDone != nil || run.stopping || run.ctx.Err() != nil {
			registry.mu.Unlock()
			return
		}
		run.status, run.health, run.errText = "failed", "unhealthy", "Docker container exited or could not be verified"
		if !run.healthySince.IsZero() && time.Since(run.healthySince) >= 10*time.Minute {
			run.retries = 0
		}
		cb.retryCount = run.retries
		retry := err == nil && run.wasReady && cb.retryCount < cb.RecoveryRetryLimit
		parent := p.Ctx
		if state.State.OOMKilled {
			now := time.Now()
			p.LastOOMAt = &now
		}
		if run.config.Role == ServiceRoleBackend {
			invalidateBackendPublicHealthLocked(p)
		}
		if p.publishPort == run.config.Port && p.publishingCancel != nil {
			p.publishingCancel()
			p.publishingCancel = nil
			revokePublicationEndpointLocked(p)
			p.TunnelStatus, p.PublishingStatus = "DISCONNECTED", "disconnected"
		}
		refreshApplicationStateLocked(p)
		if !retry {
			p.NeedsAttention, p.AttentionReason = true, run.errText
		}
		run.cancel()
		registry.mu.Unlock()
		if state.State.OOMKilled {
			cb.OnOOM(projectID, run.config.ServiceID, run.config.MemoryMB)
		}
		line := []string{"Docker container exited or could not be verified"}
		process.AppendServiceLogs(projectID, run.config.ServiceID, run.runID, line)
		cb.OnLog(projectID, run.config.ServiceID, line)
		cb.OnLifecycle(projectID, run.config.ServiceID, "command-exit", map[string]interface{}{"runID": appRunID, "serviceRunID": run.runID, "code": 1, "reason": line[0]})
		if retry {
			go retryFailedService(parent, projectID, appRunID, run, cb, false)
		}
		return
	}
}
