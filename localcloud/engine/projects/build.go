package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"

	"localcloud/engine/core"
	"localcloud/engine/operations"
	"localcloud/engine/process"
)

const maxConcurrentServiceBuilds = 2

type buildKey struct {
	projectID string
	serviceID string
}

type ownedStaticArtifact struct {
	artifact process.StaticArtifact
	record   ServiceBuildRecord
}

type staticArtifactRuntime struct {
	store     *process.StaticArtifactStore
	directory string
	current   *ownedStaticArtifact
	candidate *ownedStaticArtifact
}

type buildReservation struct {
	operationID string
	done        <-chan struct{}
	cancel      context.CancelFunc
}

var (
	staticArtifactRuntimes = struct {
		mu       sync.Mutex
		runtimes map[buildKey]*staticArtifactRuntime
	}{runtimes: make(map[buildKey]*staticArtifactRuntime)}

	serviceBuilds = struct {
		mu          sync.Mutex
		byProject   map[string]buildReservation
		activeCount int
	}{byProject: make(map[string]buildReservation)}

	buildLogPublisherMu sync.RWMutex
	buildLogPublisher   func(projectID, serviceID, operationID string, lines []string)
)

// SetBuildLogPublisher lets the Wails adapter subscribe without widening the
// three-argument BuildService boundary. The engine remains usable headless.
func SetBuildLogPublisher(publisher func(projectID, serviceID, operationID string, lines []string)) {
	buildLogPublisherMu.Lock()
	buildLogPublisher = publisher
	buildLogPublisherMu.Unlock()
}

func resetBuildStateForTesting() {
	serviceBuilds.mu.Lock()
	serviceBuilds.byProject = make(map[string]buildReservation)
	serviceBuilds.activeCount = 0
	serviceBuilds.mu.Unlock()
	staticArtifactRuntimes.mu.Lock()
	runtimes := staticArtifactRuntimes.runtimes
	staticArtifactRuntimes.runtimes = make(map[buildKey]*staticArtifactRuntime)
	staticArtifactRuntimes.mu.Unlock()
	for _, runtime := range runtimes {
		_ = runtime.store.Close()
	}
}

func reserveServiceBuild(projectID string, done <-chan struct{}, cancel context.CancelFunc) (func(), error) {
	serviceBuilds.mu.Lock()
	if _, exists := serviceBuilds.byProject[projectID]; exists {
		serviceBuilds.mu.Unlock()
		return nil, fmt.Errorf("project %s already has a build in progress", projectID)
	}
	if serviceBuilds.activeCount >= maxConcurrentServiceBuilds {
		serviceBuilds.mu.Unlock()
		return nil, fmt.Errorf("the build limit of %d projects is already active", maxConcurrentServiceBuilds)
	}
	serviceBuilds.byProject[projectID] = buildReservation{done: done, cancel: cancel}
	serviceBuilds.activeCount++
	serviceBuilds.mu.Unlock()
	return func() {
		serviceBuilds.mu.Lock()
		delete(serviceBuilds.byProject, projectID)
		serviceBuilds.activeCount--
		serviceBuilds.mu.Unlock()
	}, nil
}

func cancelProjectBuilds(projectID string, timeout time.Duration) {
	serviceBuilds.mu.Lock()
	reservation, exists := serviceBuilds.byProject[projectID]
	serviceBuilds.mu.Unlock()
	if !exists {
		return
	}
	reservation.cancel()
	select {
	case <-reservation.done:
	case <-time.After(timeout):
	}
}

func buildArtifactDirectory(projectID, serviceID string) (string, error) {
	storageRoot, err := core.GetStorageDir()
	if err != nil {
		return "", fmt.Errorf("resolve application storage: %w", err)
	}
	digest := sha256.Sum256([]byte(projectID + "\x00" + serviceID))
	return filepath.Join(storageRoot, "artifacts", hex.EncodeToString(digest[:16])), nil
}

func goBuildDirectory(projectID, serviceID string) (string, error) {
	storage, err := core.GetStorageDir()
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(projectID + "\x00" + serviceID))
	return filepath.Join(storage, "go-builds", hex.EncodeToString(digest[:16])), nil
}

func goBuildExecutable(projectID, serviceID, operationID string) (string, error) {
	if id, err := uuid.Parse(operationID); err != nil || id.String() != operationID {
		return "", fmt.Errorf("service %s requires a current successful Go build", serviceID)
	}
	directory, err := goBuildDirectory(projectID, serviceID)
	if err != nil {
		return "", err
	}
	name := operationID
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(directory, name), nil
}

