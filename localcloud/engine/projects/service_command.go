package projects

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/runtimes"
	"localcloud/engine/scanner"
)

type ServiceCommandPurpose string

const (
	ServiceCommandDev     ServiceCommandPurpose = "dev"
	ServiceCommandBuild   ServiceCommandPurpose = "build"
	ServiceCommandPreview ServiceCommandPurpose = "preview"
)

// ServiceEndpointResolution carries both consumer-specific endpoint values and
// their persisted binding keys. It is resolved before command compilation.
type ServiceEndpointResolution struct {
	BrowserURL            string
	ServerURL             string
	Bindings              []EndpointBinding
	APIMount              string
	StripPrefix           bool
	PublicationTarget     PublicationTarget
	BackendServiceID      string
	FrontendServiceID     string
	EndpointGeneration    int64
	PublicationGeneration int64
}

// RuntimeResolution is the selected executable for the current operation. The
// package-manager fields keep Windows npm invocation free of shell wrappers.
type RuntimeResolution struct {
	Source            RuntimeSource
	CatalogID         string
	Executable        string
	Args              []string
	PackageExecutable string
	PackageArgs       []string
	PreviewOutputPath string
	Lease             interface{ Release() }
	HostedPHP         *process.PreparedFrankenPHP
}

// CompileServiceCommand is the only dev/build/preview command authority. It
// re-reads bounded manifests and never invents argv from a filename suffix.
func CompileServiceCommand(
	projectID string,
	config ServiceConfig,
	purpose ServiceCommandPurpose,
	endpointResolution ServiceEndpointResolution,
	runtimeResolution RuntimeResolution,
) (process.CommandConfig, error) {
	if err := validateCompileInput(config, purpose, runtimeResolution); err != nil {
		return process.CommandConfig{}, err
	}
	manifest := scanner.ServiceManifest{}
	if config.Recipe != nil || scanner.HasSupportedManifest(config.RootDir) {
		readManifest, readErr := scanner.ReadServiceManifest(config.RootDir)
		if readErr != nil {
			return process.CommandConfig{}, fmt.Errorf("service %s manifest: %w", config.ServiceID, readErr)
		}
		manifest = readManifest
	}
	if err := validateManifestRuntime(config, manifest); err != nil {
		return process.CommandConfig{}, err
	}

	executable, args, env, err := compileCommandArgv(config, purpose, manifest, runtimeResolution)
	if err != nil {
		return process.CommandConfig{}, err
	}

	includeSecrets := purpose != ServiceCommandBuild || config.PreviewKind != PreviewKindStatic
	serviceEnv, redactValues, err := serviceEnvironment(projectID, config, includeSecrets)
	if err != nil {
		return process.CommandConfig{}, err
	}
	maps.Copy(env, serviceEnv)

	removeEnvKeys := make([]string, 0)
	if !includeSecrets {
		removeEnvKeys = redactValues
		redactValues = nil
	}

	ownedEnv, err := endpointEnvironment(config, endpointResolution)
	if err != nil {
		return process.CommandConfig{}, err
	}
	if runtimeResolution.Source == RuntimeSourceManaged {
		// Package scripts and shebangs must resolve the selected runtime too.
		ownedEnv["PATH"] = filepath.Dir(runtimeResolution.Executable)
		if path := os.Getenv("PATH"); path != "" {
			ownedEnv["PATH"] += string(os.PathListSeparator) + path
		}
		if config.Runtime == ServiceRuntimeGo && executable == runtimeResolution.Executable {
			ownedEnv["GOTOOLCHAIN"] = "local"
			ownedEnv["GOROOT"] = filepath.Dir(filepath.Dir(runtimeResolution.Executable))
		}
	}

	command := process.CommandConfig{
		Executable:     executable,
		Args:           args,
		WorkDir:        config.RootDir,
		Env:            env,
		OwnedEnv:       ownedEnv,
		RemoveEnvKeys:  removeEnvKeys,
		RedactValues:   redactValues,
		BindAddress:    config.BindAddress,
		MemoryMB:       config.MemoryMB,
		CPUCores:       config.CPUCores,
		TimeoutSeconds: 0,
	}
	if purpose == ServiceCommandDev || purpose == ServiceCommandPreview {
		command.Port = config.Port
	}
	if purpose == ServiceCommandBuild {
		command.TimeoutSeconds = 600
	}
	if runtimeResolution.HostedPHP != nil {
		p := runtimeResolution.HostedPHP
		maps.Copy(command.OwnedEnv, map[string]string{"APP_ENV": "production", "APP_DEBUG": "false", "PHPRC": p.RunDir, "PHP_INI_SCAN_DIR": p.RunDir, "XDG_CONFIG_HOME": p.RunDir, "XDG_DATA_HOME": p.RunDir})
		command.RemoveEnvKeys = append(command.RemoveEnvKeys, "FRANKENPHP_CONFIG", "PHP_INI", "CADDY_GLOBAL_OPTIONS", "SERVER_NAME", "APP_CONFIG_CACHE", "APP_ENV_FILE", "LD_PRELOAD", "LD_LIBRARY_PATH")
		command.BindAddress = "127.0.0.1"
	}
	command.Cleanup = func() {
		if runtimeResolution.HostedPHP != nil {
			runtimeResolution.HostedPHP.Cleanup()
		}
		if runtimeResolution.Lease != nil {
			runtimeResolution.Lease.Release()
		}
	}
	return command, nil
}

