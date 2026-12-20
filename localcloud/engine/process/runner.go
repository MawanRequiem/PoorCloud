package process

import (
	"context"
	"io"
	"strings"
	"time"

	"localcloud/engine/core"
)

// RunConfig is the legacy Node/Bun development-server configuration. New
// service-aware callers should construct process.CommandConfig directly.

// RunConfig specifies how to launch the dev server.
type RunConfig struct {
	ProjectPath string  `json:"projectPath"`
	Runtime     string  `json:"runtime"`
	ScriptName  string  `json:"scriptName"`
	Port        int     `json:"port"`
	MemoryMB    int64   `json:"memoryMB"`
	CPUCores    float64 `json:"cpuCores"`
	Framework   string  `json:"framework,omitempty"`
}

// RunningProcess is retained as a source-compatible name while all process
// lifecycle behavior is implemented by the generic runner.
type RunningProcess = RunningCommand

// RunDevServer launches the dev server, pipes logs, applies resource limits, and monitors exit.
func RunDevServer(ctx context.Context, cfg RunConfig, onEvent func(event string, data interface{})) (*RunningProcess, error) {
	if err := core.ValidatePort(cfg.Port); err != nil {
		return nil, err
	}
	if err := core.ValidatePath(cfg.ProjectPath); err != nil {
		return nil, err
	}

	isNPM := cfg.Runtime != "bun"
	recipeArgs := BuildFrameworkArgs(cfg.Framework, isNPM, cfg.ScriptName, cfg.Port)
	runtimeName := cfg.Runtime
	// A package script always uses the package manager. Explicit custom Node
	// argv is compiled separately and remains a direct `node ...` command.
	if runtimeName == "node" {
		runtimeName = "npm"
	}
	binaryPath, fullArgs, err := ResolveRuntimeCommand(ctx, runtimeName, recipeArgs)
	if err != nil {
		return nil, err
	}

	return StartCommand(ctx, CommandConfig{
		Executable: binaryPath,
		Args:       fullArgs,
		WorkDir:    cfg.ProjectPath,
		Env: map[string]string{
			"NODE_ENV": "development",
		},
		Port:        cfg.Port,
		BindAddress: "127.0.0.1",
		MemoryMB:    cfg.MemoryMB,
		CPUCores:    cfg.CPUCores,
	}, legacyProcessEventAdapter(onEvent))
}

// legacyProcessEventAdapter keeps the event names consumed by the existing
// project registry stable while new callers can use the generic command
// events directly.
func legacyProcessEventAdapter(onEvent func(event string, data interface{})) func(string, interface{}) {
	if onEvent == nil {
		onEvent = func(string, interface{}) {}
	}
	return func(event string, data interface{}) {
		mapped := map[string]string{
			"command-started": "process-started",
			"command-exit":    "process-exit",
			"command-oom":     "process-oom",
			"command-limits":  "process-limits",
			"command-warn":    "process-warn",
		}
		if legacy, ok := mapped[event]; ok {
			onEvent(legacy, data)
		}
	}
}

func appendProcessEnv(base []string, values ...string) []string {
	owned := make(map[string]struct{}, len(values))
	for _, value := range values {
		if key, _, ok := strings.Cut(value, "="); ok {
			owned[key] = struct{}{}
		}
	}
	env := make([]string, 0, len(base)+len(values))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, isOwned := owned[key]; isOwned {
				continue
			}
		}
		env = append(env, entry)
	}
	return append(env, values...)
}

// StopDevServer terminates the running dev server and all its subprocesses.
func StopDevServer(rp *RunningProcess) {
	StopCommand(rp)
}

// ReadLogs drains available log lines from the channel without blocking.
func ReadLogs(rp *RunningProcess) []string {
	if rp == nil || rp.LogChan == nil {
		return nil
	}
	var lines []string
	for {
		select {
		case line, ok := <-rp.LogChan:
			if !ok {
				return lines
			}
			lines = append(lines, line)
		default:
			return lines
		}
	}
}

// StartLogBatcher reads from logChan and emits batched events every 100ms.
func StartLogBatcher(ctx context.Context, logChan <-chan string, emitFn func(eventName string, data interface{})) {
	if ctx == nil {
		ctx = context.Background()
	}
	if emitFn == nil {
		emitFn = func(string, interface{}) {}
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var batch []string
	for {
		select {
		case <-ctx.Done():
			if len(batch) > 0 {
				emitFn("process-log", batch)
			}
			return
		case line, ok := <-logChan:
			if !ok {
				if len(batch) > 0 {
					emitFn("process-log", batch)
				}
				return
			}
			batch = append(batch, line)
		case <-ticker.C:
			if len(batch) == 0 {
				continue
			}
			emitFn("process-log", batch)
			batch = batch[:0]
		}
	}
}

// mergeLogStreams pumps stdout and stderr concurrently into one line channel.
// The channel closes after both streams reach EOF.
// ponytail: io.MultiReader is sequential (stderr only read after stdout EOF),
// which hangs live servers once the 64KB stderr pipe buffer fills.
func mergeLogStreams(stdout, stderr io.Reader) <-chan string {
	return mergeCommandStreams(stdout, stderr, nil)
}

// classifyExit maps a process exit code to the frontend event name.
// 137 = 128 + SIGKILL: forced kill, the cgroup OOM signature.
// 139 = 128 + SIGSEGV is a crash and must NOT be reported as OOM.
func classifyExit(code int) string {
	if code == 137 {
		return "process-oom"
	}
	return "process-exit"
}
