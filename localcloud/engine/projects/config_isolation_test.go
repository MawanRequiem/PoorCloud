package projects

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise the public settings/snapshot boundary: a UI draft must not mutate
// the running registry or its persisted revision until a save succeeds.
func registerIsolationProject(t *testing.T, dir string) string {
	t.Helper()
	ResetForTesting(dir)
	config := ProjectConfig{
		Run:        testConfig(3101, 512),
		Health:     DefaultHealthConfig(),
		Publishing: DefaultPublishingConfig(),
		Frontend: &FrontendConfig{
			ConnectionID: "conn_test", ProjectID: "prj_test", Target: FrontendTargetPreview,
			EnvKey: "API_URL", RequestMode: FrontendRequestModeServer,
		},
		Services: []ServiceConfig{{
			ServiceID: "frontend", Role: ServiceRoleFrontend, RootDir: dir,
			RuntimeKind: RuntimeKindNative, Runtime: ServiceRuntimeNode,
			DevCommand:     &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}},
			BuildCommand:   &StructuredCommand{Executable: "npm", Args: []string{"run", "build"}},
			PreviewCommand: &StructuredCommand{Executable: "npm", Args: []string{"run", "preview"}},
			Port:           3101, MemoryMB: 512, CPUCores: 1, Health: DefaultHealthConfig(),
			EnvBindings: map[string]string{"PUBLIC_TITLE": "original"},
			SecretRefs:  map[string]string{"DATABASE_URL": "11111111-1111-4111-8111-111111111111"},
		}},
		BackendEndpoint: &BackendEndpointConfig{
			Mode: EndpointModeExternal, EndpointURL: "https://api.example.com",
			AllowedOrigins: []string{"https://example.com"},
		},
		VercelDelivery: &VercelDeliveryConfig{DeliveryMode: VercelDeliveryGit, SourceServiceID: "frontend"},
	}
	scan := testScan("isolated")
	scan.Scripts = map[string]string{"dev": "vite"}
	scan.Dependencies = map[string]string{"vite": "1.0.0"}
	id, err := RegisterProjectWithConfig(scan, config)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mutateIsolationConfig(config *ProjectConfig) {
	config.Services[0].ServiceID = "changed"
	config.Services[0].DevCommand.Executable = "changed-dev"
	config.Services[0].DevCommand.Args[0] = "changed-dev-arg"
	config.Services[0].BuildCommand.Executable = "changed-build"
	config.Services[0].BuildCommand.Args[0] = "changed-build-arg"
	config.Services[0].PreviewCommand.Executable = "changed-preview"
	config.Services[0].PreviewCommand.Args[0] = "changed-preview-arg"
	config.Services[0].EnvBindings["PUBLIC_TITLE"] = "changed"
	config.Services[0].SecretRefs["DATABASE_URL"] = "22222222-2222-4222-8222-222222222222"
	config.BackendEndpoint.EndpointURL = "https://changed.example.com"
	config.BackendEndpoint.AllowedOrigins[0] = "https://changed.example.com"
	config.Frontend.ProjectID = "prj_changed"
	config.VercelDelivery.SourceServiceID = "changed"
}

func TestSnapshotProjectIsolatesNestedConfiguration(t *testing.T) {
	id := registerIsolationProject(t, t.TempDir())
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	mutateIsolationConfig(&draft.Config)
	draft.ScanResult.Scripts["dev"] = "changed"
	draft.ScanResult.Dependencies["vite"] = "changed"
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Config, after.Config) || !reflect.DeepEqual(before.ScanResult, after.ScanResult) {
		t.Fatal("editing a snapshot changed registry configuration or scanner metadata")
	}
	if after.ConfigRevision != before.ConfigRevision {
		t.Fatal("editing a snapshot changed the configuration revision")
	}
}

func TestFailedNestedCandidateDoesNotLeakToRegistry(t *testing.T) {
	for _, failure := range []string{"validation", "persistence"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			id := registerIsolationProject(t, dir)
			before, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if failure == "persistence" {
				path := filepath.Join(dir, "projects.json")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			err = changeProject(id, func(candidate *Project) error {
				mutateIsolationConfig(&candidate.Config)
				candidate.ConfigRevision++
				if failure == "validation" {
					return fmt.Errorf("invalid draft")
				}
				return nil
			})
			if err == nil {
				t.Fatal("expected candidate rejection")
			}
			after, err := SnapshotProject(id)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before.Config, after.Config) || after.ConfigRevision != before.ConfigRevision {
				t.Fatal("a rejected nested candidate changed the committed configuration")
			}
		})
	}
}

func TestSavedSettingsDoNotRetainCallerReferences(t *testing.T) {
	id := registerIsolationProject(t, t.TempDir())
	draft, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	draft.Config.Services[0].EnvBindings["PUBLIC_TITLE"] = "saved"
	if err := UpdateProjectSettings(id, draft.Config, draft.ConfigRevision); err != nil {
		t.Fatal(err)
	}
	saved, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	mutateIsolationConfig(&draft.Config)
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.Config, after.Config) || saved.ConfigRevision != after.ConfigRevision {
		t.Fatal("editing a submitted settings object changed committed state")
	}
}

func TestDeploymentOperationResultDoesNotAliasRegistry(t *testing.T) {
	id := registerIsolationProject(t, t.TempDir())
	operation, err := BeginFrontendDeployment(id)
	if err != nil {
		t.Fatal(err)
	}
	operationID := operation.OperationID
	operation.OperationID = "changed"
	operation.Status = "deployed"
	operation.DeploymentID = "dpl_changed"
	snapshot, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Deployment.OperationID != operationID || snapshot.Deployment.Status != "syncing" || snapshot.Deployment.DeploymentID != "" {
		t.Fatal("mutating a returned deployment operation changed its committed identity")
	}
}