func validateCompileInput(config ServiceConfig, purpose ServiceCommandPurpose, runtimeResolution RuntimeResolution) error {
	switch purpose {
	case ServiceCommandDev, ServiceCommandBuild, ServiceCommandPreview:
	default:
		return fmt.Errorf("invalid command purpose %q", purpose)
	}
	if config.RuntimeKind == RuntimeKindDocker {
		return fmt.Errorf("service %s uses Docker and cannot compile a native command", config.ServiceID)
	}
	selection := config.RuntimeSelection
	if selection == nil {
		selection = &RuntimeSelectionConfig{Source: RuntimeSourceSystem}
	}
	if runtimeResolution.Source != selection.Source {
		return fmt.Errorf("service %s runtime resolution is %s but configuration selects %s; reload the service", config.ServiceID, runtimeResolution.Source, selection.Source)
	}
	if selection.Source == RuntimeSourceManaged && runtimeResolution.CatalogID != selection.CatalogID {
		return fmt.Errorf("service %s selected managed runtime %s but resolution is %s; reload the service", config.ServiceID, selection.CatalogID, runtimeResolution.CatalogID)
	}
	return nil
}

func validateManifestRuntime(config ServiceConfig, manifest scanner.ServiceManifest) error {
	if config.Recipe == nil && (manifest.Runtime == "" || config.Runtime == ServiceRuntimeCustom) {
		return nil
	}
	expected := string(config.Runtime)
	if config.Runtime == ServiceRuntimeBun {
		expected = "node"
	}
	if manifest.Runtime != expected {
		return fmt.Errorf("service %s manifest runtime changed from %s to %s; reload and review the service", config.ServiceID, expected, manifest.Runtime)
	}
	return nil
}

func compileCommandArgv(config ServiceConfig, purpose ServiceCommandPurpose, manifest scanner.ServiceManifest, runtimeResolution RuntimeResolution) (string, []string, map[string]string, error) {
	env := make(map[string]string)
	if config.Recipe != nil {
		switch config.Recipe.ID {
		case "node-package":
			return compileNodeRecipe(config, purpose, manifest, runtimeResolution)
		case "python":
			return compilePythonRecipe(config, purpose, manifest, runtimeResolution)
		case "php":
			return compilePHPRecipe(config, purpose, manifest, runtimeResolution)
		case "go":
			return compileGoRecipe(config, purpose, runtimeResolution)
		default:
			return "", nil, nil, fmt.Errorf("service %s uses unsupported recipe %q", config.ServiceID, config.Recipe.ID)
		}
	}

	command := customCommandForPurpose(config, purpose)
	if command == nil {
		return "", nil, nil, fmt.Errorf("service %s requires an explicit %s command; review its settings", config.ServiceID, purpose)
	}
	if err := validateCustomPackageScript(config, manifest, command); err != nil {
		return "", nil, nil, err
	}
	executable, args, err := resolveExplicitCommand(config.Runtime, runtimeResolution, command.Executable, command.Args)
	if err != nil {
		return "", nil, nil, err
	}
	return executable, args, env, nil
}

func validateCustomPackageScript(config ServiceConfig, manifest scanner.ServiceManifest, command *StructuredCommand) error {
	base := strings.ToLower(filepath.Base(command.Executable))
	if base != "npm" && base != "npm.cmd" && base != "bun" && base != "bun.exe" {
		return nil
	}
	if len(command.Args) < 2 || command.Args[0] != "run" {
		return nil
	}
	scriptName := command.Args[1]
	if _, exists := manifest.Scripts[scriptName]; !exists {
		return fmt.Errorf("service %s package script %q is missing; reload and select a valid script", config.ServiceID, scriptName)
	}
	return nil
}

