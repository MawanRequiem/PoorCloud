package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/process"
)

// ponytail: one struct, one function, zero external deps. All stdlib.

// ScanResult represents the parsed result of scanning a project directory.
type ScanResult struct {
	Name                string            `json:"name"`
	Version             string            `json:"version"`
	Scripts             map[string]string `json:"scripts"`
	Dependencies        map[string]string `json:"dependencies"`
	DevCommand          string            `json:"devCommand"`
	DefaultPort         int               `json:"defaultPort"`
	Framework           string            `json:"framework"`
	ManifestFingerprint string            `json:"manifestFingerprint"`
	HasNode             bool              `json:"hasNode"`
	NodeVersion         string            `json:"nodeVersion"`
	HasBun              bool              `json:"hasBun"`
	BunVersion          string            `json:"bunVersion"`
	ProjectPath         string            `json:"projectPath"`
	cacheUse            uint64
}

// ServiceCommand is a shell-free command description returned by application
// discovery. The process package is responsible for validation and execution.
type ServiceCommand struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args,omitempty"`
}

// ServiceCandidate describes one detected web service without starting it.
// It intentionally contains no credentials or live process state.
type ServiceCandidate struct {
	ServiceID      string           `json:"serviceID"`
	Role           string           `json:"role"`
	RootDir        string           `json:"rootDir"`
	Runtime        string           `json:"runtime"`
	Framework      string           `json:"framework,omitempty"`
	DevCommand     *ServiceCommand  `json:"devCommand,omitempty"`
	BuildCommand   *ServiceCommand  `json:"buildCommand,omitempty"`
	PreviewCommand *ServiceCommand  `json:"previewCommand,omitempty"`
	PreviewKind    string           `json:"previewKind,omitempty"`
	Port           int              `json:"port"`
	OutputDir      string           `json:"outputDir,omitempty"`
	Recipe         *RecipeCandidate `json:"recipe,omitempty"`
}

// RecipeCandidate is discovery's proposal for the persisted R02 recipe. It is
// metadata only; command argv is compiled again from the current manifest.
type RecipeCandidate struct {
	ID                 string `json:"id"`
	DevScript          string `json:"devScript,omitempty"`
	BuildScript        string `json:"buildScript,omitempty"`
	PreviewScript      string `json:"previewScript,omitempty"`
	PythonImportTarget string `json:"pythonImportTarget,omitempty"`
	PHPDocumentRoot    string `json:"phpDocumentRoot,omitempty"`
	PHPEntryPoint      string `json:"phpEntryPoint,omitempty"`
	GoPackage          string `json:"goPackage,omitempty"`
}

// ServiceManifest is a bounded, manifest-only snapshot used before command
// execution. It never contains live process state or credentials.
type ServiceManifest struct {
	Runtime     string
	Framework   string
	Scripts     map[string]string
	Fingerprint string
}

// ApplicationScanResult is the bounded, manifest-only result of scanning a
// project or a small frontend/backend monorepo.
type ApplicationScanResult struct {
	Name     string             `json:"name"`
	RootDir  string             `json:"rootDir"`
	Services []ServiceCandidate `json:"services"`
}

// rawPackage is used only internally for JSON unmarshalling.
type rawPackage struct {
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

type rawComposer struct {
	Name       string                     `json:"name"`
	Require    map[string]string          `json:"require"`
	RequireDev map[string]string          `json:"require-dev"`
	Scripts    map[string]json.RawMessage `json:"scripts"`
}

var (
	scanCache    = make(map[string]ScanResult)
	scanCacheMu  sync.Mutex
	scanCacheUse uint64

	runtimeCache struct {
		hasNode     bool
		nodeVersion string
		hasBun      bool
		bunVersion  string
		syncOnce    sync.Once
	}
)

const (
	maxManifestBytes = 1024 * 1024
	maxLockfileBytes = 8 * 1024 * 1024
	maxScanCache     = 64
)

func readBoundedFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is %d bytes; maximum is %d", path, info.Size(), limit)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds the %d byte limit", path, limit)
	}
	return data, nil
}

