package process

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"localcloud/engine/core"
)

// Section 3: Generic command runner.

const logChanBuffer = 512
const commandLogDrainTimeout = 2 * time.Second
const commandWaitDelay = 2 * time.Second

// CommandConfig describes a process to launch.
type CommandConfig struct {
	// Executable is the resolved path or binary name (never sh, cmd.exe, PowerShell).
	Executable string
	// Args is the argument array. Never split from a display command with strings.Fields.
	Args []string
	// WorkDir is the working directory for the process.
	WorkDir string
	// Env is the extra environment. LocalCloud-owned HOST/PORT/API vars are applied last.
	Env map[string]string
	// OwnedEnv contains additional LocalCloud-owned variables (for example an
	// injected frontend API URL). Values in this map always win over Env and
	// inherited values. Provider credential keys are still scrubbed.
	OwnedEnv map[string]string
	// RemoveEnvKeys removes inherited values for browser/static builds.
	RemoveEnvKeys []string
	// RedactValues suppresses exact secret values from retained process logs.
	RedactValues []string
	// Port is injected as PORT=<value> and used for {port} placeholder substitution.
	Port int
	// BindAddress for {host} placeholder substitution. Default 127.0.0.1.
	BindAddress string
	// MemoryMB for resource limits.
	MemoryMB int64
	// CPUCores for resource limits.
	CPUCores float64
	// TimeoutSeconds for build commands. 0 = no explicit timeout (dev server).
	TimeoutSeconds int
	// Cleanup is invoked once after a started command exits. It is used for
	// temporary per-run resources such as generated FrankenPHP configuration.
	Cleanup func()
}

// CommandResult holds information about a completed command.
type CommandResult struct {
	ExitCode int
	Err      error
	Status   string
}

// RunningCommand tracks a launched command process.
type RunningCommand struct {
	Cmd       *exec.Cmd
	PID       int
	PGID      int
	LogChan   chan string
	Cancel    context.CancelFunc
	StartedAt time.Time
	Stopping  atomic.Bool
	mu        sync.Mutex
	done      chan struct{}
	logsDone  chan struct{}
	exited    bool
	limits    LimiterResult
}

// forbiddenExecutables are shells that must never be invoked.
var forbiddenExecutables = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "csh": true, "tcsh": true, "ksh": true,
	"cmd": true, "cmd.exe": true,
	"powershell": true, "powershell.exe": true, "pwsh": true, "pwsh.exe": true,
}

// forbiddenExtensions blocks shell wrapper scripts on Windows.
var forbiddenExtensions = map[string]bool{
	".cmd": true, ".bat": true,
}