func compileNodeRecipe(config ServiceConfig, purpose ServiceCommandPurpose, manifest scanner.ServiceManifest, runtimeResolution RuntimeResolution) (string, []string, map[string]string, error) {
	if manifest.Runtime != "node" {
		return "", nil, nil, fmt.Errorf("service %s node recipe no longer has a package manifest; reload and review it", config.ServiceID)
	}
	recipe := config.Recipe
	scriptName, err := recipeScript(recipe, purpose)
	if err != nil {
		return "", nil, nil, fmt.Errorf("service %s: %w", config.ServiceID, err)
	}
	if _, exists := manifest.Scripts[scriptName]; !exists {
		return "", nil, nil, fmt.Errorf("service %s package script %q is missing; reload and select a valid script", config.ServiceID, scriptName)
	}

	supportedServerFramework := map[string]bool{
		"vite": true, "next": true, "astro": true, "remix": true, "nuxt": true,
	}
	if purpose != ServiceCommandBuild && !supportedServerFramework[manifest.Framework] {
		return "", nil, nil, fmt.Errorf("service %s framework %q has no supported managed server recipe; use an explicit custom command", config.ServiceID, manifest.Framework)
	}
	if purpose == ServiceCommandPreview {
		buildScript, err := recipeScript(recipe, ServiceCommandBuild)
		if err != nil {
			return "", nil, nil, fmt.Errorf("service %s: %w", config.ServiceID, err)
		}
		if _, exists := manifest.Scripts[buildScript]; !exists {
			return "", nil, nil, fmt.Errorf("service %s package build script %q is missing; reload and select a valid script", config.ServiceID, buildScript)
		}
	}

	args := []string{"run", scriptName}
	if purpose != ServiceCommandBuild {
		args = process.BuildFrameworkArgs(manifest.Framework, config.Runtime != ServiceRuntimeBun, scriptName, config.Port)
		args = appendHostArgument(manifest.Framework, args, config.BindAddress)
	}
	executable, resolvedArgs, err := packageRuntimeCommand(runtimeResolution, args)
	if err != nil {
		return "", nil, nil, err
	}
	env := map[string]string{"NODE_ENV": "development"}
	if purpose != ServiceCommandDev {
		env["NODE_ENV"] = "production"
	}
	return executable, resolvedArgs, env, nil
}

func compilePythonRecipe(config ServiceConfig, purpose ServiceCommandPurpose, manifest scanner.ServiceManifest, runtimeResolution RuntimeResolution) (string, []string, map[string]string, error) {
	importTarget := strings.TrimSpace(config.Recipe.PythonImportTarget)
	if importTarget == "" {
		return "", nil, nil, fmt.Errorf("service %s Python recipe requires an explicit import target", config.ServiceID)
	}
	if manifest.Framework != "fastapi" && manifest.Framework != "flask" {
		return "", nil, nil, fmt.Errorf("service %s Python manifest changed to %q; reload and review the recipe", config.ServiceID, manifest.Framework)
	}
	if purpose == ServiceCommandBuild {
		return "", nil, nil, fmt.Errorf("service %s Python recipe has no build command", config.ServiceID)
	}
	executable, prefix, err := runtimeCommand(runtimeResolution)
	if err != nil {
		return "", nil, nil, err
	}
	var args []string
	env := make(map[string]string)
	switch {
	case manifest.Framework == "fastapi":
		args = append(prefix, "-m", "uvicorn", importTarget, "--host", "{host}", "--port", "{port}")
	case purpose == ServiceCommandDev:
		args = append(prefix, "-m", "flask", "run", "--host", "{host}", "--port", "{port}")
		env["FLASK_APP"] = importTarget
	default:
		args = append(prefix, "-m", "waitress", "--listen={host}:{port}", importTarget)
	}
	return executable, args, env, nil
}