func staticRuntime(key buildKey, directory string) (*staticArtifactRuntime, error) {
	staticArtifactRuntimes.mu.Lock()
	defer staticArtifactRuntimes.mu.Unlock()
	if runtime, exists := staticArtifactRuntimes.runtimes[key]; exists {
		return runtime, nil
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create artifact storage: %w", err)
	}
	store, err := process.NewStaticArtifactStore(directory)
	if err != nil {
		return nil, err
	}
	runtime := &staticArtifactRuntime{store: store, directory: directory}
	staticArtifactRuntimes.runtimes[key] = runtime
	return runtime, nil
}

func serviceBuildEndpointSnapshot(p *Project, config ProjectConfig) (ServiceEndpointResolution, string, int64, error) {
	runtime := p.endpointSnapshot
	if runtime == nil {
		captured := captureEndpointRuntime(p)
		runtime = &captured
	}
	decision, err := resolveEndpoints(config, *runtime)
	if err != nil {
		return ServiceEndpointResolution{}, "", 0, err
	}
	forVercel := config.VercelDelivery != nil && config.VercelDelivery.DeliveryMode == VercelDeliveryStatic
	resolution, err := decision.ServiceBindings(config, forVercel)
	if err != nil {
		return resolution, "", 0, err
	}
	return resolution, encodeBuildEndpoint(resolution), resolution.EndpointGeneration, nil
}

