package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
	"localcloud/engine/operations"
	"localcloud/engine/process"
)

func r03FreePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func r03Service(root string, runtime ServiceRuntime, role ServiceRole, port int) ServiceConfig {
	return ServiceConfig{
		ServiceID: "service", Role: role, RootDir: root,
		RuntimeKind: RuntimeKindNative, Runtime: runtime, Port: port,
		BindAddress: "127.0.0.1", Health: DefaultHealthConfig(),
		MemoryMB: 1024, CPUCores: 2,
	}
}

func r03WaitHTTP(t *testing.T, target string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	deadline := time.Now().Add(25 * time.Second)
	var last error
	for {
		response, err := client.Get(target)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
			if readErr == nil && response.StatusCode == http.StatusOK {
				return
			}
			last = fmt.Errorf("status %d body %q", response.StatusCode, body)
		} else {
			last = err
		}
		if time.Now().After(deadline) {
			t.Fatalf("HTTP readiness failed for %s: %v", target, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func r03StartAndWait(t *testing.T, ctx context.Context, command process.CommandConfig, target string) *process.RunningCommand {
	t.Helper()
	running, err := process.StartCommand(ctx, command, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { process.StopCommand(running) })
	r03WaitHTTP(t, target)
	return running
}

func r03RunBuild(t *testing.T, command process.CommandConfig) process.CommandResult {
	t.Helper()
	result, err := process.RunCommand(context.Background(), command, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "succeeded" {
		t.Fatalf("build result = %+v", result)
	}
	return result
}

func r03NPMInstall(t *testing.T, service ServiceConfig) {
	t.Helper()
	resolution, err := ResolveServiceRuntime(context.Background(), service)
	if err != nil {
		t.Fatal(err)
	}
	result, err := process.RunCommand(context.Background(), process.CommandConfig{
		Executable: resolution.PackageExecutable,
		Args:       append(append([]string(nil), resolution.PackageArgs...), "install", "--no-audit", "--no-fund"),
		WorkDir:    service.RootDir, TimeoutSeconds: 180,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "succeeded" {
		t.Fatalf("npm install result = %+v", result)
	}
}

func TestR03RealFixtureMatrix(t *testing.T) {
	if os.Getenv("POORCLOUD_R03_MATRIX") != "1" {
		t.Skip("optional developer matrix not requested; install fixtures and set POORCLOUD_R03_MATRIX=1")
	}
	t.Run("node-npm-vite", func(t *testing.T) {
		root := t.TempDir()
		manifest := map[string]interface{}{
			"name": "r03-vite", "scripts": map[string]string{
				"dev": "vite", "build": "vite build", "preview": "vite preview",
			}, "dependencies": map[string]string{"vite": "^5.0.0"},
		}
		r03WriteJSONManifest(t, root, manifest)
		writeManifest(t, root, "index.html", "<html><body>vite-ready</body></html>")
		port := r03FreePort(t)
		service := r03Service(root, ServiceRuntimeNode, ServiceRoleFrontend, port)
		service.PreviewKind, service.OutputDir = PreviewKindStatic, "dist"
		service.Recipe = &RecipeConfig{ID: "node-package", DevScript: "dev", BuildScript: "build", PreviewScript: "preview"}
		r03NPMInstall(t, service)
		resolution, err := ResolveServiceRuntime(context.Background(), service)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), dev, fmt.Sprintf("http://127.0.0.1:%d/", port)))
		build, err := CompileServiceCommand("r03", service, ServiceCommandBuild, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03RunBuild(t, build)
		if info, err := os.Stat(filepath.Join(root, "dist", "index.html")); err != nil || info.IsDir() {
			t.Fatalf("Vite dist output missing: %v", err)
		}
		preview, err := CompileServiceCommand("r03", service, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03StartAndWait(t, context.Background(), preview, fmt.Sprintf("http://127.0.0.1:%d/", port))
	})

	t.Run("node-npm-next-ssr", func(t *testing.T) {
		root := t.TempDir()
		manifest := map[string]interface{}{
			"name": "r03-next", "scripts": map[string]string{
				"dev": "next dev", "build": "next build", "start": "next start",
			}, "dependencies": map[string]string{
				"next": "^15.1.6", "react": "^19.0.0", "react-dom": "^19.0.0",
			},
		}
		r03WriteJSONManifest(t, root, manifest)
		if err := os.Mkdir(filepath.Join(root, "pages"), 0700); err != nil {
			t.Fatal(err)
		}
		writeManifest(t, root, filepath.Join("pages", "index.js"), "export default function Home() { return <main>next-ready</main>; }\n")
		port := r03FreePort(t)
		service := r03Service(root, ServiceRuntimeNode, ServiceRoleFrontend, port)
		service.Recipe = &RecipeConfig{ID: "node-package", DevScript: "dev", BuildScript: "build", PreviewScript: "start"}
		r03NPMInstall(t, service)
		resolution, err := ResolveServiceRuntime(context.Background(), service)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), dev, fmt.Sprintf("http://127.0.0.1:%d/", port)))
		build, err := CompileServiceCommand("r03", service, ServiceCommandBuild, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03RunBuild(t, build)
		preview, err := CompileServiceCommand("r03", service, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03StartAndWait(t, context.Background(), preview, fmt.Sprintf("http://127.0.0.1:%d/", port))
	})

	t.Run("bun-package-script", func(t *testing.T) {
		if _, err := exec.LookPath("bun"); err != nil {
			t.Skip("bun runtime missing; optional fixture skip")
		}
		root := t.TempDir()
		manifest := map[string]interface{}{
			"name": "r03-bun", "scripts": map[string]string{
				"dev": "vite", "build": "vite build", "preview": "vite preview",
			}, "dependencies": map[string]string{"vite": "^5.0.0"},
		}
		r03WriteJSONManifest(t, root, manifest)
		writeManifest(t, root, "index.html", "<html><body>bun-vite-ready</body></html>")
		port := r03FreePort(t)
		service := r03Service(root, ServiceRuntimeBun, ServiceRoleFrontend, port)
		service.PreviewKind, service.OutputDir = PreviewKindStatic, "dist"
		service.Recipe = &RecipeConfig{ID: "node-package", DevScript: "dev", BuildScript: "build", PreviewScript: "preview"}
		resolution, err := ResolveServiceRuntime(context.Background(), service)
		if err != nil {
			t.Fatal(err)
		}
		install, err := process.RunCommand(context.Background(), process.CommandConfig{
			Executable: resolution.Executable, Args: []string{"install"}, WorkDir: root, TimeoutSeconds: 120,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if install.Status != "succeeded" {
			t.Fatalf("bun install result = %+v", install)
		}
		dev, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), dev, fmt.Sprintf("http://127.0.0.1:%d/", port)))
		build, err := CompileServiceCommand("r03", service, ServiceCommandBuild, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03RunBuild(t, build)
	})

	t.Run("python-fastapi-flask-waitress", func(t *testing.T) {
		python := os.Getenv("POORCLOUD_R03_PYTHON")
		if python == "" {
			var err error
			python, err = exec.LookPath("python3")
			if err != nil {
				t.Skip("Python runtime missing; optional fixture skip")
			}
		}
		resolution := RuntimeResolution{Source: RuntimeSourceSystem, Executable: python}
		fastAPIRoot := t.TempDir()
		writeManifest(t, fastAPIRoot, "requirements.txt", "fastapi\nuvicorn\n")
		writeManifest(t, fastAPIRoot, "app.py", "from fastapi import FastAPI\napp = FastAPI()\n@app.get('/health')\ndef health():\n    return {'status':'fastapi-ready'}\n")
		fastAPIPort := r03FreePort(t)
		fastAPI := r03Service(fastAPIRoot, ServiceRuntimePython, ServiceRoleBackend, fastAPIPort)
		fastAPI.Recipe = &RecipeConfig{ID: "python", PythonImportTarget: "app:app"}
		if err := ProbePythonRuntimeForService(context.Background(), fastAPI, resolution, ServiceCommandDev); err != nil {
			t.Skipf("Python fixture modules missing: %v", err)
		}
		dev, err := CompileServiceCommand("r03", fastAPI, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), dev, fmt.Sprintf("http://127.0.0.1:%d/health", fastAPIPort)))

		flaskRoot := t.TempDir()
		writeManifest(t, flaskRoot, "requirements.txt", "flask\nwaitress\n")
		writeManifest(t, flaskRoot, "app.py", "from flask import Flask\napp = Flask(__name__)\n@app.get('/health')\ndef health():\n    return 'flask-dev-ready'\n")
		flaskPort := r03FreePort(t)
		flask := r03Service(flaskRoot, ServiceRuntimePython, ServiceRoleBackend, flaskPort)
		flask.Recipe = &RecipeConfig{ID: "python", PythonImportTarget: "app:app"}
		flaskDev, err := CompileServiceCommand("r03", flask, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), flaskDev, fmt.Sprintf("http://127.0.0.1:%d/health", flaskPort)))
		flaskPreview, err := CompileServiceCommand("r03", flask, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03StartAndWait(t, context.Background(), flaskPreview, fmt.Sprintf("http://127.0.0.1:%d/health", flaskPort))
	})

	t.Run("go-http-dev-build-preview", func(t *testing.T) {
		if _, err := exec.LookPath("go"); err != nil {
			t.Skip("Go runtime missing; optional fixture skip")
		}
		root := t.TempDir()
		writeManifest(t, root, "go.mod", "module r03/go-service\n\ngo 1.22\n")
		writeManifest(t, root, "main.go", "package main\nimport (\n\"fmt\"\n\"net\"\n\"net/http\"\n\"os\"\n)\nfunc main() {\nhttp.HandleFunc(\"/health\", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, \"go-ready\") })\n_ = http.ListenAndServe(net.JoinHostPort(os.Getenv(\"HOST\"), os.Getenv(\"PORT\")), nil)\n}\n")
		port := r03FreePort(t)
		service := r03Service(root, ServiceRuntimeGo, ServiceRoleBackend, port)
		service.Recipe = &RecipeConfig{ID: "go", GoPackage: "."}
		resolution, err := ResolveServiceRuntime(context.Background(), service)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		process.StopCommand(r03StartAndWait(t, context.Background(), dev, fmt.Sprintf("http://127.0.0.1:%d/health", port)))
		storage := t.TempDir()
		core.SetStorageDir(storage)
		t.Cleanup(core.ResetStorageDir)
		resolution.PreviewOutputPath = filepath.Join(storage, "builds", "r03", "service")
		build, err := CompileServiceCommand("r03", service, ServiceCommandBuild, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03RunBuild(t, build)
		preview, err := CompileServiceCommand("r03", service, ServiceCommandPreview, ServiceEndpointResolution{}, resolution)
		if err != nil {
			t.Fatal(err)
		}
		r03StartAndWait(t, context.Background(), preview, fmt.Sprintf("http://127.0.0.1:%d/health", port))
	})

	t.Run("php-and-laravel-dev", func(t *testing.T) {
		if _, err := exec.LookPath("php"); err != nil {
			t.Skip("PHP runtime missing; optional fixture skip")
		}
		for _, framework := range []string{"php", "laravel"} {
			t.Run(framework, func(t *testing.T) {
				root := t.TempDir()
				manifest := map[string]interface{}{"name": "r03/" + framework}
				if framework == "laravel" {
					manifest["require"] = map[string]string{"laravel/framework": "^11.0"}
				}
				r03WriteJSONManifest(t, root, manifest)
				if err := os.Mkdir(filepath.Join(root, "public"), 0700); err != nil {
					t.Fatal(err)
				}
				writeManifest(t, root, filepath.Join("public", "index.php"), "<?php header('Content-Type: text/plain'); echo framework; ?>")
				port := r03FreePort(t)
				service := r03Service(root, ServiceRuntimePHP, ServiceRoleBackend, port)
				service.Recipe = &RecipeConfig{ID: "php", PHPDocumentRoot: "public"}
				resolution, err := ResolveServiceRuntime(context.Background(), service)
				if err != nil {
					t.Fatal(err)
				}
				command, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, resolution)
				if err != nil {
					t.Fatal(err)
				}
				r03StartAndWait(t, context.Background(), command, fmt.Sprintf("http://127.0.0.1:%d/", port))
			})
		}
	})
}

func TestR04GoProductionLaunchKeepsLastSuccessfulBuild(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("Go runtime unavailable")
	}
	r04Reset(t)
	root := t.TempDir()
	writeManifest(t, root, "go.mod", "module example.test/service\n\ngo 1.22\n")
	writeManifest(t, root, "main.go", `package main
import ("net"; "net/http"; "os")
func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("production")) })
	if err := http.ListenAndServe(net.JoinHostPort(os.Getenv("HOST"), os.Getenv("PORT")), nil); err != nil { os.Exit(1) }
}`)
	service := r03Service(root, ServiceRuntimeGo, ServiceRoleWeb, r03FreePort(t))
	service.PreviewKind = PreviewKindCommand
	service.Recipe = &RecipeConfig{ID: "go", GoPackage: "."}
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{service}})
	if build := r04Build(t, id, service.ServiceID, 1); build.Status != string(operations.StatusSucceeded) {
		t.Fatalf("Go build: %+v", build)
	}
	writeManifest(t, root, "main.go", "package main\ninvalid syntax\n")
	if build := r04Build(t, id, service.ServiceID, 1); build.Status != string(operations.StatusFailed) {
		t.Fatalf("invalid Go source unexpectedly built: %+v", build)
	}
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, serviceURL(service), http.StatusOK); got != "production" {
		t.Fatalf("saved Go binary response = %q", got)
	}
}