func compilePHPRecipe(config ServiceConfig, purpose ServiceCommandPurpose, manifest scanner.ServiceManifest, runtimeResolution RuntimeResolution) (string, []string, map[string]string, error) {
	if purpose == ServiceCommandPreview && runtimeResolution.HostedPHP != nil {
		p := runtimeResolution.HostedPHP
		return p.Executable, []string{"run", "--config", p.ConfigPath, "--adapter", "caddyfile"}, map[string]string{}, nil
	}
	if purpose != ServiceCommandDev {
		return "", nil, nil, fmt.Errorf("service %s hosted PHP preview belongs to the classic-hosting phase", config.ServiceID)
	}
	documentRoot := strings.TrimSpace(config.Recipe.PHPDocumentRoot)
	if documentRoot == "" {
		return "", nil, nil, fmt.Errorf("service %s PHP recipe requires an explicit document root", config.ServiceID)
	}
	if !filepath.IsLocal(filepath.Clean(documentRoot)) {
		return "", nil, nil, fmt.Errorf("service %s PHP document root must stay inside the service root", config.ServiceID)
	}
	if manifest.Framework == "laravel" {
		if info, err := os.Stat(filepath.Join(config.RootDir, "public")); err != nil || !info.IsDir() {
			return "", nil, nil, fmt.Errorf("service %s Laravel public/ directory is required", config.ServiceID)
		}
	}
	root := filepath.Join(config.RootDir, filepath.FromSlash(documentRoot))
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", nil, nil, fmt.Errorf("service %s PHP document root %q does not exist", config.ServiceID, documentRoot)
	}
	executable, prefix, err := runtimeCommand(runtimeResolution)
	if err != nil {
		return "", nil, nil, err
	}
	args := append(prefix, "-S", "{host}:{port}", "-t", filepath.ToSlash(documentRoot))
	return executable, args, map[string]string{}, nil
}

func compileGoRecipe(config ServiceConfig, purpose ServiceCommandPurpose, runtimeResolution RuntimeResolution) (string, []string, map[string]string, error) {
	packageName := strings.TrimSpace(config.Recipe.GoPackage)
	if packageName == "" {
		return "", nil, nil, fmt.Errorf("service %s Go recipe requires a selected package", config.ServiceID)
	}
	if !filepath.IsLocal(filepath.FromSlash(packageName)) && packageName != "." {
		return "", nil, nil, fmt.Errorf("service %s Go package must stay inside the service root", config.ServiceID)
	}
	executable, prefix, err := runtimeCommand(runtimeResolution)
	if err != nil {
		return "", nil, nil, err
	}
	switch purpose {
	case ServiceCommandDev:
		return executable, append(prefix, "run", packageName), map[string]string{}, nil
	case ServiceCommandBuild:
		outputPath, err := applicationOwnedExecutable(runtimeResolution.PreviewOutputPath)
		if err != nil {
			return "", nil, nil, fmt.Errorf("service %s: %w", config.ServiceID, err)
		}
		return executable, append(prefix, "build", "-o", outputPath, packageName), map[string]string{}, nil
	default:
		outputPath, err := applicationOwnedExecutable(runtimeResolution.PreviewOutputPath)
		if err != nil {
			return "", nil, nil, fmt.Errorf("service %s: %w", config.ServiceID, err)
		}
		info, statErr := os.Stat(outputPath)
		if statErr != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode()&0111 == 0 {
			return "", nil, nil, fmt.Errorf("service %s preview executable %s is missing or not executable; build it first", config.ServiceID, outputPath)
		}
		return outputPath, nil, map[string]string{}, nil
	}
}

func recipeScript(recipe *RecipeConfig, purpose ServiceCommandPurpose) (string, error) {
	switch purpose {
	case ServiceCommandDev:
		if recipe.DevScript == "" {
			return "", fmt.Errorf("dev script is required")
		}
		return recipe.DevScript, nil
	case ServiceCommandBuild:
		if recipe.BuildScript == "" {
			return "", fmt.Errorf("build script is required")
		}
		return recipe.BuildScript, nil
	case ServiceCommandPreview:
		if recipe.PreviewScript == "" {
			return "", fmt.Errorf("production preview script is required")
		}
		return recipe.PreviewScript, nil
	default:
		return "", fmt.Errorf("invalid purpose %q", purpose)
	}
}

func customCommandForPurpose(config ServiceConfig, purpose ServiceCommandPurpose) *StructuredCommand {
	switch purpose {
	case ServiceCommandDev:
		return config.DevCommand
	case ServiceCommandBuild:
		return config.BuildCommand
	case ServiceCommandPreview:
		return config.PreviewCommand
	default:
		return nil
	}
}

