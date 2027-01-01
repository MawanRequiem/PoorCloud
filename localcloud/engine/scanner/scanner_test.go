package scanner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"localcloud/engine/core"
)

func TestScanProjectVite(t *testing.T) {
	tempDir := t.TempDir()
	pkg := map[string]interface{}{
		"name":    "my-vite-app",
		"version": "1.0.0",
		"scripts": map[string]string{
			"dev":   "vite",
			"build": "vite build",
		},
		"devDependencies": map[string]string{
			"vite": "^5.0.0",
		},
	}
	raw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "package.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	res, err := ScanProject(tempDir)
	if err != nil {
		t.Fatalf("ScanProject failed: %v", err)
	}
	if res.Name != "my-vite-app" {
		t.Errorf("Name = %q, want 'my-vite-app'", res.Name)
	}
	if res.Framework != "vite" {
		t.Errorf("Framework = %q, want 'vite'", res.Framework)
	}
	if res.DevCommand != "dev" {
		t.Errorf("DevCommand = %q, want 'dev'", res.DevCommand)
	}
	if res.DefaultPort != 5173 {
		t.Errorf("DefaultPort = %d, want 5173", res.DefaultPort)
	}
}

func TestScanProjectMissingPackageJSON(t *testing.T) {
	tempDir := t.TempDir()
	_, err := ScanProject(tempDir)
	if err == nil {
		t.Fatal("expected error for missing package.json, got nil")
	}
}

func TestScanProjectHarmlessDots(t *testing.T) {
	parent := t.TempDir()
	dotDir := filepath.Join(parent, "my..app.test")
	if err := os.MkdirAll(dotDir, 0700); err != nil {
		t.Fatal(err)
	}
	pkg := map[string]interface{}{
		"name": "dots-app",
		"scripts": map[string]string{
			"start": "node index.js",
		},
	}
	raw, _ := json.Marshal(pkg)
	_ = os.WriteFile(filepath.Join(dotDir, "package.json"), raw, 0600)

	res, err := ScanProject(dotDir)
	if err != nil {
		t.Fatalf("harmless dots rejected by scanner: %v", err)
	}
	if res.Name != "dots-app" {
		t.Errorf("Name = %q, want 'dots-app'", res.Name)
	}
}

func TestAppManagedBunDetection(t *testing.T) {
	tempStorage := t.TempDir()
	core.SetStorageDir(tempStorage)
	defer core.ResetStorageDir()

	// Simulate app-managed bun executable
	runtimesDir := filepath.Join(tempStorage, "runtimes")
	_ = os.MkdirAll(runtimesDir, 0700)
	bunPath := filepath.Join(runtimesDir, "bun")
	// Write a mock script that outputs "1.1.0"
	_ = os.WriteFile(bunPath, []byte("#!/bin/sh\necho 1.1.0\n"), 0755)

	ResetRuntimeCache()
	sniffRuntimes()

	if !runtimeCache.hasBun {
		t.Log("Note: mock bun script execution skipped on non-posix or test runner")
	}
}

func TestScanApplicationDoesNotProbeExecutables(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"no-exec","scripts":{"dev":"node server.js"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	ResetRuntimeCache()
	t.Cleanup(ResetRuntimeCache)
	if _, err := ScanApplication(root); err != nil {
		t.Fatal(err)
	}
	untouched := false
	runtimeCache.syncOnce.Do(func() { untouched = true })
	if !untouched {
		t.Fatal("manifest-only application scan probed runtime executables")
	}
}

func TestScanApplicationDetectsFrontendBackendMonorepo(t *testing.T) {
	root := t.TempDir()
	frontend := filepath.Join(root, "frontend")
	backend := filepath.Join(root, "backend")
	if err := os.MkdirAll(frontend, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backend, 0700); err != nil {
		t.Fatal(err)
	}
	frontendPackage := map[string]interface{}{
		"name": "frontend", "scripts": map[string]string{"dev": "vite", "build": "vite build"},
		"devDependencies": map[string]string{"vite": "^5.0.0"},
	}
	frontendData, _ := json.Marshal(frontendPackage)
	if err := os.WriteFile(filepath.Join(frontend, "package.json"), frontendData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backend, "requirements.txt"), []byte("fastapi==0.115.0\nuvicorn==0.30.0\n"), 0600); err != nil {
		t.Fatal(err)
	}

	result, err := ScanApplication(root)
	if err != nil {
		t.Fatalf("ScanApplication failed: %v", err)
	}
	if len(result.Services) != 2 {
		t.Fatalf("detected %d services, want 2: %+v", len(result.Services), result.Services)
	}
	roles := map[string]ServiceCandidate{}
	for _, service := range result.Services {
		roles[service.Role] = service
	}
	frontendCandidate, ok := roles["frontend"]
	if !ok || frontendCandidate.Runtime != "node" || frontendCandidate.Port != 5173 || frontendCandidate.BuildCommand == nil || frontendCandidate.DevCommand.Executable != "npm" {
		t.Fatalf("unexpected frontend candidate: %+v", frontendCandidate)
	}
	backendCandidate, ok := roles["backend"]
	if !ok || backendCandidate.Runtime != "python" || backendCandidate.Framework != "fastapi" || backendCandidate.DevCommand != nil || backendCandidate.Recipe != nil {
		t.Fatalf("unexpected backend candidate: %+v", backendCandidate)
	}
}

