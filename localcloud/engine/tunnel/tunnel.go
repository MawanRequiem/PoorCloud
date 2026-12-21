package tunnel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
)

// TunnelInstance owns the full lifecycle state of a single publication
// connector. All fields must be read and written under mu.
type TunnelInstance struct {
	ProjectID  string
	RunID      string
	Generation int64 // publication generation at reservation time
	LocalPort  int   // port being published

	// Readiness gates — each set independently.
	URLKnown          bool   // trycloudflare URL discovered (temporary) or hostname configured (named)
	DiscoveredURL     string // actual URL from connector output or named hostname
	ConnectorReady    bool   // connector registration confirmed
	PublicReady       bool   // public health check passed
	readinessDeadline time.Time
	readinessCtx      context.Context
	readinessCancel   context.CancelFunc
	publicReadySignal chan struct{}

	// Compatibility status derived from readiness gates.
	Status    string // "CONNECTING", "CONNECTED", "RECONNECTING", "FAILED", "DISCONNECTED"
	URL       string // the public URL currently attached
	LastError string // preserved across instance removal for diagnostics

	// Process state.
	ConfigPath string
	CredsPath  string
	Ctx        context.Context
	Cancel     context.CancelFunc
	Cmd        *exec.Cmd
	Done       chan struct{}
	doneOnce   sync.Once
	mu         sync.Mutex
}

// TunnelManager tracks active tunnel instances per project. All access to
// the instances map is protected by mu — no sync.Map.
type TunnelManager struct {
	instances  map[string]*TunnelInstance
	lastErrors map[string]string
	mu         sync.Mutex
}

var (
	manager = &TunnelManager{
		instances:  make(map[string]*TunnelInstance),
		lastErrors: make(map[string]string),
	}
	tunnelURLRegex = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	// connectorRegisteredRegex matches the "Registered tunnel connection" line
	// from cloudflared across known versions.
	connectorRegisteredRegex = regexp.MustCompile(`(?i)registered\s+tunnel\s+connection`)
)

func hasActiveTunnel() bool {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	for _, inst := range manager.instances {
		if inst.Done != nil {
			select {
			case <-inst.Done:
			default:
				return true
			}
		}
		inst.mu.Lock()
		st := inst.Status
		inst.mu.Unlock()
		if st == "CONNECTED" || st == "CONNECTING" || st == "RECONNECTING" || st == "REGISTERED" {
			return true
		}
	}
	return false
}

// reserveTunnelInstance is the common reservation path for both temporary and
// named modes (R06-01). A failed reservation is never ignored — callers must
// check the returned error, including the missing-binary preflight path.
func reserveTunnelInstance(projectID string, instance *TunnelInstance) error {
	connectorActivation.RLock()
	defer connectorActivation.RUnlock()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if existing, ok := manager.instances[projectID]; ok {
		if existing.Done != nil {
			select {
			case <-existing.Done:
				// The previous worker has fully reaped its child and may be replaced.
			default:
				return fmt.Errorf("tunnel already running for project %s", projectID)
			}
		}
		existing.mu.Lock()
		status := existing.Status
		existing.mu.Unlock()
		if status == "CONNECTED" || status == "CONNECTING" || status == "RECONNECTING" || status == "REGISTERED" {
			return fmt.Errorf("tunnel already running for project %s", projectID)
		}
	}
	manager.instances[projectID] = instance
	if instance.readinessDeadline.IsZero() {
		instance.readinessDeadline = time.Now().Add(publicationReadinessTimeout)
	}
	return nil
}

// removeInstance removes the instance from the manager only if it is the
// exact same pointer that was reserved. Terminal failure diagnostics are
// never erased (R06-10).
func removeInstance(projectID string, instance *TunnelInstance) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.instances[projectID] == instance {
		instance.mu.Lock()
		if instance.LastError != "" {
			manager.lastErrors[projectID] = instance.LastError
		}
		instance.mu.Unlock()
		delete(manager.instances, projectID)
	}
}