func TestR03ExplicitCustomProgramAndPortConflict(t *testing.T) {
	root := t.TempDir()
	port := r03FreePort(t)
	service := r03Service(root, ServiceRuntimeCustom, ServiceRoleBackend, port)
	service.DevCommand = &StructuredCommand{Executable: os.Args[0], Args: []string{"-test.run=^TestR03CustomHTTPHelper$"}}
	service.EnvBindings = map[string]string{"POORCLOUD_R03_CUSTOM_HELPER": "1"}
	command, err := CompileServiceCommand("r03", service, ServiceCommandDev, ServiceEndpointResolution{}, RuntimeResolution{Source: RuntimeSourceSystem})
	if err != nil {
		t.Fatal(err)
	}
	r03StartAndWait(t, context.Background(), command, fmt.Sprintf("http://127.0.0.1:%d/health", port))

	projectID, cfg := applicationFixture(t, false, nil)
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", cfg.Services[0].Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := StartApplication(projectID, ApplicationCallbacks{}); err == nil || !strings.Contains(err.Error(), "cannot bind port") {
		t.Fatalf("expected a port-conflict failure, got %v", err)
	}
}

func TestR03CustomHTTPHelper(t *testing.T) {
	if os.Getenv("POORCLOUD_R03_CUSTOM_HELPER") != "1" {
		return
	}
	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "custom-ready")
	})
	_ = http.ListenAndServe(net.JoinHostPort(os.Getenv("HOST"), os.Getenv("PORT")), nil)
}