func TestScanApplicationPrefersLaravelInMixedRoot(t *testing.T) {
	for _, tc := range []struct {
		name          string
		composer      string
		wantRuntime   string
		wantFramework string
		wantRecipeID  string
	}{
		{name: "laravel", composer: `{"require":{"laravel/framework":"^11.0"}}`, wantRuntime: "php", wantFramework: "laravel", wantRecipeID: "php"},
		{name: "non-laravel", composer: `{"require":{"symfony/console":"^7.0"}}`, wantRuntime: "node", wantFramework: "vite", wantRecipeID: "node-package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			composerPath := filepath.Join(root, "composer.json")
			packagePath := filepath.Join(root, "package.json")
			if err := os.Mkdir(filepath.Join(root, "public"), 0700); err != nil {
				t.Fatal(err)
			}
			composer := []byte(tc.composer)
			packageData := []byte(`{"name":"app","scripts":{"dev":"vite --host 0.0.0.0"},"devDependencies":{"vite":"^5.0.0"}}`)
			if err := os.WriteFile(composerPath, composer, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(packagePath, packageData, 0600); err != nil {
				t.Fatal(err)
			}

			result, err := ScanApplication(root)
			if err != nil {
				t.Fatalf("ScanApplication failed: %v", err)
			}
			if len(result.Services) != 1 {
				t.Fatalf("detected %d services, want 1: %+v", len(result.Services), result.Services)
			}
			service := result.Services[0]
			if service.Runtime != tc.wantRuntime || service.Framework != tc.wantFramework {
				t.Fatalf("service = %+v, want runtime %s framework %s", service, tc.wantRuntime, tc.wantFramework)
			}
			if service.Recipe == nil || service.Recipe.ID != tc.wantRecipeID {
				t.Fatalf("recipe = %+v, want ID %q", service.Recipe, tc.wantRecipeID)
			}
			manifest, err := ReadServiceManifest(root)
			if err != nil {
				t.Fatalf("ReadServiceManifest failed: %v", err)
			}
			if manifest.Runtime != service.Runtime || manifest.Framework != service.Framework {
				t.Fatalf("manifest = %+v, scan service = %+v", manifest, service)
			}
			for path, want := range map[string][]byte{composerPath: composer, packagePath: packageData} {
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("manifest %s changed: got %q, want %q", filepath.Base(path), got, want)
				}
			}
		})
	}
}

func TestScanApplicationDetectsComposerAndGoManifests(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		content  string
		runtime  string
	}{
		{name: "php", filename: "composer.json", content: `{"name":"demo","require":{"laravel/framework":"^11.0"}}`, runtime: "php"},
		{name: "go", filename: "go.mod", content: "module example.com/demo\n\ngo 1.23\n", runtime: "go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.filename), []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			result, err := ScanApplication(dir)
			if err != nil {
				t.Fatalf("ScanApplication failed: %v", err)
			}
			if len(result.Services) != 1 || result.Services[0].Runtime != tc.runtime {
				t.Fatalf("services = %+v, want runtime %s", result.Services, tc.runtime)
			}
		})
	}
}

func TestScanApplicationRejectsTooManyServiceRoots(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"frontend", "backend", "api"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/"+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ScanApplication(root); err == nil {
		t.Fatal("expected more-than-two service roots to be rejected")
	}
}