func findCloudflared() (string, error) {
	configured := ""
	if cfg, err := core.LoadConfig(); err == nil {
		configured = cfg.CloudflaredPath
	}
	return resolveCloudflared(configured)
}

// resolveCloudflared picks the cloudflared binary: the user-configured path
// (Settings panel) wins, then PATH, then the app storage bin folder.
// A configured path that does not exist is an error, not a silent fallback.
func resolveCloudflared(configured string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if _, err := os.Stat(configured); err != nil {
			return "", fmt.Errorf("configured cloudflared path not found: %s", configured)
		}
		return configured, nil
	}

	if path, err := exec.LookPath("cloudflared"); err == nil {
		return path, nil
	}

	storageDir, err := core.GetStorageDir()
	if err == nil {
		binaryName := "cloudflared"
		if runtime.GOOS == "windows" {
			binaryName = "cloudflared.exe"
		}
		localPath := filepath.Join(storageDir, "bin", binaryName)
		if _, err := os.Stat(localPath); err == nil {
			return localPath, nil
		}
	}

	return "", errors.New("cloudflared binary not found in PATH or local app bin folder")
}

func StartEphemeralTunnel(ctx context.Context, localPort int, onStatus func(status, url string, err error)) error {
	return StartEphemeralTunnelWithRunID("", "", ctx, localPort, onStatus)
}

func StartEphemeralTunnelForProject(projectID string, parentCtx context.Context, localPort int, onStatus func(status, url string, err error)) error {
	return StartEphemeralTunnelWithRunID(projectID, "", parentCtx, localPort, onStatus)
}

func StartEphemeralTunnelWithRunID(projectID, runID string, parentCtx context.Context, localPort int, onStatus func(status, url string, err error)) error {
	return StartEphemeralTunnelWithGeneration(projectID, runID, 0, parentCtx, localPort, onStatus)
}

// StartEphemeralTunnelWithGeneration is the generation-bound publication entry
// point used by the application owner. The legacy helper above keeps callers
// that do not have a publication generation source-compatible.
func StartEphemeralTunnelWithGeneration(projectID, runID string, generation int64, parentCtx context.Context, localPort int, onStatus func(status, url string, err error)) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if onStatus == nil {
		onStatus = func(string, string, error) {}
	}
	if err := core.ValidatePort(localPort); err != nil {
		return err
	}
	// Immediate preflight check for cloudflared binary.
	binPath, err := findCloudflared()
	if err != nil {
		inst := &TunnelInstance{
			ProjectID:  projectID,
			RunID:      runID,
			Generation: generation,
			LocalPort:  localPort,
			Status:     "FAILED",
			LastError:  err.Error(),
			Done:       make(chan struct{}),
		}
		// R06-01: Do not ignore a failed reservation in the missing-binary path.
		if reserveErr := reserveTunnelInstance(projectID, inst); reserveErr != nil {
			return reserveErr
		}
		close(inst.Done)
		onStatus("FAILED", "", fmt.Errorf("%w (please install cloudflared or configure its path in Settings)", err))
		return err
	}

	runCtx, cancel := context.WithCancel(parentCtx)
	instance := &TunnelInstance{
		ProjectID:  projectID,
		RunID:      runID,
		Generation: generation,
		LocalPort:  localPort,
		Status:     "CONNECTING",
		Ctx:        runCtx,
		Cancel:     cancel,
		Done:       make(chan struct{}),
	}
	if err := reserveTunnelInstance(projectID, instance); err != nil {
		cancel()
		return err
	}

	onStatus("CONNECTING", "", nil)

	go runReservedConnector(instance, "", func(ctx context.Context) error {
		return startCloudflaredProcess(ctx, instance, binPath, localPort, onStatus)
	}, onStatus, nil)
	return nil
}