func packageFingerprint(root string, packageData []byte) (string, error) {
	digest := sha256.New()
	writeFingerprintPart(digest, "package.json", packageData)
	for _, name := range []string{
		"package-lock.json", "npm-shrinkwrap.json", "bun.lock", "bun.lockb",
	} {
		data, err := readBoundedFile(filepath.Join(root, name), maxLockfileBytes)
		if err == nil {
			writeFingerprintPart(digest, name, data)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("read %s: %w", name, err)
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func manifestFingerprint(root string, required string, optional []string, limit int64) (string, []byte, error) {
	requiredData, err := readBoundedFile(filepath.Join(root, required), maxManifestBytes)
	if err != nil {
		return "", nil, err
	}
	digest := sha256.New()
	writeFingerprintPart(digest, required, requiredData)
	names := append([]string(nil), optional...)
	sort.Strings(names)
	for _, name := range names {
		data, err := readBoundedFile(filepath.Join(root, name), limit)
		if err == nil {
			writeFingerprintPart(digest, name, data)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", nil, fmt.Errorf("read %s: %w", name, err)
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), requiredData, nil
}

func writeFingerprintPart(digest io.Writer, name string, data []byte) {
	_, _ = fmt.Fprintf(digest, "%s\x00%d\x00", name, len(data))
	_, _ = digest.Write(data)
}

// ScanProject reads package.json from folderPath, detects framework, port, and runtimes.
// ponytail: in-memory cache reuses results if package.json hasn't changed.
func ScanProject(folderPath string) (*ScanResult, error) {
	result, err := scanPackageManifest(folderPath)
	if err != nil {
		return nil, err
	}
	runtimeCache.syncOnce.Do(sniffRuntimes)
	result.HasNode, result.NodeVersion = runtimeCache.hasNode, runtimeCache.nodeVersion
	result.HasBun, result.BunVersion = runtimeCache.hasBun, runtimeCache.bunVersion
	return result, nil
}

func scanPackageManifest(folderPath string) (*ScanResult, error) {
	pkgPath := filepath.Join(folderPath, "package.json")
	data, err := readBoundedFile(pkgPath, maxManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("cannot read package.json: %w", err)
	}
	fingerprint, err := packageFingerprint(folderPath, data)
	if err != nil {
		return nil, err
	}
	cacheKey := folderPath + "\x00" + fingerprint
	scanCacheMu.Lock()
	if cached, ok := scanCache[cacheKey]; ok {
		clone := cloneScanResult(cached)
		scanCacheMu.Unlock()
		return &clone, nil
	}
	scanCacheMu.Unlock()

	var raw rawPackage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid package.json: %w", err)
	}

	// Merge dependencies and devDependencies
	allDeps := make(map[string]string)
	for k, v := range raw.Dependencies {
		allDeps[k] = v
	}
	for k, v := range raw.DevDependencies {
		allDeps[k] = v
	}

	framework := detectFramework(allDeps)
	devCommand := detectDevCommand(raw.Scripts)
	defaultPort := detectDefaultPort(devCommand, raw.Scripts, framework)

	result := &ScanResult{
		Name:                raw.Name,
		Version:             raw.Version,
		Scripts:             raw.Scripts,
		Dependencies:        allDeps,
		DevCommand:          devCommand,
		DefaultPort:         defaultPort,
		Framework:           framework,
		ManifestFingerprint: fingerprint,
		ProjectPath:         folderPath,
	}

	storeScanResult(cacheKey, *result)

	return result, nil
}

func storeScanResult(key string, result ScanResult) {
	scanCacheMu.Lock()
	defer scanCacheMu.Unlock()
	if _, exists := scanCache[key]; !exists {
		if len(scanCache) >= maxScanCache {
			var oldestKey string
			var oldestUse uint64
			for key, value := range scanCache {
				if oldestKey == "" || value.cacheUse < oldestUse {
					oldestKey, oldestUse = key, value.cacheUse
				}
			}
			delete(scanCache, oldestKey)
		}
		scanCacheUse++
		result.cacheUse = scanCacheUse
		scanCache[key] = result
	}
}

func cloneScanResult(result ScanResult) ScanResult {
	result.Scripts = maps.Clone(result.Scripts)
	result.Dependencies = maps.Clone(result.Dependencies)
	result.cacheUse = 0
	return result
}

// ScanApplication discovers at most one standalone service or one frontend
// plus one backend. It reads a fixed set of manifests and never executes a
// project script, imports application code, or recursively walks user files.
func ScanApplication(folderPath string) (*ApplicationScanResult, error) {
	if err := core.ValidatePath(folderPath); err != nil {
		return nil, err
	}
	folderPath, err := filepath.EvalSymlinks(folderPath)
	if err != nil {
		return nil, err
	}
	folderPath, err = filepath.Abs(folderPath)
	if err != nil {
		return nil, err
	}
	roots, err := discoverServiceRoots(folderPath)
	if err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("no supported service manifest found in %s", folderPath)
	}
	if len(roots) > 2 {
		return nil, fmt.Errorf("application scan found %d service roots; at most two are supported", len(roots))
	}

	result := &ApplicationScanResult{RootDir: folderPath, Name: filepath.Base(folderPath)}
	candidates := make([]ServiceCandidate, 0, len(roots))
	for _, root := range roots {
		candidate, err := scanServiceCandidate(root)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	// A root web frontend paired with a detected backend is the common
	// monorepo shape. Make that role explicit before IDs are assigned.
	if len(candidates) == 2 {
		frontendCount, backendCount := 0, 0
		for _, candidate := range candidates {
			if candidate.Role == "frontend" {
				frontendCount++
			}
			if candidate.Role == "backend" {
				backendCount++
			}
		}
		if frontendCount == 0 && backendCount == 1 {
			for i := range candidates {
				if candidates[i].Role == "web" {
					candidates[i].Role = "frontend"
				}
			}
		}
	}
	usedIDs := make(map[string]struct{}, len(roots))
	for _, candidate := range candidates {
		candidate.ServiceID = uniqueServiceID(candidate, usedIDs)
		usedIDs[candidate.ServiceID] = struct{}{}
		result.Services = append(result.Services, candidate)
	}

	if len(result.Services) == 2 {
		roles := map[string]int{}
		for _, service := range result.Services {
			roles[service.Role]++
		}
		if roles["frontend"] > 1 || roles["backend"] > 1 {
			return nil, fmt.Errorf("application must contain at most one frontend and one backend service")
		}
		// Two generic web services are ambiguous and should be configured
		// explicitly rather than silently choosing one as the frontend.
		if roles["web"] == 2 {
			return nil, fmt.Errorf("two web services found; assign frontend/backend roles explicitly")
		}
	}
	return result, nil
}

var applicationServiceDirs = []string{
	"frontend", "web", "client", "backend", "api", "server",
	filepath.Join("apps", "frontend"), filepath.Join("apps", "backend"),
}

func discoverServiceRoots(root string) ([]string, error) {
	rootManifest := hasSupportedManifest(root)
	children := make([]string, 0, len(applicationServiceDirs))
	seen := make(map[string]struct{})
	for _, relative := range applicationServiceDirs {
		candidate := filepath.Join(root, relative)
		canonical, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		if !isSafeServiceDirectory(candidate) || !hasSupportedManifest(candidate) {
			continue
		}
		seen[canonical] = struct{}{}
		children = append(children, candidate)
	}
	if len(children) >= 2 {
		return children, nil
	}
	if rootManifest {
		roots := []string{root}
		roots = append(roots, children...)
		return roots, nil
	}
	return children, nil
}

func hasSupportedManifest(dir string) bool {
	for _, name := range []string{"package.json", "composer.json", "pyproject.toml", "requirements.txt", "go.mod"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// HasSupportedManifest reports whether the fixed manifest set is present. It
// performs no parsing and is used only to distinguish an explicit custom
// command without a project manifest from a corrupt manifest.
func HasSupportedManifest(dir string) bool {
	return hasSupportedManifest(dir)
}

func isSafeServiceDirectory(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

// Laravel ships a package.json for frontend assets, not for the PHP server.
func selectComposer(root string) (ServiceCandidate, bool, error) {
	candidate, found, err := scanComposerCandidate(root)
	if err != nil || !found || candidate.Framework == "laravel" {
		return candidate, found, err
	}
	if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
		return ServiceCandidate{}, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return ServiceCandidate{}, false, err
	}
	return candidate, true, nil
}

func scanServiceCandidate(root string) (ServiceCandidate, error) {
	if candidate, ok, err := selectComposer(root); err != nil || ok {
		return candidate, err
	}
	if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
		return scanPackageCandidate(root)
	}
	if candidate, ok, err := scanPythonCandidate(root); err != nil || ok {
		return candidate, err
	}
	if candidate, ok, err := scanGoCandidate(root); err != nil || ok {
		return candidate, err
	}
	return ServiceCandidate{}, fmt.Errorf("no readable supported manifest found in %s", root)
}

func scanPackageCandidate(root string) (ServiceCandidate, error) {
	result, err := scanPackageManifest(root)
	if err != nil {
		return ServiceCandidate{}, err
	}
	role := inferServiceRole(filepath.Base(root), result.Framework)
	runtimeName := "node"
	// The runtime value describes Node, while package scripts must be launched
	// through npm. `node run <script>` is not a valid package-script command.
	commandRuntime := "npm"
	dev := commandForPackageScript(commandRuntime, result.Scripts, result.DevCommand)
	if dev != nil {
		dev = PackageServiceCommand(commandRuntime, result.Framework, result.DevCommand)
	}
	build := commandForPackageScript(commandRuntime, result.Scripts, "build")
	previewName := ""
	for _, name := range []string{"preview", "start"} {
		if _, ok := result.Scripts[name]; ok {
			previewName = name
			break
		}
	}
	preview := commandForPackageScript(commandRuntime, result.Scripts, previewName)
	if preview != nil {
		preview = PackageServiceCommand(commandRuntime, result.Framework, previewName)
	}
	previewKind := "command"
	outputDir := ""
	// A frontend role describes routing, not whether its build is static.
	// Next/Nuxt/server applications need a running preview unless an explicit
	// static export is configured by the user.
	if result.Framework == "vite" || result.Framework == "astro" || result.Framework == "cra" {
		outputDir = "dist"
		if result.Framework == "cra" {
			outputDir = "build"
		}
		previewKind = "static"
	}
	var recipe *RecipeCandidate
	if SupportsNodeServerRecipe(result.Framework) {
		recipe = &RecipeCandidate{ID: "node-package", DevScript: result.DevCommand}
		if build != nil {
			recipe.BuildScript = "build"
		}
		recipe.PreviewScript = previewName
	}
	return ServiceCandidate{
		RootDir: root, Role: role, Runtime: runtimeName, Framework: result.Framework,
		DevCommand: dev, BuildCommand: build, PreviewCommand: preview,
		PreviewKind: previewKind, Port: result.DefaultPort, OutputDir: outputDir,
		Recipe: recipe,
	}, nil
}

// SupportsNodeServerRecipe reports whether we can supply the server's port and bind arguments.
func SupportsNodeServerRecipe(framework string) bool {
	switch framework {
	case "vite", "next", "astro", "remix", "nuxt":
		return true
	}
	return false
}

func commandForPackageScript(runtimeName string, scripts map[string]string, scriptName string) *ServiceCommand {
	if scriptName == "" {
		return nil
	}
	if _, ok := scripts[scriptName]; !ok {
		return nil
	}
	return &ServiceCommand{Executable: runtimeName, Args: []string{"run", scriptName}}
}

// PackageServiceCommand creates a managed package-script recipe without
// executing or parsing the script. Keep port and bind placeholders until
// launch so changing a saved service's port does not leave stale CLI flags.
// Build scripts deliberately use commandForPackageScript without server flags.
func PackageServiceCommand(runtimeName, framework, scriptName string) *ServiceCommand {
	if runtimeName == "node" {
		runtimeName = "npm"
	}
	args := process.BuildFrameworkArgs(framework, runtimeName != "bun", scriptName, 0)
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--port" || args[i] == "-p" {
			args[i+1] = "{port}"
		}
	}
	switch framework {
	case "vite", "astro", "nuxt":
		args = append(args, "--host", "{host}")
	case "next":
		args = append(args, "--hostname", "{host}")
	}
	return &ServiceCommand{Executable: runtimeName, Args: args}
}

func scanComposerCandidate(root string) (ServiceCandidate, bool, error) {
	_, data, err := manifestFingerprint(root, "composer.json", []string{"composer.lock"}, maxLockfileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return ServiceCandidate{}, false, nil
	}
	if err != nil {
		return ServiceCandidate{}, true, fmt.Errorf("cannot read composer.json: %w", err)
	}
	var raw rawComposer
	if err := json.Unmarshal(data, &raw); err != nil {
		return ServiceCandidate{}, true, fmt.Errorf("invalid composer.json: %w", err)
	}
	if err := validateComposerScripts(raw.Scripts); err != nil {
		return ServiceCandidate{}, true, err
	}
	deps := make(map[string]string, len(raw.Require)+len(raw.RequireDev))
	for key, value := range raw.Require {
		deps[key] = value
	}
	for key, value := range raw.RequireDev {
		deps[key] = value
	}
	framework := "php"
	if _, ok := deps["laravel/framework"]; ok {
		framework = "laravel"
	}
	role := inferServiceRole(filepath.Base(root), framework)
	var recipe *RecipeCandidate
	if framework == "laravel" {
		if info, statErr := os.Stat(filepath.Join(root, "public")); statErr == nil && info.IsDir() {
			recipe = &RecipeCandidate{ID: "php", PHPDocumentRoot: "public", PHPEntryPoint: "index.php"}
		}
	}
	return ServiceCandidate{
		RootDir: root, Role: role, Runtime: "php", Framework: framework,
		PreviewKind: "command", Port: 8000, Recipe: recipe,
	}, true, nil
}

func scanPythonCandidate(root string) (ServiceCandidate, bool, error) {
	pyproject, pyprojectErr := readBoundedFile(filepath.Join(root, "pyproject.toml"), maxManifestBytes)
	requirements, requirementsErr := readBoundedFile(filepath.Join(root, "requirements.txt"), maxManifestBytes)
	if errors.Is(pyprojectErr, os.ErrNotExist) && errors.Is(requirementsErr, os.ErrNotExist) {
		return ServiceCandidate{}, false, nil
	}
	if pyprojectErr != nil && !errors.Is(pyprojectErr, os.ErrNotExist) {
		return ServiceCandidate{}, true, fmt.Errorf("cannot read pyproject.toml: %w", pyprojectErr)
	}
	if requirementsErr != nil && !errors.Is(requirementsErr, os.ErrNotExist) {
		return ServiceCandidate{}, true, fmt.Errorf("cannot read requirements.txt: %w", requirementsErr)
	}
	digest := sha256.New()
	if pyproject != nil {
		writeFingerprintPart(digest, "pyproject.toml", pyproject)
	}
	if requirements != nil {
		writeFingerprintPart(digest, "requirements.txt", requirements)
	}
	for _, name := range []string{"uv.lock", "poetry.lock", "Pipfile.lock"} {
		data, err := readBoundedFile(filepath.Join(root, name), maxLockfileBytes)
		if err == nil {
			writeFingerprintPart(digest, name, data)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return ServiceCandidate{}, true, fmt.Errorf("read %s: %w", name, err)
		}
	}
	text := strings.ToLower(string(pyproject) + "\n" + string(requirements))
	framework := "python"
	if strings.Contains(text, "flask") {
		framework = "flask"
	} else if strings.Contains(text, "fastapi") {
		framework = "fastapi"
	}
	return ServiceCandidate{
		RootDir: root, Role: inferServiceRole(filepath.Base(root), framework),
		Runtime: "python", Framework: framework, PreviewKind: "command", Port: 8000,
	}, true, nil
}

func scanGoCandidate(root string) (ServiceCandidate, bool, error) {
	_, data, err := manifestFingerprint(root, "go.mod", []string{"go.sum"}, maxLockfileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return ServiceCandidate{}, false, nil
	}
	if err != nil {
		return ServiceCandidate{}, true, fmt.Errorf("cannot read go.mod: %w", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "module ") {
		return ServiceCandidate{}, true, fmt.Errorf("invalid go.mod in %s", root)
	}
	return ServiceCandidate{
		RootDir: root, Role: inferServiceRole(filepath.Base(root), "go"),
		Runtime: "go", Framework: "go", PreviewKind: "command", Port: 8080,
		Recipe: &RecipeCandidate{ID: "go", GoPackage: "."},
	}, true, nil
}

func validateComposerScripts(scripts map[string]json.RawMessage) error {
	names := make([]string, 0, len(scripts))
	for name := range scripts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var command string
		if err := json.Unmarshal(scripts[name], &command); err == nil {
			continue
		}
		var commands []json.RawMessage
		if err := json.Unmarshal(scripts[name], &commands); err != nil {
			return fmt.Errorf("invalid composer.json scripts.%s: script must be a string or array of strings", name)
		}
		for _, item := range commands {
			var part string
			if err := json.Unmarshal(item, &part); err != nil {
				return fmt.Errorf("invalid composer.json scripts.%s: script arrays may contain only strings", name)
			}
		}
	}
	return nil
}

// ReadServiceManifest re-reads the bounded source manifest immediately before
// command compilation. It parses metadata only and never executes project code.
func ReadServiceManifest(root string) (ServiceManifest, error) {
	if err := core.ValidatePath(root); err != nil {
		return ServiceManifest{}, err
	}
	if candidate, ok, err := selectComposer(root); err != nil {
		return ServiceManifest{}, err
	} else if ok {
		return ServiceManifest{Runtime: candidate.Runtime, Framework: candidate.Framework}, nil
	}
	if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
		result, err := ScanProject(root)
		if err != nil {
			return ServiceManifest{}, err
		}
		return ServiceManifest{Runtime: "node", Framework: result.Framework, Scripts: maps.Clone(result.Scripts), Fingerprint: result.ManifestFingerprint}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return ServiceManifest{}, err
	}
	if candidate, ok, err := scanPythonCandidate(root); err != nil {
		return ServiceManifest{}, err
	} else if ok {
		return ServiceManifest{Runtime: candidate.Runtime, Framework: candidate.Framework}, nil
	}
	if candidate, ok, err := scanGoCandidate(root); err != nil {
		return ServiceManifest{}, err
	} else if ok {
		return ServiceManifest{Runtime: candidate.Runtime, Framework: candidate.Framework}, nil
	}
	return ServiceManifest{}, fmt.Errorf("no readable supported manifest found in %s", root)
}

func inferServiceRole(directoryName, framework string) string {
	name := strings.ToLower(directoryName)
	if name == "frontend" || name == "web" || name == "client" || name == "ui" {
		return "frontend"
	}
	if name == "backend" || name == "api" || name == "server" {
		return "backend"
	}
	if framework == "express" || framework == "fastify" || framework == "nest" || framework == "fastapi" || framework == "flask" {
		return "backend"
	}
	return "web"
}

func uniqueServiceID(candidate ServiceCandidate, used map[string]struct{}) string {
	base := strings.ToLower(filepath.Base(candidate.RootDir))
	base = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(base, "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "service"
	}
	if candidate.Role != "web" {
		base += "-" + candidate.Role
	}
	if _, exists := used[base]; !exists {
		return base
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", base, i)
		if _, exists := used[id]; !exists {
			return id
		}
	}
}

// ResetRuntimeCache clears the cached runtime detection so it re-runs on next scan.
func ResetRuntimeCache() {
	runtimeCache.syncOnce = sync.Once{}
}

func sniffRuntimes() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	nodeCmd := exec.CommandContext(ctx, "node", "-v")
	if out, err := nodeCmd.CombinedOutput(); err == nil {
		runtimeCache.hasNode = true
		runtimeCache.nodeVersion = cleanVersion(string(out))
	}

	bunCmd := exec.CommandContext(ctx, "bun", "-v")
	if out, err := bunCmd.CombinedOutput(); err == nil {
		runtimeCache.hasBun = true
		runtimeCache.bunVersion = cleanVersion(string(out))
	} else if storageDir, err := core.GetStorageDir(); err == nil && storageDir != "" {
		bunPath := filepath.Join(storageDir, "runtimes", "bun")
		if runtime.GOOS == "windows" {
			bunPath += ".exe"
		}
		if info, err := os.Stat(bunPath); err == nil && info.Size() > 0 {
			managedBunCmd := exec.CommandContext(ctx, bunPath, "-v")
			if out, err := managedBunCmd.CombinedOutput(); err == nil {
				runtimeCache.hasBun = true
				runtimeCache.bunVersion = cleanVersion(string(out))
			}
		}
	}
}