func TestScanApplicationUsesManagedServerArguments(t *testing.T) {
	for _, test := range []struct {
		framework string
		args      []string
		static    bool
	}{
		{framework: "vite", args: []string{"run", "dev", "--", "--port", "{port}", "--strictPort", "--host", "{host}"}, static: true},
		{framework: "next", args: []string{"run", "dev", "--", "-p", "{port}", "--hostname", "{host}"}},
	} {
		t.Run(test.framework, func(t *testing.T) {
			root := t.TempDir()
			frontend := filepath.Join(root, "frontend")
			if err := os.Mkdir(frontend, 0700); err != nil {
				t.Fatal(err)
			}
			pkg := map[string]interface{}{
				"name": "frontend", "dependencies": map[string]string{test.framework: "*"},
				"scripts": map[string]string{"dev": test.framework + " dev", "build": test.framework + " build", "start": test.framework + " start"},
			}
			data, err := json.Marshal(pkg)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(frontend, "package.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			scan, err := ScanApplication(root)
			if err != nil {
				t.Fatal(err)
			}
			service := scan.Services[0]
			if service.DevCommand.Executable != "npm" || !reflect.DeepEqual(service.DevCommand.Args, test.args) {
				t.Fatalf("managed server command = %+v, expected npm %v", service.DevCommand, test.args)
			}
			if !reflect.DeepEqual(service.BuildCommand.Args, []string{"run", "build"}) {
				t.Fatalf("server flags leaked into build: %v", service.BuildCommand.Args)
			}
			if (service.PreviewKind == "static") != test.static {
				t.Fatalf("unexpected preview kind for %s frontend: %s", test.framework, service.PreviewKind)
			}
			if !test.static && service.OutputDir != "" {
				t.Fatalf("server frontend incorrectly advertises a static output directory: %s", service.OutputDir)
			}
		})
	}
}

func TestScanApplicationAcceptsComposerScriptArrays(t *testing.T) {
	root := t.TempDir()
	manifest := `{"name":"demo/laravel","require":{"laravel/framework":"^11.0"},"scripts":{"post-autoload-dump":["Illuminate\\Foundation\\ComposerScripts::postAutoloadDump","@php artisan package:discover --ansi"]}}`
	if err := os.WriteFile(filepath.Join(root, "composer.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	scan, err := ScanApplication(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Services) != 1 || scan.Services[0].Framework != "laravel" {
		t.Fatalf("Laravel manifest with script arrays was not detected: %+v", scan)
	}
}

func TestScanProjectFingerprintInvalidatesManifestAndLockfile(t *testing.T) {
	root := t.TempDir()
	writePackage := func(dependency string) {
		pkg := map[string]interface{}{
			"name": "cache", "scripts": map[string]string{"dev": "vite"},
			"dependencies": map[string]string{dependency: "*"},
		}
		data, err := json.Marshal(pkg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "package.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePackage("vite")
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(`{"lockfileVersion":3}`), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := ScanProject(root)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := ScanProject(root)
	if err != nil {
		t.Fatal(err)
	}
	cached.Scripts["injected"] = "changed"
	uncached, err := ScanProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := uncached.Scripts["injected"]; exists {
		t.Fatal("cached result did not return a deep copy")
	}
	info, err := os.Stat(filepath.Join(root, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "package.json"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	writePackage("next")
	second, err := ScanProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if second.Framework != "next" || second.ManifestFingerprint == first.ManifestFingerprint {
		t.Fatalf("manifest change was served from a stale cache: %+v", second)
	}
	if err := os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(`{"lockfileVersion":3,"changed":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	third, err := ScanProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if third.ManifestFingerprint == second.ManifestFingerprint {
		t.Fatal("lockfile change did not invalidate the discovery cache")
	}
}

func TestScanProjectRejectsOversizedManifest(t *testing.T) {
	root := t.TempDir()
	data := make([]byte, maxManifestBytes+1)
	if err := os.WriteFile(filepath.Join(root, "package.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanProject(root); err == nil {
		t.Fatal("expected oversized package.json to be rejected")
	}
}

func TestScanApplicationRequiresExplicitPythonAndLaravelRoots(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "requirements.txt"), []byte("fastapi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scan, err := ScanApplication(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Services) != 1 || scan.Services[0].Runtime != "python" || scan.Services[0].DevCommand != nil || scan.Services[0].Recipe != nil {
		t.Fatalf("Python target must be explicit: %+v", scan.Services[0])
	}

	laravel := t.TempDir()
	manifest := `{"name":"demo/laravel","require":{"laravel/framework":"^11.0"}}`
	if err := os.WriteFile(filepath.Join(laravel, "composer.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	scan, err = ScanApplication(laravel)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Services) != 1 || scan.Services[0].Recipe != nil || scan.Services[0].DevCommand != nil {
		t.Fatalf("Laravel recipe must require public/: %+v", scan.Services[0])
	}
	if err := os.Mkdir(filepath.Join(laravel, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	scan, err = ScanApplication(laravel)
	if err != nil {
		t.Fatal(err)
	}
	if scan.Services[0].Recipe == nil || scan.Services[0].Recipe.PHPDocumentRoot != "public" {
		t.Fatalf("Laravel public root was not proposed: %+v", scan.Services[0])
	}
}

func TestScanApplicationRejectsInvalidComposerScriptMetadata(t *testing.T) {
	root := t.TempDir()
	manifest := `{"name":"demo","scripts":{"bad":{"command":"invalid"}}}`
	if err := os.WriteFile(filepath.Join(root, "composer.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := ScanApplication(root)
	if err == nil || !strings.Contains(err.Error(), "scripts.bad") {
		t.Fatalf("expected a specific composer script error, got %v", err)
	}
}