// runReservedConnector retries only the child process. Provisioning and the
// reservation belong to the caller and are retained until all attempts end.
func runReservedConnector(instance *TunnelInstance, knownURL string, startAttempt func(context.Context) error, onStatus func(string, string, error), cleanup func()) {
	runReservedConnectorWithWait(instance, knownURL, startAttempt, onStatus, cleanup, waitConnectorBackoff)
}

func waitConnectorBackoff(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// wait is the clock boundary used by deterministic retry/stop tests.
func runReservedConnectorWithWait(instance *TunnelInstance, knownURL string, startAttempt func(context.Context) error, onStatus func(string, string, error), cleanup func(), wait func(context.Context, time.Duration) bool) {
	runCtx, projectID := instance.Ctx, instance.ProjectID
	defer func() {
		instance.Cancel()
		instance.mu.Lock()
		// Preserve FAILED status and error; do not overwrite with generic DISCONNECTED
		if instance.Status != "FAILED" {
			instance.Status = "DISCONNECTED"
			instance.URL = ""
			instance.mu.Unlock()
			onStatus("DISCONNECTED", "", nil)
		} else {
			instance.mu.Unlock()
		}
		if cleanup != nil {
			cleanup()
		}
		removeInstance(projectID, instance)
		instance.doneOnce.Do(func() { close(instance.Done) })
	}()

	maxAttempts := 5
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if runCtx.Err() != nil {
			return
		}

		if attempt > 0 {
			instance.mu.Lock()
			if instance.PublicReady {
				instance.readinessDeadline = time.Now().Add(publicationReadinessTimeout)
			}
			instance.Status = "RECONNECTING"
			instance.URLKnown, instance.ConnectorReady, instance.PublicReady = false, false, false
			instance.URL, instance.DiscoveredURL = "", ""
			instance.mu.Unlock()
			onStatus("RECONNECTING", knownURL, fmt.Errorf("reconnecting attempt %d/%d: %v", attempt, maxAttempts, lastErr))

			// R06-10: Bounded exponential backoff with jitter.
			baseDelay := time.Duration(1<<attempt) * time.Second
			if baseDelay > 16*time.Second {
				baseDelay = 16 * time.Second
			}
			jitter := time.Duration(rand.IntN(500)) * time.Millisecond
			instance.mu.Lock()
			remaining := time.Until(instance.readinessDeadline)
			instance.mu.Unlock()
			if remaining <= 0 {
				break
			}
			if baseDelay+jitter > remaining {
				baseDelay, jitter = remaining, 0
			}
			if !wait(runCtx, baseDelay+jitter) {
				return
			}
		}
		instance.mu.Lock()
		deadlineExpired := !time.Now().Before(instance.readinessDeadline)
		instance.mu.Unlock()
		if deadlineExpired {
			lastErr = fmt.Errorf("publication readiness deadline exceeded")
			break
		}

		err := startAttempt(runCtx)
		if err == nil {
			return
		}
		lastErr = fmt.Errorf("connector exited: %w", err)
		instance.mu.Lock()
		instance.LastError = lastErr.Error()
		instance.mu.Unlock()
		fmt.Printf("[Tunnel] project=%s cloudflared exited: %v\n", projectID, err)
	}

	instance.mu.Lock()
	instance.Status = "FAILED"
	instance.LastError = fmt.Sprintf("exhausted %d reconnection attempts: %v", maxAttempts, lastErr)
	failure, failedURL := instance.LastError, instance.URL
	instance.mu.Unlock()
	onStatus("FAILED", failedURL, errors.New(failure))
}

// startCloudflaredProcess runs a single cloudflared attempt. It models URL
// discovery and connector registration as separate readiness gates (R06-03).
// A trycloudflare URL alone does not pass readiness — connector registration
// must also be confirmed (R06-04).
func startCloudflaredProcess(ctx context.Context, instance *TunnelInstance, binPath string, localPort int, onStatus func(status, url string, err error)) error {
	args := []string{"tunnel", "--no-autoupdate", "--url", fmt.Sprintf("http://127.0.0.1:%d", localPort)}
	return startConnectorProcess(ctx, instance, binPath, args, "", onStatus)
}