func resolveExplicitCommand(serviceRuntime ServiceRuntime, resolution RuntimeResolution, executable string, args []string) (string, []string, error) {
	base := strings.ToLower(filepath.Base(executable))
	switch serviceRuntime {
	case ServiceRuntimeNode:
		if base == "node" || base == "node.exe" {
			return runtimeCommand(resolution, args...)
		}
		if base == "npm" || base == "npm.cmd" {
			return packageRuntimeCommand(resolution, args)
		}
	case ServiceRuntimeBun:
		if base == "bun" || base == "bun.exe" {
			return packageRuntimeCommand(resolution, args)
		}
	case ServiceRuntimePython:
		if base == "python" || base == "python3" || base == "python.exe" {
			return runtimeCommand(resolution, args...)
		}
	case ServiceRuntimeGo:
		if base == "go" || base == "go.exe" {
			return runtimeCommand(resolution, args...)
		}
	case ServiceRuntimePHP:
		if base == "php" || base == "php.exe" {
			return runtimeCommand(resolution, args...)
		}
	case ServiceRuntimeCustom:
		if (base == "npm" || base == "npm.cmd") && resolution.PackageExecutable != "" {
			return packageRuntimeCommand(resolution, args)
		}
	}
	return executable, append([]string(nil), args...), nil
}

func packageRuntimeCommand(resolution RuntimeResolution, args []string) (string, []string, error) {
	if resolution.PackageExecutable == "" {
		return "", nil, fmt.Errorf("selected package-manager runtime is not resolved")
	}
	return resolution.PackageExecutable, append(append([]string(nil), resolution.PackageArgs...), args...), nil
}

func runtimeCommand(resolution RuntimeResolution, args ...string) (string, []string, error) {
	if resolution.Executable == "" {
		return "", nil, fmt.Errorf("selected runtime executable is not resolved")
	}
	argv := make([]string, 0, len(resolution.Args)+len(args))
	argv = append(argv, resolution.Args...)
	return resolution.Executable, append(argv, args...), nil
}

func applicationOwnedExecutable(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("application-owned preview executable path is required")
	}
	cleanPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid preview executable path: %w", err)
	}
	storageRoot, err := core.GetStorageDir()
	if err != nil {
		return "", fmt.Errorf("resolve application storage: %w", err)
	}
	storageRoot, err = filepath.Abs(storageRoot)
	if err != nil {
		return "", fmt.Errorf("invalid application storage: %w", err)
	}
	if cleanPath == storageRoot || !strings.HasPrefix(cleanPath+string(os.PathSeparator), storageRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("preview executable must stay inside application storage")
	}
	return cleanPath, nil
}

func appendHostArgument(framework string, args []string, host string) []string {
	if host == "" {
		host = "127.0.0.1"
	}
	switch framework {
	case "vite", "astro", "nuxt":
		return append(args, "--host", host)
	case "next":
		return append(args, "--hostname", host)
	default:
		return args
	}
}

func endpointEnvironment(config ServiceConfig, endpoint ServiceEndpointResolution) (map[string]string, error) {
	if config.Role != ServiceRoleFrontend || len(endpoint.Bindings) == 0 {
		return map[string]string{}, nil
	}
	owned := make(map[string]string, len(endpoint.Bindings))
	for _, binding := range endpoint.Bindings {
		value := endpoint.BrowserURL
		if binding.Consumer == EndpointConsumerServer {
			value = endpoint.ServerURL
		}
		if value == "" {
			return nil, fmt.Errorf("service %s %s endpoint binding %s is not resolved", config.ServiceID, binding.Consumer, binding.EnvKey)
		}
		owned[binding.EnvKey] = value
	}
	return owned, nil
}

