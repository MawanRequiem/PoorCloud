package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"localcloud/engine/scanner"
)

func v2Service(id string, role ServiceRole, root string, port int) ServiceConfig {
	return ServiceConfig{
		ServiceID: id, Role: role, RootDir: root, RuntimeKind: RuntimeKindNative,
		Runtime: ServiceRuntimeNode, DevCommand: &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}},
		Port: port, BindAddress: "127.0.0.1", Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
	}
}

func TestPersistV2ToV3PreservesSettingsAndInfersPublicationTarget(t *testing.T) {
	cases := []struct {
		name       string
		services   []ServiceConfig
		endpoint   *BackendEndpointConfig
		frontend   *FrontendConfig
		wantTarget PublicationTarget
	}{
		{
			name:       "standalone web",
			services:   []ServiceConfig{v2Service("web", ServiceRoleWeb, filepath.Join(t.TempDir(), "web"), 3101)},
			wantTarget: PublicationTargetSite,
		},
		{
			name:       "backend only with remote git frontend",
			services:   []ServiceConfig{v2Service("backend", ServiceRoleBackend, filepath.Join(t.TempDir(), "backend"), 3102)},
			endpoint:   &BackendEndpointConfig{Mode: EndpointModeTunnel, TunnelMode: TunnelModeTemporary, GatewayMode: GatewayModeDirect, EndpointEnvKey: "BACKEND_URL"},
			frontend:   &FrontendConfig{ConnectionID: "conn", ProjectID: "prj", Target: FrontendTargetPreview, EnvKey: "SERVER_API_URL", RequestMode: FrontendRequestModeServer},
			wantTarget: PublicationTargetAPI,
		},
		{
			name: "managed pair gateway",
			services: []ServiceConfig{
				v2Service("backend", ServiceRoleBackend, filepath.Join(t.TempDir(), "backend"), 3103),
				v2Service("frontend", ServiceRoleFrontend, filepath.Join(t.TempDir(), "frontend"), 3104),
			},
			endpoint:   &BackendEndpointConfig{Mode: EndpointModeLocal, GatewayMode: GatewayModeGateway, EndpointEnvKey: "BROWSER_API_URL"},
			wantTarget: PublicationTargetSite,
		},
		{
			name: "managed pair direct backend tunnel",
			services: []ServiceConfig{
				v2Service("backend", ServiceRoleBackend, filepath.Join(t.TempDir(), "backend"), 3105),
				v2Service("frontend", ServiceRoleFrontend, filepath.Join(t.TempDir(), "frontend"), 3106),
			},
			endpoint:   &BackendEndpointConfig{Mode: EndpointModeTunnel, TunnelMode: TunnelModeTemporary, GatewayMode: GatewayModeDirect, EndpointEnvKey: "PUBLIC_API_URL"},
			wantTarget: PublicationTargetAPI,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			ResetForTesting(dir)
			run := testConfig(3101, 512)
			run.ProjectPath = dir
			config := ProjectConfig{
				Run: run, Health: DefaultHealthConfig(),
				Publishing:      PublishingConfig{Mode: PublishingModeTemporary},
				Services:        testCase.services,
				BackendEndpoint: testCase.endpoint,
				Frontend:        testCase.frontend,
			}
			config.Services[0].SecretRefs = map[string]string{"DATABASE_URL": "legacy/service"}
			scan := testScan("v2-project")
			scan.ProjectPath = dir
			envelope := ProjectsEnvelope{SchemaVersion: 2, Projects: []PersistedProjectEntry{{
				ProjectID: "v2-project", Scan: scan, Config: config, ConfigRevision: 7,
			}}}
			source, err := json.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "projects.json")
			if err := os.WriteFile(path, source, 0600); err != nil {
				t.Fatal(err)
			}
			if err := LoadPersisted(); err != nil {
				t.Fatal(err)
			}
			project, err := SnapshotProject("v2-project")
			if err != nil {
				t.Fatal(err)
			}
			if project.ConfigRevision != 7 || project.Status != StatusStopped {
				t.Fatalf("migration changed revision/status: %+v", project)
			}
			if project.Config.Publishing.Target != testCase.wantTarget {
				t.Fatalf("publication target = %q, want %q", project.Config.Publishing.Target, testCase.wantTarget)
			}
			if project.Config.Services[0].ServiceID != testCase.services[0].ServiceID || !reflect.DeepEqual(project.Config.Services[0].DevCommand, testCase.services[0].DevCommand) {
				t.Fatalf("service identity/command changed: %+v", project.Config.Services[0])
			}
			reference := project.Config.Services[0].SecretRefs["DATABASE_URL"]
			if _, err := uuid.Parse(reference); err != nil {
				t.Fatalf("legacy secret reference was not migrated to opaque ID: %q", reference)
			}
			if testCase.endpoint != nil {
				if key, ok := project.Config.BackendEndpoint.BindingFor(EndpointConsumerBrowser); !ok || key != testCase.endpoint.EndpointEnvKey {
					t.Fatalf("backend binding = %+v", project.Config.BackendEndpoint.Bindings)
				}
			}
			if testCase.frontend != nil {
				if key, ok := project.Config.Frontend.BindingFor(EndpointConsumerServer); !ok || key != testCase.frontend.EnvKey {
					t.Fatalf("frontend binding = %+v", project.Config.Frontend.Bindings)
				}
			}
			for _, service := range project.Config.Services {
				if !authorizedRootContains(project.Config.AuthorizedRoots, service.RootDir) {
					t.Fatalf("service root was not authorized: %s", service.RootDir)
				}
			}
			backup, err := os.ReadFile(path + ".v2.bak")
			if err != nil || string(backup) != string(source) {
				t.Fatalf("v2 backup was not preserved: %v", err)
			}
			var saved ProjectsEnvelope
			if err := json.Unmarshal(mustRead(t, path), &saved); err != nil {
				t.Fatal(err)
			}
			if saved.SchemaVersion != 3 {
				t.Fatalf("persisted schema version = %d", saved.SchemaVersion)
			}
		})
	}
}