func cleanVersion(s string) string {
	v := regexp.MustCompile(`v?\d+\.\d+\.\d+`).FindString(s)
	if v != "" && v[0] != 'v' {
		v = "v" + v
	}
	return v
}

func detectFramework(deps map[string]string) string {
	frameworkMap := []struct {
		dep  string
		name string
	}{
		{"next", "next"},
		{"vite", "vite"},
		{"nuxt", "nuxt"},
		{"astro", "astro"},
		{"@remix-run/dev", "remix"},
		{"@nestjs/core", "nest"},
		{"express", "express"},
		{"fastify", "fastify"},
		{"react-scripts", "cra"},
	}

	for _, item := range frameworkMap {
		if _, ok := deps[item.dep]; ok {
			return item.name
		}
	}
	return "unknown"
}

func detectDevCommand(scripts map[string]string) string {
	for _, name := range []string{"dev", "start", "serve"} {
		if _, ok := scripts[name]; ok {
			return name
		}
	}
	return ""
}

func detectDefaultPort(scriptName string, scripts map[string]string, framework string) int {
	if scriptName != "" {
		if script, ok := scripts[scriptName]; ok {
			re := regexp.MustCompile(`--port\s+(\d+)|-p\s+(\d+)`)
			matches := re.FindStringSubmatch(script)
			for i := 1; i < len(matches); i++ {
				if matches[i] != "" {
					port := 0
					fmt.Sscanf(matches[i], "%d", &port)
					if port > 0 {
						return port
					}
				}
			}
		}
	}
	switch framework {
	case "next", "nuxt", "remix", "express", "fastify", "nest":
		return 3000
	case "vite":
		return 5173
	case "astro":
		return 4321
	default:
		return 3000
	}
}
