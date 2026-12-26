package projects

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/scanner"
)

func commandServiceFixture(t *testing.T, root string, runtime ServiceRuntime) ServiceConfig {
	t.Helper()
	return ServiceConfig{
		ServiceID: "service", Role: ServiceRoleFrontend, RootDir: root,
		RuntimeKind: RuntimeKindNative, Runtime: runtime, Port: 5317,
		BindAddress: "127.0.0.1", Health: DefaultHealthConfig(),
		MemoryMB: 512, CPUCores: 1,
	}
}

func commandRuntimeFixture() RuntimeResolution {
	return RuntimeResolution{
		Source: RuntimeSourceSystem, Executable: "/resolved/node",
		PackageExecutable: "/resolved/npm", PackageArgs: []string{"--npm-prefix"},
	}
}

func writeManifest(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCompileNodeViteCommandsAndStaticBuildSecretIsolation(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "package.json", `{
		"name":"vite-fixture",
		"scripts":{"dev":"vite","build":"vite build","preview":"vite preview"},
		"dependencies":{"vite":"*"}
	}`)
	service := commandServiceFixture(t, root, ServiceRuntimeNode)
	service.PreviewKind = PreviewKindStatic
	service.OutputDir = "dist"
	service.Recipe = &RecipeConfig{ID: "node-package", DevScript: "dev", BuildScript: "build", PreviewScript: "preview"}
	endpoint := ServiceEndpointResolution{
		BrowserURL: "/api", ServerURL: "http://127.0.0.1:9000/api",
		Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "VITE_API_URL"}},
	}

	dev, err := CompileServiceCommand("project", service, ServiceCommandDev, endpoint, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	wantDev := []string{"--npm-prefix", "run", "dev", "--", "--port", "5317", "--strictPort", "--host", "127.0.0.1"}
	if !reflect.DeepEqual(dev.Args, wantDev) || dev.Port != 5317 || dev.Env["NODE_ENV"] != "development" {
		t.Fatalf("dev command = %+v", dev)
	}
	if dev.OwnedEnv["VITE_API_URL"] != "/api" {
		t.Fatalf("browser endpoint binding was not owned: %+v", dev.OwnedEnv)
	}
	service.SecretRefs = map[string]string{"BACKEND_TOKEN": uuid.NewString()}

	build, err := CompileServiceCommand("project", service, ServiceCommandBuild, endpoint, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(build.Args, []string{"--npm-prefix", "run", "build"}) || build.Port != 0 {
		t.Fatalf("dev flags leaked into build: %+v", build)
	}
	if build.Env["NODE_ENV"] != "production" || build.Env["BACKEND_TOKEN"] != "" {
		t.Fatalf("static build environment is not production/public: %+v", build.Env)
	}
	if !reflect.DeepEqual(build.RemoveEnvKeys, []string{"BACKEND_TOKEN"}) {
		t.Fatalf("inherited secret key was not removed: %+v", build.RemoveEnvKeys)
	}
	service.SecretRefs = nil

	preview, err := CompileServiceCommand("project", service, ServiceCommandPreview, endpoint, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	wantPreview := []string{"--npm-prefix", "run", "preview", "--", "--port", "5317", "--strictPort", "--host", "127.0.0.1"}
	if !reflect.DeepEqual(preview.Args, wantPreview) || preview.Port != 5317 {
		t.Fatalf("preview command = %+v", preview)
	}
}

func TestCompileNextPreviewRequiresBuildAndProductionScript(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "package.json", `{
		"name":"next-fixture",
		"scripts":{"dev":"next dev","start":"next start"},
		"dependencies":{"next":"*"}
	}`)
	service := commandServiceFixture(t, root, ServiceRuntimeNode)
	service.Recipe = &RecipeConfig{ID: "node-package", DevScript: "dev", PreviewScript: "start"}
	if _, err := CompileServiceCommand("project", service, ServiceCommandPreview, ServiceEndpointResolution{}, commandRuntimeFixture()); err == nil || !strings.Contains(err.Error(), "build script") {
		t.Fatalf("expected missing build script error, got %v", err)
	}

	writeManifest(t, root, "package.json", `{
		"name":"next-fixture",
		"scripts":{"dev":"next dev","build":"next build","start":"next start"},
		"dependencies":{"next":"*"}
	}`)
	service.Recipe.BuildScript = "build"
	preview, err := CompileServiceCommand("project", service, ServiceCommandPreview, ServiceEndpointResolution{}, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--npm-prefix", "run", "start", "--", "-p", "5317", "--hostname", "127.0.0.1"}
	if !reflect.DeepEqual(preview.Args, want) {
		t.Fatalf("Next preview = %+v", preview)
	}
}

func TestCompilePythonPHPAndGoRecipes(t *testing.T) {
	pythonRoot := t.TempDir()
	writeManifest(t, pythonRoot, "requirements.txt", "fastapi==0.115.0\nuvicorn==0.30.0\n")
	python := commandServiceFixture(t, pythonRoot, ServiceRuntimePython)
	python.Role = ServiceRoleBackend
	python.Recipe = &RecipeConfig{ID: "python", PythonImportTarget: "app:app"}
	resolution := RuntimeResolution{Source: RuntimeSourceSystem, Executable: "/resolved/python"}
	dev, err := CompileServiceCommand("project", python, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
	if err != nil {
		t.Fatal(err)
	}
	wantPython := []string{"-m", "uvicorn", "app:app", "--host", "{host}", "--port", "{port}"}
	if !reflect.DeepEqual(dev.Args, wantPython) {
		t.Fatalf("FastAPI dev = %+v", dev)
	}

	flaskRoot := t.TempDir()
	writeManifest(t, flaskRoot, "requirements.txt", "flask\nwaitress\n")
	flask := commandServiceFixture(t, flaskRoot, ServiceRuntimePython)
	flask.Role = ServiceRoleBackend
	flask.Recipe = &RecipeConfig{ID: "python", PythonImportTarget: "app:app"}
	preview, err := CompileServiceCommand("project", flask, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
	if err != nil {
		t.Fatal(err)
	}
	wantFlask := []string{"-m", "waitress", "--listen={host}:{port}", "app:app"}
	if !reflect.DeepEqual(preview.Args, wantFlask) {
		t.Fatalf("Flask preview = %+v", preview)
	}

	phpRoot := t.TempDir()
	writeManifest(t, phpRoot, "composer.json", `{"require":{"laravel/framework":"*"}}`)
	php := commandServiceFixture(t, phpRoot, ServiceRuntimePHP)
	php.Role = ServiceRoleBackend
	php.Recipe = &RecipeConfig{ID: "php", PHPDocumentRoot: "public"}
	if _, err := CompileServiceCommand("project", php, ServiceCommandDev, ServiceEndpointResolution{}, RuntimeResolution{Source: RuntimeSourceSystem, Executable: "/resolved/php"}); err == nil || !strings.Contains(err.Error(), "public/") {
		t.Fatalf("expected Laravel public/ error, got %v", err)
	}
	if err := os.Mkdir(filepath.Join(phpRoot, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	phpCommand, err := CompileServiceCommand("project", php, ServiceCommandDev, ServiceEndpointResolution{}, RuntimeResolution{Source: RuntimeSourceSystem, Executable: "/resolved/php"})
	if err != nil {
		t.Fatal(err)
	}
	wantPHP := []string{"-S", "{host}:{port}", "-t", "public"}
	if !reflect.DeepEqual(phpCommand.Args, wantPHP) {
		t.Fatalf("PHP dev = %+v", phpCommand)
	}

	goRoot := t.TempDir()
	writeManifest(t, goRoot, "go.mod", "module example.com/service\n\ngo 1.23\n")
	goService := commandServiceFixture(t, goRoot, ServiceRuntimeGo)
	goService.Role = ServiceRoleBackend
	goService.Recipe = &RecipeConfig{ID: "go", GoPackage: "."}
	storage := t.TempDir()
	core.SetStorageDir(storage)
	t.Cleanup(core.ResetStorageDir)
	outputPath := filepath.Join(storage, "builds", "service", "preview")
	goResolution := RuntimeResolution{Source: RuntimeSourceSystem, Executable: "/resolved/go", PreviewOutputPath: outputPath}
	build, err := CompileServiceCommand("project", goService, ServiceCommandBuild, ServiceEndpointResolution{}, goResolution)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(build.Args, []string{"build", "-o", outputPath, "."}) || build.Port != 0 {
		t.Fatalf("Go build = %+v", build)
	}
	if _, err := CompileServiceCommand("project", goService, ServiceCommandPreview, ServiceEndpointResolution{}, goResolution); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("expected missing preview executable error, got %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	preview, err = CompileServiceCommand("project", goService, ServiceCommandPreview, ServiceEndpointResolution{}, goResolution)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Executable != outputPath || len(preview.Args) != 0 || preview.Port != 5317 {
		t.Fatalf("Go preview must launch the exact owned executable: %+v", preview)
	}
}

func TestCompileManagedGoUsesSelectedToolchain(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "go.mod", "module example.com/service\n\ngo 1.23\n")
	service := commandServiceFixture(t, root, ServiceRuntimeGo)
	service.Recipe = &RecipeConfig{ID: "go", GoPackage: "."}
	service.EnvBindings = map[string]string{"GOTOOLCHAIN": "auto", "GOROOT": "other-toolchain"}
	service.RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: "go-fixture"}
	cmd, err := CompileServiceCommand("project", service, ServiceCommandDev, ServiceEndpointResolution{}, RuntimeResolution{Source: RuntimeSourceManaged, CatalogID: "go-fixture", Executable: filepath.Join(root, "bin", "go")})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.OwnedEnv["GOTOOLCHAIN"] != "local" || cmd.OwnedEnv["GOROOT"] != filepath.Clean(root) {
		t.Fatalf("managed Go toolchain = %q, root = %q; want local toolchain at %q", cmd.OwnedEnv["GOTOOLCHAIN"], cmd.OwnedEnv["GOROOT"], filepath.Clean(root))
	}
}

func TestScannedExpressUsesReviewedPackageScript(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "package.json", `{"name":"api","dependencies":{"express":"*"},"scripts":{"dev":"node server.js"}}`)
	scan, err := scanner.ScanApplication(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := PrepareApplicationConfig(scan, ProjectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := CompileServiceCommand("project", cfg.Services[0], ServiceCommandDev, ServiceEndpointResolution{}, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Executable != "/resolved/npm" || !reflect.DeepEqual(cmd.Args, []string{"--npm-prefix", "run", "dev"}) {
		t.Fatalf("unexpected Express command: %v %v", cmd.Executable, cmd.Args)
	}
}

func TestCompileCustomCommandPreservesExplicitNodeArgv(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "package.json", `{"name":"custom","dependencies":{"express":"*"}}`)
	service := commandServiceFixture(t, root, ServiceRuntimeNode)
	service.Role = ServiceRoleBackend
	service.DevCommand = &StructuredCommand{Executable: "node", Args: []string{"server.js", "--flag", "{port}"}}
	command, err := CompileServiceCommand("project", service, ServiceCommandDev, ServiceEndpointResolution{}, commandRuntimeFixture())
	if err != nil {
		t.Fatal(err)
	}
	if command.Executable != "/resolved/node" || !reflect.DeepEqual(command.Args, []string{"server.js", "--flag", "{port}"}) {
		t.Fatalf("custom Node argv was reinterpreted: %+v", command)
	}
}

func TestCompileCustomCommandPreservesOtherRuntimeArgv(t *testing.T) {
	for _, fixture := range []struct {
		runtime    ServiceRuntime
		executable string
	}{
		{ServiceRuntimePython, "python"},
		{ServiceRuntimeGo, "go"},
		{ServiceRuntimePHP, "php"},
	} {
		t.Run(string(fixture.runtime), func(t *testing.T) {
			service := commandServiceFixture(t, t.TempDir(), fixture.runtime)
			service.PreviewCommand = &StructuredCommand{Executable: fixture.executable, Args: []string{"file with spaces", "{port}"}}
			resolution := RuntimeResolution{Source: RuntimeSourceSystem, Executable: "/resolved/" + fixture.executable, Args: []string{"prefix"}}
			command, err := CompileServiceCommand("project", service, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
			if err != nil {
				t.Fatal(err)
			}
			if command.Executable != resolution.Executable || !reflect.DeepEqual(command.Args, []string{"prefix", "file with spaces", "{port}"}) {
				t.Fatalf("reviewed argv changed: %q %q", command.Executable, command.Args)
			}
		})
	}
}

func TestCompileCustomPackageCommandFailsWhenSavedScriptDisappears(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "package.json", `{"name":"custom","scripts":{"build":"node build.js"}}`)
	service := commandServiceFixture(t, root, ServiceRuntimeNode)
	service.Role = ServiceRoleBackend
	service.DevCommand = &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}}
	_, err := CompileServiceCommand("project", service, ServiceCommandDev, ServiceEndpointResolution{}, commandRuntimeFixture())
	if err == nil || !strings.Contains(err.Error(), `package script "dev" is missing`) {
		t.Fatalf("expected missing saved package script error, got %v", err)
	}
}