// StartCommand launches a process with strict safety rules per Section 3.
// Rules enforced:
// 1. Never invoke sh, cmd.exe, PowerShell
// 2. Never split display commands with strings.Fields
// 3. Reject NUL and empty executable names
// 4. Reject .cmd/.bat as generic fallbacks on Windows
// 5. Support only {port} and {host} placeholders, reject unknown
// 6. Merge environment once, case-insensitive keys on Windows
// 7. Apply LocalCloud-owned HOST/PORT/API vars last
// 8. Remove provider credentials from child environments
// 9. Build timeout: TimeoutSeconds default (0 = no timeout for dev servers)
// 10. Cancellation terminates descendants and closes pipes
func StartCommand(ctx context.Context, cfg CommandConfig, onEvent func(event string, data interface{})) (*RunningCommand, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if onEvent == nil {
		onEvent = func(string, interface{}) {}
	}
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			if cfg.Cleanup != nil {
				cfg.Cleanup()
			}
		})
	}
	started := false
	defer func() {
		if !started {
			cleanup()
		}
	}()

	// Rule 3: reject NUL and empty executable
	if strings.TrimSpace(cfg.Executable) == "" {
		return nil, fmt.Errorf("executable cannot be empty")
	}
	if strings.ContainsRune(cfg.Executable, 0) {
		return nil, fmt.Errorf("NUL bytes are not allowed in executable name")
	}
	if cfg.Port < 0 {
		return nil, fmt.Errorf("port cannot be negative: %d", cfg.Port)
	}
	if cfg.MemoryMB < 0 {
		return nil, fmt.Errorf("memory limit cannot be negative: %d", cfg.MemoryMB)
	}
	if cfg.CPUCores < 0 {
		return nil, fmt.Errorf("CPU limit cannot be negative: %v", cfg.CPUCores)
	}
	if math.IsNaN(cfg.CPUCores) || math.IsInf(cfg.CPUCores, 0) {
		return nil, fmt.Errorf("CPU limit must be finite: %v", cfg.CPUCores)
	}
	if cfg.TimeoutSeconds < 0 {
		return nil, fmt.Errorf("timeout cannot be negative: %d", cfg.TimeoutSeconds)
	}
	if strings.ContainsAny(cfg.BindAddress, "\x00\r\n") {
		return nil, fmt.Errorf("NUL or newline bytes are not allowed in bind address")
	}
	if err := validateEnvironment(cfg.Env); err != nil {
		return nil, fmt.Errorf("invalid command environment: %w", err)
	}
	if err := validateEnvironment(cfg.OwnedEnv); err != nil {
		return nil, fmt.Errorf("invalid LocalCloud environment: %w", err)
	}
	for _, key := range cfg.RemoveEnvKeys {
		if key == "" || strings.ContainsAny(key, "=\x00\r\n") {
			return nil, fmt.Errorf("invalid removed environment key")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, arg := range cfg.Args {
		if strings.ContainsRune(arg, 0) {
			return nil, fmt.Errorf("NUL bytes are not allowed in command arguments")
		}
	}

	// Rule 1: reject shell interpreters
	if isForbiddenExecutable(cfg.Executable, runtime.GOOS == "windows") {
		return nil, fmt.Errorf("shell interpreter %q is not allowed; use direct executable + argument array", cfg.Executable)
	}

	// Resolve the executable explicitly so callers never accidentally rely on
	// exec.Cmd's platform-specific command extension lookup (notably npm.cmd on
	// Windows). Re-check the resolved basename because PATH may point at a
	// forbidden interpreter under a different spelling.
	// Validate the working directory before resolving a relative executable.
	// A command such as ./bin/server is relative to the configured process
	// directory, not to LocalCloud's own current directory.
	if cfg.WorkDir != "" {
		if err := core.ValidatePath(cfg.WorkDir); err != nil {
			return nil, err
		}
	}
	executableName := cfg.Executable
	if cfg.WorkDir != "" && !filepath.IsAbs(executableName) && strings.ContainsAny(executableName, "/\\") {
		executableName = filepath.Join(cfg.WorkDir, executableName)
	}
	executable, err := resolveCommandExecutable(executableName)
	if err != nil {
		return nil, err
	}
	if isForbiddenExecutable(executable, runtime.GOOS == "windows") {
		return nil, fmt.Errorf("shell interpreter %q is not allowed; use direct executable + argument array", cfg.Executable)
	}

	// Validate port
	if cfg.Port > 0 {
		if err := core.ValidatePort(cfg.Port); err != nil {
			return nil, err
		}
	}

	// Rule 5: substitute {port} and {host} placeholders
	host := cfg.BindAddress
	if host == "" {
		host = "127.0.0.1"
	}
	resolvedArgs := make([]string, len(cfg.Args))
	for i, arg := range cfg.Args {
		resolved, err := substituteCommandPlaceholders(arg, cfg.Port, host)
		if err != nil {
			return nil, fmt.Errorf("invalid argument %d: %w", i, err)
		}
		resolvedArgs[i] = resolved
	}

	// Build timeout context
	var cmdCtx context.Context
	var cancel context.CancelFunc
	if cfg.TimeoutSeconds > 0 {
		cmdCtx, cancel = context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
	} else {
		cmdCtx, cancel = context.WithCancel(ctx)
	}

	cmd := exec.CommandContext(cmdCtx, executable, resolvedArgs...)
	cmd.Dir = cfg.WorkDir
	cmd.WaitDelay = commandWaitDelay

	// Rule 6 & 7: Build environment
	// Start from parent environment, remove provider credentials (Rule 8),
	// then apply user bindings, then LocalCloud-owned vars last.
	env := buildCommandEnvWithOwned(cfg.Env, cfg.OwnedEnv, cfg.RemoveEnvKeys, cfg.Port, host)
	cmd.Env = env

	// Platform-specific process attributes for anti-zombie
	cmd.SysProcAttr = newSysProcAttr()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	merged := mergeCommandStreams(stdout, stderr, cfg.RedactValues)
	logChan := make(chan string, logChanBuffer)
	logsDone := make(chan struct{})

	if err := cmd.Start(); err != nil {
		cleanup()
		cancel()
		return nil, fmt.Errorf("start command: %w", err)
	}
	started = true

	rc := &RunningCommand{
		Cmd:       cmd,
		PID:       cmd.Process.Pid,
		PGID:      cmd.Process.Pid,
		LogChan:   logChan,
		Cancel:    cancel,
		StartedAt: time.Now(),
		done:      make(chan struct{}),
		logsDone:  logsDone,
	}

	// Track in process guard
	TrackProcess(rc.PID, cancel)

	// Forward a bounded log window. Dropping the oldest line keeps this
	// goroutine non-blocking even when no caller is draining LogChan.
	go func() {
		defer close(logsDone)
		for line := range merged {
			select {
			case logChan <- line:
			default:
				select {
				case <-logChan:
				default:
				}
				logChan <- line
			}
		}
		close(logChan)
	}()

	onEvent("command-started", map[string]interface{}{
		"pid":        rc.PID,
		"executable": executable,
		"port":       cfg.Port,
	})

	// Apply resource limits before returning so the caller never observes a
	// running process without the configured guardrails. The process monitor
	// still owns exit handling if a platform limiter terminates it.
	// Windows uses the Job Object created by ApplyLimits for process-tree
	// cleanup even when the user did not request quotas. Other platforms only
	// invoke the limiter when an actual limit was configured.
	if cfg.MemoryMB > 0 || cfg.CPUCores > 0 || runtime.GOOS == "windows" {
		res := ApplyLimits(rc.PID, cfg.MemoryMB, cfg.CPUCores)
		rc.limits = res
		payload := map[string]interface{}{
			"status": res.Status,
			"method": res.Method,
		}
		if res.Error != nil {
			payload["error"] = res.Error.Error()
		}
		onEvent("command-limits", payload)
		if res.Error != nil {
			onEvent("command-warn", map[string]interface{}{
				"message": fmt.Sprintf("failed to apply resource limits: %v", res.Error),
			})
		}
	}

	// Monitor exit
	go func() {
		defer cleanup()
		defer UntrackProcess(rc.PID)

		err := cmd.Wait()
		rc.markExited()
		exitCode := 0
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			}
		}

		switch {
		case exitCode == 0:
			onEvent("command-exit", map[string]interface{}{
				"code":   0,
				"reason": "clean exit",
			})
		case classifyExit(exitCode) == "process-oom":
			msg := "Server Lokal Terhenti: Penggunaan memori melewati batas yang Anda tentukan."
			onEvent("command-oom", map[string]interface{}{
				"memoryLimit": cfg.MemoryMB,
				"exitCode":    exitCode,
				"message":     msg,
			})
			onEvent("command-exit", map[string]interface{}{
				"code":     exitCode,
				"reason":   msg,
				"expected": rc.Stopping.Load(),
			})
		default:
			reason := fmt.Sprintf("exit code %d", exitCode)
			if err != nil {
				reason = err.Error()
			}
			onEvent("command-exit", map[string]interface{}{
				"code":     exitCode,
				"reason":   reason,
				"expected": rc.Stopping.Load(),
			})
		}

		select {
		case <-logsDone:
		case <-time.After(commandLogDrainTimeout):
		}
		cleanup()
		close(rc.done)
	}()

	// exec.CommandContext kills only the direct child when the context is
	// cancelled. Keep the process group cleanup invariant for npm/node trees,
	// build tools, and any other descendant process as well.
	go func() {
		select {
		case <-cmdCtx.Done():
			rc.killGroupIfRunning()
		case <-rc.done:
		}
	}()

	return rc, nil
}