// ResolveServiceRuntime resolves the selected executable without silently falling back.
func ResolveServiceRuntime(ctx context.Context, config ServiceConfig) (RuntimeResolution, error) {
	if config.RuntimeSelection != nil && config.RuntimeSelection.Source == RuntimeSourceManaged {
		catalogID := config.RuntimeSelection.CatalogID
		if catalogID == "" {
			return RuntimeResolution{}, fmt.Errorf("runtime_missing: managed runtime selection requires catalogID")
		}
		entry, err := runtimes.LookupCatalog(catalogID)
		if err != nil {
			return RuntimeResolution{}, err
		}
		product := string(config.Runtime)
		if config.Runtime == ServiceRuntimePHP && config.Recipe != nil && config.Recipe.ID == "php" {
			product = "frankenphp"
		}
		if entry.Product != product || !entry.IsSupportedOnHost() {
			return RuntimeResolution{}, fmt.Errorf("runtime %s is incompatible with %s on this host", catalogID, product)
		}
		mgr, err := runtimes.GetDefaultManager()
		if err != nil {
			return RuntimeResolution{}, err
		}
		lease, err := mgr.AcquireRuntimeLease(catalogID)
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution := RuntimeResolution{
			Source:            RuntimeSourceManaged,
			CatalogID:         catalogID,
			Executable:        lease.Executable(),
			PackageExecutable: lease.PackageExecutable(),
			Lease:             lease,
		}
		if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(resolution.PackageExecutable), "npm-cli.js") {
			resolution.PackageArgs = []string{resolution.PackageExecutable}
			resolution.PackageExecutable = resolution.Executable
		}
		return resolution, nil
	}
	resolution := RuntimeResolution{Source: RuntimeSourceSystem}
	switch config.Runtime {
	case ServiceRuntimeNode:
		nodePath, nodeArgs, err := process.ResolveRuntimeCommand(ctx, "node", nil)
		if err != nil {
			return RuntimeResolution{}, err
		}
		npmPath, npmArgs, err := process.ResolveRuntimeCommand(ctx, "npm", nil)
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution.Executable, resolution.Args = nodePath, nodeArgs
		resolution.PackageExecutable, resolution.PackageArgs = npmPath, npmArgs
	case ServiceRuntimeBun:
		bunPath, bunArgs, err := process.ResolveRuntimeCommand(ctx, "bun", nil)
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution.Executable, resolution.Args = bunPath, bunArgs
		resolution.PackageExecutable, resolution.PackageArgs = bunPath, bunArgs
	case ServiceRuntimePython:
		pythonPath, err := lookupRuntime("python", "python3")
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution.Executable = pythonPath
	case ServiceRuntimeGo:
		goPath, err := lookupRuntime("go")
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution.Executable = goPath
	case ServiceRuntimePHP:
		phpPath, err := lookupRuntime("php")
		if err != nil {
			return RuntimeResolution{}, err
		}
		resolution.Executable = phpPath
	case ServiceRuntimeCustom:
		return resolution, nil
	default:
		return RuntimeResolution{}, fmt.Errorf("unsupported runtime %q", config.Runtime)
	}
	return resolution, nil
}

func lookupRuntime(names ...string) (string, error) {
	for _, name := range names {
		if runtime.GOOS == "windows" && !strings.HasSuffix(name, ".exe") {
			name += ".exe"
		}
		path, err := exec.LookPath(name)
		if err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("runtime %q not found in PATH", names[0])
}

func ProbePythonRuntimeForService(ctx context.Context, config ServiceConfig, resolution RuntimeResolution, purpose ServiceCommandPurpose) error {
	manifest, err := scanner.ReadServiceManifest(config.RootDir)
	if err != nil {
		return fmt.Errorf("service %s manifest: %w", config.ServiceID, err)
	}
	var modules []string
	switch {
	case manifest.Framework == "fastapi":
		modules = []string{"fastapi", "uvicorn"}
	case manifest.Framework == "flask" && purpose == ServiceCommandPreview:
		modules = []string{"flask", "waitress"}
	case manifest.Framework == "flask":
		modules = []string{"flask"}
	default:
		return fmt.Errorf("service %s Python manifest is not a supported FastAPI or Flask recipe", config.ServiceID)
	}
	for _, module := range modules {
		if err := ProbePythonRuntime(ctx, resolution.Executable, module); err != nil {
			return fmt.Errorf("service %s selected Python environment is missing module %s: %w", config.ServiceID, module, err)
		}
	}
	return nil
}

func ProbePythonRuntime(ctx context.Context, executable, module string) error {
	if executable == "" {
		return fmt.Errorf("selected Python executable is not resolved")
	}
	if module != "fastapi" && module != "uvicorn" && module != "flask" && module != "waitress" {
		return fmt.Errorf("unsupported Python runtime module %q", module)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, executable, "-c", "import "+module)
	cmd.WaitDelay = time.Second
	output := &boundedProbeOutput{limit: 4096}
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := cmd.Wait(); err != nil {
		if probeCtx.Err() != nil {
			return probeCtx.Err()
		}
		if len(output.data) != 0 {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output.data)))
		}
		return err
	}
	return nil
}

type boundedProbeOutput struct {
	limit int
	data  []byte
}

func (output *boundedProbeOutput) Write(data []byte) (int, error) {
	if remaining := output.limit - len(output.data); remaining > 0 {
		output.data = append(output.data, data[:min(remaining, len(data))]...)
	}
	return len(data), nil
}