func TestPersistFutureSchemaAndBackupFailurePreserveSourceBytes(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	future := []byte(`{"schemaVersion":4,"revision":1,"projects":[]}`)
	path := filepath.Join(dir, "projects.json")
	if err := os.WriteFile(path, future, 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadPersisted(); err == nil {
		t.Fatal("expected future schema to be rejected")
	}
	if string(mustRead(t, path)) != string(future) {
		t.Fatal("future schema source bytes changed")
	}

	v2 := []byte(`{"schemaVersion":2,"revision":1,"projects":[]}`)
	if err := os.WriteFile(path, v2, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".v2.bak", 0700); err != nil {
		t.Fatal(err)
	}
	if err := LoadPersisted(); err == nil {
		t.Fatal("expected backup failure to stop migration")
	}
	if string(mustRead(t, path)) != string(v2) {
		t.Fatal("failed migration changed source bytes")
	}
}

func TestMigrationRejectsNonregularBackup(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	source := []byte(`{"schemaVersion":2,"revision":1,"projects":[]}`)
	path := filepath.Join(dir, "projects.json")
	if err := os.WriteFile(path, source, 0600); err != nil {
		t.Fatal(err)
	}
	// An existing backup must be a regular file, not another path with matching bytes.
	if err := os.Symlink(path, path+".v2.bak"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := LoadPersisted(); err == nil {
		t.Fatal("migration accepted a symlink as its backup")
	}
	if !reflect.DeepEqual(mustRead(t, path), source) {
		t.Fatal("failed migration changed source bytes")
	}
}

func TestFailedProjectLoadDoesNotExposePartialRegistry(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	valid := v2Service("web", ServiceRoleWeb, dir, 3101)
	invalid := valid
	invalid.Port = -1
	entries := []PersistedProjectEntry{
		{ProjectID: "valid", Scan: testScan("valid"), Config: ProjectConfig{Services: []ServiceConfig{valid}}},
		{ProjectID: "invalid", Scan: testScan("invalid"), Config: ProjectConfig{Services: []ServiceConfig{invalid}}},
	}
	data, err := json.Marshal(ProjectsEnvelope{SchemaVersion: CurrentSchemaVersion, Projects: entries})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "projects.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadPersisted(); err == nil {
		t.Fatal("invalid project accepted")
	}
	if len(ListProjects()) != 0 {
		t.Fatal("partial projects exposed to login recovery")
	}
	if !reflect.DeepEqual(mustRead(t, path), data) {
		t.Fatal("failed load changed source")
	}
}

func TestPrepareApplicationConfigResolvesWorkspaceAlias(t *testing.T) {
	workspace, outside := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	scan := &scanner.ApplicationScanResult{RootDir: alias}
	cfg := ProjectConfig{Run: processRunConfig(alias), Services: []ServiceConfig{v2Service("web", ServiceRoleWeb, alias, 3110)}}
	prepared, err := PrepareApplicationConfig(scan, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Run.ProjectPath != root || !authorizedRootContains(prepared.AuthorizedRoots, root) {
		t.Fatalf("workspace not canonical: %q, %v", prepared.Run.ProjectPath, prepared.AuthorizedRoots)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "escape")); err != nil {
		t.Fatal(err)
	}
	cfg.Services[0].RootDir = filepath.Join(alias, "escape")
	if _, err := PrepareApplicationConfig(scan, cfg); err == nil {
		t.Fatal("service link escaped workspace")
	}
	cfg.AuthorizedRoots = []string{filepath.Join(alias, "escape")}
	if _, err := PrepareApplicationConfig(scan, cfg); err != nil {
		t.Fatal(err)
	}
}
func TestPrepareApplicationConfigRejectsForgedRootAndPersistsExplicitSelection(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	scan := &scanner.ApplicationScanResult{RootDir: workspace}
	service := v2Service("frontend", ServiceRoleFrontend, outside, 3110)
	forged := ProjectConfig{Run: testConfig(3110, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig(), Services: []ServiceConfig{service}}
	if _, err := PrepareApplicationConfig(scan, forged); err == nil {
		t.Fatal("expected forged service root to be rejected")
	}
	forged.AuthorizedRoots = []string{outside}
	config, err := PrepareApplicationConfig(scan, forged)
	if err != nil {
		t.Fatal(err)
	}
	if !authorizedRootContains(config.AuthorizedRoots, outside) || !authorizedRootContains(config.AuthorizedRoots, workspace) {
		t.Fatalf("explicit roots were not persisted: %+v", config.AuthorizedRoots)
	}
}

func TestProjectConfigCloneIsolatesSchemaV3Fields(t *testing.T) {
	config := ProjectConfig{
		AuthorizedRoots: []string{"/tmp/root"},
		Services: []ServiceConfig{{
			ServiceID: "service", Role: ServiceRoleFrontend, RootDir: "/tmp/service", RuntimeKind: RuntimeKindNative,
			Runtime: ServiceRuntimeNode, Port: 3111, Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
			RuntimeSelection: &RuntimeSelectionConfig{Source: RuntimeSourceManaged, CatalogID: "node-22"},
			Recipe:           &RecipeConfig{ID: "node-package", DevScript: "dev", BuildScript: "build", PreviewScript: "preview"},
			EnvBindings:      map[string]string{"PUBLIC": "value"},
			SecretRefs:       map[string]string{"DATABASE_URL": "11111111-1111-4111-8111-111111111111"},
			Docker:           &DockerServiceConfig{AuthorizedComposePaths: []string{"/tmp/docker-compose.yml"}, SelectedService: "web", DeclaredContainerPort: 3111, WritableMountSubpaths: []string{"storage"}},
		}},
		Frontend:        &FrontendConfig{ConnectionID: "conn", ProjectID: "prj", Target: FrontendTargetPreview, Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "API_URL"}}},
		BackendEndpoint: &BackendEndpointConfig{Mode: EndpointModeLocal, APIPrefix: "/api", Bindings: []EndpointBinding{{Consumer: EndpointConsumerBrowser, EnvKey: "API_URL"}}, AllowedOrigins: []string{"https://example.com"}},
	}
	clone := cloneProjectConfig(config)
	config.AuthorizedRoots[0] = "/tmp/changed"
	config.Services[0].RuntimeSelection.CatalogID = "changed"
	config.Services[0].Recipe.DevScript = "changed"
	config.Services[0].EnvBindings["PUBLIC"] = "changed"
	config.Services[0].SecretRefs["DATABASE_URL"] = "22222222-2222-4222-8222-222222222222"
	config.Services[0].Docker.AuthorizedComposePaths[0] = "/tmp/changed.yml"
	config.Services[0].Docker.WritableMountSubpaths[0] = "changed"
	config.Frontend.Bindings[0].EnvKey = "CHANGED"
	config.BackendEndpoint.Bindings[0].EnvKey = "CHANGED"
	config.BackendEndpoint.AllowedOrigins[0] = "https://changed.example.com"
	if clone.AuthorizedRoots[0] != "/tmp/root" || clone.Services[0].RuntimeSelection.CatalogID != "node-22" || clone.Services[0].Recipe.DevScript != "dev" {
		t.Fatal("nested schema-v3 ownership was aliased")
	}
	if clone.Services[0].EnvBindings["PUBLIC"] != "value" || clone.Services[0].SecretRefs["DATABASE_URL"] != "11111111-1111-4111-8111-111111111111" {
		t.Fatal("service maps were aliased")
	}
	if clone.Services[0].Docker.AuthorizedComposePaths[0] != "/tmp/docker-compose.yml" || clone.Services[0].Docker.WritableMountSubpaths[0] != "storage" {
		t.Fatal("Docker configuration was aliased")
	}
	if clone.Frontend.Bindings[0].EnvKey != "API_URL" || clone.BackendEndpoint.Bindings[0].EnvKey != "API_URL" || clone.BackendEndpoint.AllowedOrigins[0] != "https://example.com" {
		t.Fatal("endpoint bindings were aliased")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