// StopCommand terminates a running command and all its subprocesses.
func StopCommand(rc *RunningCommand) {
	if rc == nil {
		return
	}
	rc.Stopping.Store(true)
	rc.Cancel()
	rc.killGroupIfRunning()

	select {
	case <-rc.done:
	case <-time.After(5 * time.Second):
		rc.killProcessIfRunning()
	}
}

// WaitCommand blocks until the command exits and returns its exit code.
func WaitCommand(rc *RunningCommand) int {
	if rc == nil {
		return -1
	}
	<-rc.done
	if rc.Cmd != nil && rc.Cmd.ProcessState != nil {
		return rc.Cmd.ProcessState.ExitCode()
	}
	return -1
}

func (rc *RunningCommand) markExited() {
	rc.mu.Lock()
	rc.exited = true
	if runtime.GOOS == "windows" {
		// The leader has exited. Close its job without reopening a potentially reused PID.
		cleanupWindowsJob(rc.PID)
	}
	rc.mu.Unlock()
}

func (rc *RunningCommand) killGroupIfRunning() {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.exited {
		return
	}
	killProcessGroup(rc.PGID)
}

func (rc *RunningCommand) killProcessIfRunning() {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.exited || rc.Cmd == nil || rc.Cmd.Process == nil {
		return
	}
	_ = rc.Cmd.Process.Kill()
}

