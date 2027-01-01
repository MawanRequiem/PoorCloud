package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"localcloud/engine/core"
)

// RecipeRequest is the small, explicit input needed to build a native service
// command. Framework detection belongs to the scanner; this package only
// translates a validated recipe into argv and environment values.
type RecipeRequest struct {
	Runtime     string
	Framework   string
	ScriptName  string
	RootDir     string
	Port        int
	BindAddress string
	EntryPoint  string
	Executable  string
	Args        []string
}

// BuildRecipeCommand returns a shell-free CommandConfig for a supported native
// service. Custom services must provide an executable and explicit argument
// array; no command string is parsed or inferred.
func BuildRecipeCommand(ctx context.Context, req RecipeRequest) (CommandConfig, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := core.ValidatePath(req.RootDir); err != nil {
		return CommandConfig{}, err
	}
	if err := core.ValidatePort(req.Port); err != nil {
		return CommandConfig{}, err
	}
	if req.BindAddress == "" {
		req.BindAddress = "127.0.0.1"
	}

	runtimeName := req.Runtime
	switch runtimeName {
	case "node", "npm", "bun":
		if req.ScriptName == "" {
			return CommandConfig{}, fmt.Errorf("%s recipe requires a script name", runtimeName)
		}
		isNPM := runtimeName != "bun"
		args := BuildFrameworkArgs(req.Framework, isNPM, req.ScriptName, req.Port)
		executable, resolvedArgs, err := ResolveRuntimeCommand(ctx, runtimeName, args)
		if err != nil {
			return CommandConfig{}, err
		}
		return CommandConfig{
			Executable:  executable,
			Args:        resolvedArgs,
			WorkDir:     req.RootDir,
			Port:        req.Port,
			BindAddress: req.BindAddress,
			Env:         map[string]string{"NODE_ENV": "development"},
		}, nil

	case "php":
		docRoot := req.EntryPoint
		if docRoot == "" {
			docRoot = "."
		}
		return CommandConfig{
			Executable:  "php",
			Args:        []string{"-S", "{host}:{port}", "-t", docRoot},
			WorkDir:     req.RootDir,
			Port:        req.Port,
			BindAddress: req.BindAddress,
		}, nil

	case "python":
		entry := req.EntryPoint
		if entry == "" {
			entry = "main:app"
		}
		framework := req.Framework
		if framework == "flask" {
			return CommandConfig{
				Executable:  "python",
				Args:        []string{"-m", "flask", "run", "--host", "{host}", "--port", "{port}"},
				WorkDir:     req.RootDir,
				Port:        req.Port,
				BindAddress: req.BindAddress,
				Env:         map[string]string{"FLASK_APP": entry},
			}, nil
		}
		return CommandConfig{
			Executable:  "python",
			Args:        []string{"-m", "uvicorn", entry, "--host", "{host}", "--port", "{port}"},
			WorkDir:     req.RootDir,
			Port:        req.Port,
			BindAddress: req.BindAddress,
		}, nil

	case "go":
		entry := req.EntryPoint
		if entry == "" {
			entry = "."
		}
		return CommandConfig{
			Executable:  "go",
			Args:        []string{"run", entry},
			WorkDir:     req.RootDir,
			Port:        req.Port,
			BindAddress: req.BindAddress,
			Env:         map[string]string{"PORT": fmt.Sprintf("%d", req.Port)},
		}, nil

	case "custom":
		if strings.TrimSpace(req.Executable) == "" {
			return CommandConfig{}, fmt.Errorf("custom recipe requires an executable")
		}
		return CommandConfig{
			Executable:  req.Executable,
			Args:        append([]string(nil), req.Args...),
			WorkDir:     req.RootDir,
			Port:        req.Port,
			BindAddress: req.BindAddress,
		}, nil
	default:
		return CommandConfig{}, fmt.Errorf("unsupported native recipe runtime %q", req.Runtime)
	}
}

// BuildFrameworkArgs constructs the argument array with strict port forwarding
// for supported frameworks.
func BuildFrameworkArgs(framework string, isNPM bool, scriptName string, port int) []string {
	portStr := strconv.Itoa(port)
	switch framework {
	case "vite":
		if isNPM {
			return []string{"run", scriptName, "--", "--port", portStr, "--strictPort"}
		}
		return []string{"run", scriptName, "--port", portStr, "--strictPort"}
	case "next":
		if isNPM {
			return []string{"run", scriptName, "--", "-p", portStr}
		}
		return []string{"run", scriptName, "-p", portStr}
	case "astro", "remix", "nuxt":
		if isNPM {
			return []string{"run", scriptName, "--", "--port", portStr}
		}
		return []string{"run", scriptName, "--port", portStr}
	default:
		return []string{"run", scriptName}
	}
}

// ResolveRuntimeCommand determines the verified executable binary and full arguments.
// On Windows, it resolves node.exe + npm-cli.js to avoid executing .cmd batch files.
// For Bun, it checks app-managed runtimes before falling back to system PATH.
func ResolveRuntimeCommand(ctx context.Context, runtimeName string, args []string) (string, []string, error) {
	_ = ctx
	if runtimeName == "bun" {
		// 1. Check app-managed portable Bun first
		if storageDir, err := core.GetStorageDir(); err == nil && storageDir != "" {
			if bunPath, ok := FindBunPortable(storageDir); ok {
				return bunPath, args, nil
			}
		}
		// 2. Fall back to system PATH
		bunPath, err := exec.LookPath("bun")
		if err != nil {
			return "", nil, fmt.Errorf("runtime 'bun' not found in system PATH or app storage: %w", err)
		}
		return bunPath, args, nil
	}

	if runtimeName == "node" {
		nodeName := "node"
		if runtime.GOOS == "windows" {
			nodeName = "node.exe"
		}
		nodePath, err := exec.LookPath(nodeName)
		if err != nil {
			return "", nil, fmt.Errorf("runtime 'node' not found in PATH: %w", err)
		}
		return nodePath, args, nil
	}

	if runtimeName != "npm" {
		return "", nil, fmt.Errorf("unsupported runtime %q", runtimeName)
	}

	// npm package scripts must be launched without a Windows shell wrapper.
	if runtime.GOOS == "windows" {
		nodePath, err := exec.LookPath("node.exe")
		if err != nil {
			return "", nil, fmt.Errorf("runtime 'node.exe' not found in PATH: %w", err)
		}
		nodeDir := filepath.Dir(nodePath)
		candidates := []string{
			filepath.Join(nodeDir, "node_modules", "npm", "bin", "npm-cli.js"),
			filepath.Join(nodeDir, "..", "node_modules", "npm", "bin", "npm-cli.js"),
		}
		for _, candidate := range candidates {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return nodePath, append([]string{candidate}, args...), nil
			}
		}
		return "", nil, fmt.Errorf("npm CLI JavaScript file not found next to %s", nodePath)
	}

	npmPath, err := exec.LookPath("npm")
	if err != nil {
		return "", nil, fmt.Errorf("runtime 'npm' not found in PATH: %w", err)
	}
	return npmPath, args, nil
}