func startConnectorProcess(ctx context.Context, instance *TunnelInstance, binPath string, args []string, knownURL string, onStatus func(status, url string, err error)) error {
	readyCtx, readyCancel := beginConnectorReadiness(instance, ctx)
	defer readyCancel()
	if err := readyCtx.Err(); err != nil {
		return err
	}
	if err := probeConnectorVersion(readyCtx, binPath, PinnedCloudflaredVersion); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = connectorEnvironment()
	core.SetPlatformSysProcAttr(cmd)

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	instance.mu.Lock()
	instance.Cmd = cmd
	instance.mu.Unlock()
	defer func() {
		instance.mu.Lock()
		instance.Cmd = nil
		instance.mu.Unlock()
	}()

	// Single goroutine owns cmd.Wait so the child is always reaped
	// (no zombies) no matter which select branch we take.
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	urlChan := make(chan string, 1)
	if knownURL != "" {
		urlChan <- knownURL
	}
	registeredChan := make(chan struct{}, 1)
	errChan := make(chan error, 1)

	// R06-04: Parse bounded stdout AND stderr for both URL discovery and
	// connector registration separately.
	var drains sync.WaitGroup
	drains.Add(2)
	defer drains.Wait()
	scanOutput := func(reader io.Reader) {
		defer drains.Done()
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 4096), 64*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if match := tunnelURLRegex.FindString(line); knownURL == "" && match != "" {
				select {
				case urlChan <- match:
				default:
				}
			}
			if connectorRegisteredRegex.MatchString(line) {
				select {
				case registeredChan <- struct{}{}:
				default:
				}
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case errChan <- err:
			default:
			}
		}
	}
	// Drain both streams to prevent blocking (cloudflared emits on both).
	go scanOutput(stderrPipe)
	go scanOutput(stdoutPipe)

	// R06-07: 60-second overall readiness deadline.

	// Gate 1: Wait for URL discovery.
	var discoveredURL string
	select {
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
		return nil
	case url := <-urlChan:
		instance.mu.Lock()
		instance.URLKnown = true
		instance.DiscoveredURL = url
		instance.mu.Unlock()
		discoveredURL = url
		// A discovered temporary hostname is useful for registration, but it is
		// not public readiness. The owner must still prove connector registration
		// and public health before publishing CONNECTED.
		onStatus("CONNECTING", discoveredURL, nil)
	case err := <-errChan:
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
		return fmt.Errorf("failed scanning cloudflared logs: %w", err)
	case <-readyCtx.Done():
		if ctx.Err() != nil {
			// Parent cancelled, not our timeout.
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waitCh
			return nil
		}
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
		return fmt.Errorf("timeout waiting for cloudflared public URL")
	case waitErr := <-waitCh:
		if ctx.Err() != nil {
			return nil
		}
		if waitErr != nil {
			return waitErr
		}
		return fmt.Errorf("cloudflared exited before URL discovery")
	}

	// Gate 2: Wait for connector registration (R06-03, R06-04).
	// URL-only output does not pass readiness.
	select {
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
		return nil
	case <-registeredChan:
		instance.mu.Lock()
		instance.ConnectorReady = true
		instance.mu.Unlock()
	case <-readyCtx.Done():
		if ctx.Err() != nil {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waitCh
			return nil
		}
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitCh
		return fmt.Errorf("connector registration timed out after URL discovery")
	case waitErr := <-waitCh:
		if ctx.Err() != nil {
			return nil
		}
		if waitErr != nil {
			return fmt.Errorf("cloudflared exited before connector registration: %w", waitErr)
		}
		return fmt.Errorf("cloudflared exited before connector registration")
	}

	// R06-03: CONNECTED only when both URL discovery AND connector
	// registration pass. Public health (gate 3) is checked by the
	// project-level publishing owner, not here.
	instance.mu.Lock()
	instance.Status = "REGISTERED"
	instance.URL = discoveredURL
	instance.ConnectorReady = true
	instance.mu.Unlock()
	onStatus("REGISTERED", discoveredURL, nil)

	// Registration and public health share the same readiness budget. Once
	// healthy, the connector lifetime is governed only by its owning context.
	instance.mu.Lock()
	publicReadySignal := instance.publicReadySignal
	instance.mu.Unlock()
	select {
	case <-publicReadySignal:
		err = <-waitCh
	case <-readyCtx.Done():
		_ = cmd.Process.Kill()
		<-waitCh
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("public readiness deadline exceeded")
	case err = <-waitCh:
	}
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return io.EOF
}