// RunCommand executes a finite command and returns an operation-style result.
// Long-lived server state remains managed by StartCommand and the application
// registry; a successful build never marks an application stopped.
func RunCommand(ctx context.Context, cfg CommandConfig, onEvent func(event string, data interface{})) (CommandResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rc, err := StartCommand(ctx, cfg, onEvent)
	if err != nil {
		return CommandResult{}, err
	}
	exitCode := WaitCommand(rc)
	result := CommandResult{ExitCode: exitCode}
	switch {
	case ctx.Err() != nil:
		result.Status, result.Err = "canceled", ctx.Err()
	case exitCode == 0:
		result.Status = "succeeded"
	default:
		result.Status = "failed"
		result.Err = fmt.Errorf("command exited with code %d", exitCode)
	}
	return result, nil
}

// resolveCommandExecutable performs the PATH lookup once, before a process is
// started. This makes the executable used in events and diagnostics the one
// that was actually selected by LocalCloud.
func resolveCommandExecutable(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("resolve executable %q: %w", name, err)
	}
	if isForbiddenExecutable(path, runtime.GOOS == "windows") {
		return "", fmt.Errorf("shell interpreter %q is not allowed; use direct executable + argument array", name)
	}
	return path, nil
}

func isForbiddenExecutable(name string, windows bool) bool {
	baseName := strings.ToLower(name)
	if idx := strings.LastIndexAny(baseName, "/\\"); idx >= 0 {
		baseName = baseName[idx+1:]
	}
	if forbiddenExecutables[baseName] {
		return true
	}
	if windows {
		for ext := range forbiddenExtensions {
			if strings.HasSuffix(baseName, ext) {
				return true
			}
		}
	}
	return false
}

func substituteCommandPlaceholders(value string, port int, host string) (string, error) {
	portValue := fmt.Sprintf("%d", port)
	var result strings.Builder
	result.Grow(len(value))
	for offset := 0; offset < len(value); {
		openRel := strings.IndexByte(value[offset:], '{')
		closeRel := strings.IndexByte(value[offset:], '}')
		if openRel < 0 {
			if closeRel >= 0 {
				return "", fmt.Errorf("unmatched closing brace in %q", value)
			}
			result.WriteString(value[offset:])
			break
		}
		open := offset + openRel
		if closeRel >= 0 && closeRel < openRel {
			return "", fmt.Errorf("unmatched closing brace in %q", value)
		}
		result.WriteString(value[offset:open])
		close := strings.IndexByte(value[open:], '}')
		if close < 0 {
			return "", fmt.Errorf("unmatched opening brace in %q", value)
		}
		close += open
		placeholder := value[open : close+1]
		switch placeholder {
		case "{port}":
			result.WriteString(portValue)
		case "{host}":
			result.WriteString(host)
		default:
			return "", fmt.Errorf("unknown placeholder %s", placeholder)
		}
		offset = close + 1
	}
	return result.String(), nil
}

// providerCredentialPrefixes lists environment variable prefixes that must
// be scrubbed from child processes. Provider tokens are resolved through
// the keyring and injected only as needed; they must never leak into the
// child's full environment.
var providerCredentialPrefixes = []string{
	"CLOUDFLARE_", "CF_API_", "VERCEL_", "GITHUB_TOKEN",
}

func commandLogRedactor(values []string) *strings.Replacer {
	var fragments []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, "\n") {
			if part = strings.TrimSuffix(part, "\r"); part != "" {
				fragments = append(fragments, part)
			}
		}
	}
	// Match longer values first, without processing replacement text again.
	sort.Slice(fragments, func(i, j int) bool { return len(fragments[i]) > len(fragments[j]) })
	pairs := make([]string, 0, 2*len(fragments))
	for _, part := range fragments {
		pairs = append(pairs, part, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...)
}

// buildCommandEnv constructs the final environment for a command.
// Rule 6: merge once, case-insensitive on Windows.
// Rule 7: LocalCloud-owned vars applied last.
// Rule 8: provider credentials removed.
func buildCommandEnv(extra map[string]string, port int, host string) []string {
	return buildCommandEnvWithOwned(extra, nil, nil, port, host)
}

func buildCommandEnvWithOwned(extra, owned map[string]string, removeKeys []string, port int, host string) []string {
	return buildCommandEnvFrom(os.Environ(), extra, owned, removeKeys, port, host)
}