func encodeBuildEndpoint(endpoint ServiceEndpointResolution) string {
	encoded, err := json.Marshal(endpoint)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func recordServiceBuild(projectID string, record ServiceBuildRecord) error {
	return changeProject(projectID, func(p *Project) error {
		if p.ConfigRevision != record.ConfigRevision {
			return fmt.Errorf("settings changed during build")
		}
		endpoint, _, _, err := serviceBuildEndpointSnapshot(p, p.Config)
		if err != nil {
			return err
		}
		if encodeBuildEndpoint(endpoint) != record.EndpointSnapshot {
			return fmt.Errorf("endpoint changed during build")
		}
		if p.Builds == nil {
			p.Builds = make(map[string]ServiceBuildRecord)
		}
		p.Builds[record.ServiceID] = record
		return nil
	})
}

func finishBuildOperation(handle *operations.Handle, err error, superseded bool) {
	if superseded {
		_ = handle.Finish(operations.StatusCanceled, "superseded", err.Error())
		return
	}
	if err == nil {
		_ = handle.Finish(operations.StatusSucceeded, "", "")
		return
	}
	if handle.Context().Err() != nil {
		_ = handle.Finish(operations.StatusCanceled, "canceled", err.Error())
		return
	}
	_ = handle.Finish(operations.StatusFailed, "build_failed", err.Error())
}

func appendBuildLog(projectID, serviceID, operationID, line string) {
	lines := []string{line}
	process.AppendServiceLogs(projectID, serviceID, operationID, lines)
	buildLogPublisherMu.RLock()
	publisher := buildLogPublisher
	buildLogPublisherMu.RUnlock()
	if publisher != nil {
		publisher(projectID, serviceID, operationID, lines)
	}
}

// BuildService accepts only ownership and revision identifiers. Paths,
// commands, environment, endpoint, and runtime values come from saved config.
func BuildService(projectID, serviceID string, expectedRevision int64) (operations.OperationState, error) {
	registry.mu.RLock()
	p := registry.projects[projectID]
	if p == nil {
		registry.mu.RUnlock()
		return operations.OperationState{}, fmt.Errorf("project %s not found", projectID)
	}
	if expectedRevision != 0 && p.ConfigRevision != expectedRevision {
		registry.mu.RUnlock()
		return operations.OperationState{}, fmt.Errorf("settings changed elsewhere; reload before building")
	}
	configRevision := p.ConfigRevision
	config := cloneProjectConfig(p.Config)
	projectSnapshot := cloneProject(p)
	if run := p.serviceRuns[serviceID]; run != nil && run.runtimeMode != "static" && (run.status == "running" || run.status == "starting" || run.stopping) {
		registry.mu.RUnlock()
		return operations.OperationState{}, fmt.Errorf("stop service %s before replacing its active build output", serviceID)
	}
	registry.mu.RUnlock()

	var selected *ServiceConfig
	for index := range config.Services {
		if config.Services[index].ServiceID == serviceID {
			selected = &config.Services[index]
		}
	}
	if selected == nil {
		return operations.OperationState{}, fmt.Errorf("unknown service %q", serviceID)
	}
	if err := authorizeServiceRoot(config, *selected); err != nil {
		return operations.OperationState{}, err
	}
	if _, _, _, err := applicationServices(config); err != nil {
		return operations.OperationState{}, err
	}
	endpoint, endpointSnapshot, endpointGeneration, err := serviceBuildEndpointSnapshot(&projectSnapshot, config)
	if err != nil {
		return operations.OperationState{}, err
	}
	root := getRootContext()
	if err := root.Err(); err != nil {
		return operations.OperationState{}, err
	}
	runtimeResolution, err := ResolveServiceRuntime(root, *selected)
	if err != nil {
		return operations.OperationState{}, err
	}
	transferred := false
	defer func() {
		if !transferred && runtimeResolution.Lease != nil {
			runtimeResolution.Lease.Release()
		}
	}()

	parent, cancel := context.WithCancel(root)
	handle, err := projectOperations.Start(operations.StartOperation{
		Kind: "service-build", ProjectID: projectID, ServiceID: serviceID,
		ConfigRevision: configRevision, Phase: "building", ParentContext: parent,
		EndpointSnapshot: endpointSnapshot, EndpointGeneration: endpointGeneration,
		RuntimeSource: string(runtimeResolution.Source), RuntimeCatalogID: runtimeResolution.CatalogID,
		Purpose: "build",
	})
	if err != nil {
		cancel()
		return operations.OperationState{}, err
	}
	fail := func(err error) (operations.OperationState, error) {
		_ = handle.Finish(operations.StatusFailed, "build_rejected", err.Error())
		cancel()
		return operations.OperationState{}, err
	}
	if selected.Recipe != nil && selected.Recipe.ID == "go" {
		path, err := goBuildExecutable(projectID, serviceID, handle.Snapshot().ID)
		if err != nil {
			return fail(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return fail(err)
		}
		runtimeResolution.PreviewOutputPath = path
	}
	command, err := CompileServiceCommand(projectID, *selected, ServiceCommandBuild, endpoint, runtimeResolution)
	if err != nil {
		return fail(err)
	}
	release, err := reserveServiceBuild(projectID, handle.Done(), handle.Cancel)
	if err != nil {
		return fail(err)
	}
	transferred = true
	go func() {
		defer cancel()
		err, superseded := runBuildOperation(projectID, *selected, handle, command, endpointSnapshot, endpointGeneration)
		if path := runtimeResolution.PreviewOutputPath; path != "" {
			if err != nil {
				_ = os.Remove(path)
			} else if previous := projectSnapshot.Builds[serviceID].BuildOperationID; previous != "" {
				if oldPath, pathErr := goBuildExecutable(projectID, serviceID, previous); pathErr == nil {
					_ = os.Remove(oldPath)
				}
			}
		}
		release()
		finishBuildOperation(handle, err, superseded)
	}()
	return handle.Snapshot(), nil
}

func runBuildOperation(projectID string, service ServiceConfig, handle *operations.Handle, command process.CommandConfig, endpointSnapshot string, endpointGeneration int64) (error, bool) {
	onEvent := func(event string, data interface{}) {
		if event != "build-log" {
			return
		}
		payload, _ := data.(map[string]interface{})
		line, _ := payload["line"].(string)
		appendBuildLog(projectID, service.ServiceID, handle.Snapshot().ID, line)
	}

	var buildErr error
	var artifact *process.StaticArtifact
	if service.PreviewKind == PreviewKindStatic {
		directory, err := buildArtifactDirectory(projectID, service.ServiceID)
		if err == nil {
			var staged *process.StaticArtifact
			outputDir := filepath.Join(service.RootDir, filepath.FromSlash(service.OutputDir))
			staged, err = process.BuildAndStageStaticArtifact(handle.Context(), command, service.RootDir, outputDir, directory, process.ArtifactLimits{}, onEvent)
			artifact = staged
			buildErr = err
		} else {
			buildErr = err
		}
	} else {
		buildErr = runFiniteBuild(handle.Context(), command, onEvent)
	}
	if buildErr != nil {
		if artifact != nil {
			discardArtifactFromStore(projectID, service.ServiceID, artifact)
		}
		return buildErr, false
	}

	state := handle.Snapshot()
	record := ServiceBuildRecord{
		ProjectID: projectID, ServiceID: service.ServiceID, BuildOperationID: state.ID,
		ConfigRevision: state.ConfigRevision, EndpointSnapshot: endpointSnapshot,
		EndpointGeneration: endpointGeneration, Purpose: "build", CreatedAt: time.Now().UTC(),
	}
	if artifact != nil {
		record.ArtifactID = artifact.ID
	}
	if err := validateBuildStillCurrent(projectID, handle, endpointSnapshot); err != nil {
		if artifact != nil {
			discardArtifactFromStore(projectID, service.ServiceID, artifact)
		}
		return err, true
	}
	if service.PreviewKind == PreviewKindStatic {
		if err := retainStaticCandidate(projectID, service.ServiceID, record, artifact); err != nil {
			discardArtifactFromStore(projectID, service.ServiceID, artifact)
			return err, false
		}
	}
	if err := recordServiceBuild(projectID, record); err != nil {
		if artifact != nil {
			discardArtifactFromStore(projectID, service.ServiceID, artifact)
		}
		return err, true
	}
	if artifact != nil {
		// A valid staged build can still be served this session when durable
		// storage is unavailable. On restart, missing cache requires a rebuild.
		if err := process.CacheStaticArtifact(artifact); err != nil {
			appendBuildLog(projectID, service.ServiceID, state.ID, "Static build could not be cached for restart.")
		}
		handle.SetArtifactID(artifact.ID)
	}
	handle.SetPhase("succeeded")
	return nil, false
}

func runFiniteBuild(ctx context.Context, command process.CommandConfig, onEvent func(string, interface{})) error {
	running, err := process.StartCommand(ctx, command, onEvent)
	if err != nil {
		return err
	}
	logsDone := make(chan struct{})
	go func() {
		defer close(logsDone)
		for line := range running.LogChan {
			onEvent("build-log", map[string]interface{}{"line": line})
		}
	}()
	exitCode := process.WaitCommand(running)
	<-logsDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if exitCode != 0 {
		return fmt.Errorf("build exited with code %d", exitCode)
	}
	return nil
}

func validateBuildStillCurrent(projectID string, handle *operations.Handle, endpointSnapshot string) error {
	if handle.Context().Err() != nil {
		return fmt.Errorf("build was canceled")
	}
	registry.mu.RLock()
	p := registry.projects[projectID]
	valid := p != nil
	var currentSnapshot string
	var currentRevision int64
	if valid {
		currentRevision = p.ConfigRevision
		if _, snapshot, _, err := serviceBuildEndpointSnapshot(p, p.Config); err == nil {
			currentSnapshot = snapshot
		} else {
			valid = false
		}
	}
	registry.mu.RUnlock()
	if !valid {
		return fmt.Errorf("project was removed during build")
	}
	if currentRevision != handle.Snapshot().ConfigRevision || currentSnapshot != endpointSnapshot {
		return fmt.Errorf("settings or endpoint changed during build")
	}
	return nil
}

func retainStaticCandidate(projectID, serviceID string, record ServiceBuildRecord, artifact *process.StaticArtifact) error {
	key := buildKey{projectID: projectID, serviceID: serviceID}
	directory, err := buildArtifactDirectory(projectID, serviceID)
	if err != nil {
		return err
	}
	runtime, err := staticRuntime(key, directory)
	if err != nil {
		return err
	}
	staticArtifactRuntimes.mu.Lock()
	defer staticArtifactRuntimes.mu.Unlock()
	if runtime.candidate != nil {
		previous := runtime.candidate
		runtime.candidate = nil
		_ = runtime.store.Discard(&previous.artifact)
	}
	runtime.candidate = &ownedStaticArtifact{artifact: *artifact, record: record}
	return nil
}

func discardArtifactFromStore(projectID, serviceID string, artifact *process.StaticArtifact) {
	key := buildKey{projectID: projectID, serviceID: serviceID}
	staticArtifactRuntimes.mu.Lock()
	runtime := staticArtifactRuntimes.runtimes[key]
	if runtime != nil && runtime.candidate != nil && runtime.candidate.artifact.ID == artifact.ID {
		runtime.candidate = nil
	}
	staticArtifactRuntimes.mu.Unlock()
	if runtime != nil {
		_ = runtime.store.Discard(artifact)
	}
}

func closeStaticArtifactRuntime(projectID, serviceID string) {
	key := buildKey{projectID: projectID, serviceID: serviceID}
	staticArtifactRuntimes.mu.Lock()
	runtime := staticArtifactRuntimes.runtimes[key]
	delete(staticArtifactRuntimes.runtimes, key)
	staticArtifactRuntimes.mu.Unlock()
	if runtime == nil {
		return
	}
	if runtime.candidate != nil {
		_ = runtime.store.Discard(&runtime.candidate.artifact)
		runtime.candidate = nil
	}
	_ = runtime.store.Close()
}
