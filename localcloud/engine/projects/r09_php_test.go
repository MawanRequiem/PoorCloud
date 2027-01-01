package projects

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"localcloud/engine/runtimes"
)

func TestR09ManagedFrankenPHPNative(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("requires Linux amd64")
	}
	binary := os.Getenv("POORCLOUD_TEST_FRANKENPHP")
	if binary == "" {
		t.Skip("set POORCLOUD_TEST_FRANKENPHP to the verified FrankenPHP 1.12.7 binary")
	}
	const catalogID = "frankenphp-1.12.7-linux-x64"
	catalog := append([]runtimes.CatalogEntry(nil), runtimes.StaticCatalog...)
	found := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/frankenphp-linux-x86_64" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, binary)
	}))
	defer server.Close()
	for i := range catalog {
		if catalog[i].ID == catalogID {
			catalog[i].URL = server.URL + "/frankenphp-linux-x86_64"
			found = true
			break
		}
	}
	if !found {
		t.Fatal("verified FrankenPHP catalog entry missing")
	}
	previous := runtimes.StaticCatalog
	runtimes.StaticCatalog = catalog
	t.Cleanup(func() { runtimes.StaticCatalog = previous })

	storage := r04Reset(t)
	manager := installNativeRuntime(t, storage, catalogID)
	runtimes.SetDefaultManagerForTesting(manager)
	t.Cleanup(func() { runtimes.SetDefaultManagerForTesting(nil) })
	root := t.TempDir()
	writeManifest(t, root, "composer.json", `{"name":"poorcloud/frankenphp-fixture","require":{"php":"^8.2"}}`)
	writeManifest(t, root, "composer.lock", `{"packages":[],"platform":{"php":"^8.2"}}`)
	if err := os.MkdirAll(filepath.Join(root, "public"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public", "index.php"), []byte("<?php echo phpversion();"), 0644); err != nil {
		t.Fatal(err)
	}
	service := r03Service(root, ServiceRuntimePHP, ServiceRoleWeb, r03FreePort(t))
	service.Recipe = &RecipeConfig{ID: "php", PHPDocumentRoot: "public", PHPEntryPoint: "index.php"}
	service.RuntimeSelection = &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: catalogID}
	service.Health.Path = "/"
	service.Health.StartupSeconds = 10
	id := r04Register(t, ProjectConfig{Run: processRunConfig(root), Services: []ServiceConfig{service}})
	if err := StartApplication(id, ApplicationCallbacks{}); err != nil {
		t.Fatal(err)
	}
	if got := r04Get(t, serviceURL(service), http.StatusOK); got != "8.5.11" {
		t.Fatalf("managed PHP version = %q", got)
	}
	if err := manager.RemoveManagedRuntime(catalogID); err == nil {
		t.Fatal("removed runtime with active owner")
	}
	if err := StopApplication(id); err != nil {
		t.Fatal(err)
	}
	if err := manager.RemoveManagedRuntime(catalogID); err != nil {
		t.Fatal(err)
	}
}