func buildCommandEnvFrom(base []string, extra, owned map[string]string, removeKeys []string, port int, host string) []string {
	// LocalCloud-owned values always win. Keep the comparison key separate from
	// the emitted key because Windows environment names are case-insensitive.
	comparisonKey := commandEnvComparisonKey
	type binding struct {
		key   string
		value string
	}
	ownedByKey := make(map[string]binding)
	if port > 0 {
		ownedByKey[comparisonKey("PORT")] = binding{key: "PORT", value: fmt.Sprintf("%d", port)}
		ownedByKey[comparisonKey("HOST")] = binding{key: "HOST", value: host}
	}
	removedKeys := make(map[string]struct{}, len(removeKeys))
	for _, key := range removeKeys {
		removedKeys[comparisonKey(key)] = struct{}{}
	}
	ownedKeys := make([]string, 0, len(owned))
	for key := range owned {
		ownedKeys = append(ownedKeys, key)
	}
	sort.Strings(ownedKeys)
	for _, key := range ownedKeys {
		if isProviderCredentialKey(key) || strings.EqualFold(key, "PORT") || strings.EqualFold(key, "HOST") {
			continue
		}
		cmp := comparisonKey(key)
		// Rejecting or retaining the first deterministic spelling avoids
		// emitting duplicate case-variant names on Windows.
		if _, exists := ownedByKey[cmp]; !exists {
			ownedByKey[cmp] = binding{key: key, value: owned[key]}
		}
	}

	// User bindings override inherited values, except for LocalCloud-owned
	// values. Sort keys to keep command environments deterministic in logs/tests.
	extraKeys := make([]string, 0, len(extra))
	for key := range extra {
		extraKeys = append(extraKeys, key)
	}
	sort.Strings(extraKeys)
	extraByKey := make(map[string]string, len(extra))
	for _, key := range extraKeys {
		if isProviderCredentialKey(key) {
			continue
		}
		cmp := comparisonKey(key)
		if _, removed := removedKeys[cmp]; removed {
			continue
		}
		if _, isOwned := ownedByKey[cmp]; isOwned {
			continue
		}
		extraByKey[cmp] = key + "=" + extra[key]
	}

	result := make([]string, 0, len(base)+len(extraByKey)+len(ownedByKey))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || key == "" || isProviderCredentialKey(key) {
			continue
		}
		cmp := comparisonKey(key)
		if _, removed := removedKeys[cmp]; removed {
			continue
		}
		if _, isOwned := ownedByKey[cmp]; isOwned {
			continue
		}
		if _, isExtra := extraByKey[cmp]; isExtra {
			continue
		}
		result = append(result, entry)
	}

	extraEntries := make([]string, 0, len(extraByKey))
	for _, entry := range extraByKey {
		extraEntries = append(extraEntries, entry)
	}
	sort.Strings(extraEntries)
	result = append(result, extraEntries...)

	ownedEntries := make([]string, 0, len(ownedByKey))
	for _, value := range ownedByKey {
		if isProviderCredentialKey(value.key) {
			continue
		}
		ownedEntries = append(ownedEntries, value.key+"="+value.value)
	}
	sort.Strings(ownedEntries)
	result = append(result, ownedEntries...)
	return result
}

func commandEnvComparisonKey(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

func validateEnvironment(env map[string]string) error {
	for key, value := range env {
		if key == "" {
			return fmt.Errorf("environment key cannot be empty")
		}
		if strings.ContainsAny(key, "=\x00\r\n") {
			return fmt.Errorf("invalid environment key %q", key)
		}
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("environment value for %q contains NUL", key)
		}
	}
	return nil
}

func isProviderCredentialKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, prefix := range providerCredentialPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// mergeCommandStreams pumps stdout and stderr concurrently into one channel.
func mergeCommandStreams(stdout, stderr io.Reader, redactValues []string) <-chan string {
	var redact *strings.Replacer
	if len(redactValues) > 0 {
		redact = commandLogRedactor(redactValues)
	}
	lines := make(chan string, logChanBuffer)
	var wg sync.WaitGroup
	pump := func(r io.Reader) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if redact != nil {
				line = redact.Replace(line)
			}
			if len(line) > MaxLineLength {
				line = line[:MaxLineLength]
			}
			lines <- line
		}
	}
	wg.Add(2)
	go pump(stdout)
	go pump(stderr)
	go func() {
		wg.Wait()
		close(lines)
	}()
	return lines
}