func StartTunnel(ctx context.Context, localPort int, onStatus func(status, url string, err error)) error {
	return StartEphemeralTunnelForProject("", ctx, localPort, onStatus)
}

func StopTunnel() {
	StopTunnelForProject("")
}

func StopTunnelForProject(projectID string) {
	stopTunnelInstance(projectID, nil)
}

// StopTunnelForGeneration cancels only the publication captured by its owner.
func StopTunnelForGeneration(projectID string, generation int64) {
	stopTunnelInstance(projectID, &generation)
}

func stopTunnelInstance(projectID string, generation *int64) {
	manager.mu.Lock()
	instance, ok := manager.instances[projectID]
	if ok && generation != nil && instance.Generation != *generation {
		ok = false
	}
	manager.mu.Unlock()
	if !ok {
		return
	}
	done := instance.Done
	if instance.Cancel != nil {
		instance.Cancel()
	}
	instance.mu.Lock()
	if instance.Cmd != nil && instance.Cmd.Process != nil {
		_ = instance.Cmd.Process.Kill()
	}
	instance.Status = "DISCONNECTED"
	instance.URL = ""
	instance.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			// Only the worker may release a reservation while the child is
			// still being reaped. A timeout must not permit a second connector.
			return
		}
	}
	// Keep the exact instance reserved until its worker has had a chance to
	// reap the child. This prevents a replacement from racing an old process.
	removeInstance(projectID, instance)
}

func GetTunnelStatus() (string, string) {
	return GetTunnelStatusForProject("")
}

func GetTunnelStatusForProject(projectID string) (string, string) {
	manager.mu.Lock()
	instance, ok := manager.instances[projectID]
	manager.mu.Unlock()
	if !ok {
		return "DISCONNECTED", ""
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	return instance.Status, instance.URL
}

func GetTunnelLastError(projectID string) string {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if instance, ok := manager.instances[projectID]; ok {
		instance.mu.Lock()
		defer instance.mu.Unlock()
		if instance.LastError != "" {
			return instance.LastError
		}
	}
	return manager.lastErrors[projectID]
}

// MarkPublicReadyForProject completes the third publication readiness gate
// after the project owner has performed its bounded, resolver-safe public
// health probe. The generation check prevents an old callback from promoting
// a replacement publication.
func MarkPublicReadyForProject(projectID string, generation int64, publicURL string) bool {
	manager.mu.Lock()
	instance := manager.instances[projectID]
	manager.mu.Unlock()
	if instance == nil {
		return false
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.Generation != generation {
		return false
	}
	if instance.Ctx != nil && instance.Ctx.Err() != nil {
		return false
	}
	if !instance.URLKnown || !instance.ConnectorReady || (instance.Status != "REGISTERED" && instance.Status != "CONNECTED") {
		return false
	}
	if publicURL == "" || publicURL != instance.URL {
		return false
	}
	instance.PublicReady = true
	instance.Status = "CONNECTED"
	if instance.publicReadySignal != nil {
		select {
		case instance.publicReadySignal <- struct{}{}:
		default:
		}
	}
	return true
}

func tunnelURL(instance *TunnelInstance) string {
	if instance == nil {
		return ""
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	return instance.URL
}