func TestR03MissingPythonModuleFails(t *testing.T) {
	if os.Getenv("POORCLOUD_R03_MATRIX") != "1" {
		t.Skip("optional developer matrix not requested")
	}
	python := os.Getenv("POORCLOUD_R03_PYTHON")
	if python == "" {
		var err error
		python, err = exec.LookPath("python3")
		if err != nil {
			t.Skip("Python runtime missing; optional fixture skip")
		}
	}
	venv := filepath.Join(t.TempDir(), "venv")
	if err := exec.Command(python, "-m", "venv", venv).Run(); err != nil {
		t.Skipf("cannot create clean Python environment: %v", err)
	}
	missingPython := filepath.Join(venv, "bin", "python")
	if err := ProbePythonRuntime(context.Background(), missingPython, "uvicorn"); err == nil {
		t.Fatal("expected a clean Python environment to fail the uvicorn module probe")
	}
}

// Set POORCLOUD_TEST_LARAVEL to a prepared fixture with a /health route that
// reports its actual Laravel environment and debug setting. No Composer runs here.
func TestHostedLaravelLifecycle(t *testing.T) {
	root := os.Getenv("POORCLOUD_TEST_LARAVEL")
	if root == "" {
		t.Skip("requires prepared Laravel fixture and verified FrankenPHP on PATH")
	}
	storage := r04Reset(t)
	service := r03Service(root, ServiceRuntimePHP, ServiceRoleWeb, r03FreePort(t))
	service.Recipe = &RecipeConfig{ID: "php", PHPDocumentRoot: "public", PHPEntryPoint: "index.php"}
	service.Health = HealthConfig{Path: "/health", ExpectedStatus: 200, StartupSeconds: 5}
	service.EnvBindings = map[string]string{"APP_ENV": "local", "APP_DEBUG": "true"}
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{service}})
	for range 2 {
		if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
			t.Fatalf("start Laravel: %v; logs: %v", err, process.GetServiceLogs(id, service.ServiceID))
		}
		if got := r04Get(t, serviceURL(service)+"/health", http.StatusOK); got != `{"environment":"production","debug":false}` {
			t.Fatalf("Laravel route returned %q", got)
		}
		r04Get(t, serviceURL(service)+"/.env", http.StatusNotFound)
		if err := StopApplication(id); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Join(storage, "php-runs"))
		if err != nil || len(entries) != 0 {
			t.Fatalf("private PHP run directories remain: %v, %v", entries, err)
		}
	}
}

func r03WriteJSONManifest(t *testing.T, root string, manifest map[string]interface{}) {
	t.Helper()
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeManifest(t, root, "package.json", string(data))
}
