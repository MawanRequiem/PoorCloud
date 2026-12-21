package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPersistMissingFile(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	if err := LoadPersisted(); err != nil {
		t.Fatalf("LoadPersisted on missing file should return nil, got: %v", err)
	}
	if len(ListProjects()) != 0 {
		t.Fatalf("expected 0 projects, got %d", len(ListProjects()))
	}
}

func TestPersistLegacyMigration(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	// Create a real directory for the project so ValidatePath succeeds
	projectDir := filepath.Join(testDir, "test-legacy-app")
	if err := os.Mkdir(projectDir, 0755); err != nil {
		t.Fatal(err)
	}

	legacyJSON := `[
  {
    "projectID": "legacy-id-123",
    "scan": {
      "name": "LegacyApp",
      "version": "1.0.0",
      "framework": "vite",
      "projectPath": "` + filepath.ToSlash(projectDir) + `"
    },
    "config": {
      "projectPath": "` + filepath.ToSlash(projectDir) + `",
      "runtime": "node",
      "scriptName": "dev",
      "port": 3001,
      "memoryMB": 512,
      "cpuCores": 1.0
    }
  }
]`

	projectsPath := filepath.Join(testDir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte(legacyJSON), 0600); err != nil {
		t.Fatal(err)
	}

	if err := LoadPersisted(); err != nil {
		t.Fatalf("LoadPersisted on legacy file failed: %v", err)
	}

	// 1. Verify backup file was created
	bakPath := projectsPath + ".bak"
	bakData, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s to exist: %v", bakPath, err)
	}
	if string(bakData) != legacyJSON {
		t.Fatalf("backup file content mismatch: got %s", string(bakData))
	}

	// 2. Verify project was restored as stopped with PublishingModeOff
	projects := ListProjects()
	if len(projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(projects))
	}
	p := projects[0]
	if p.ProjectID != "legacy-id-123" {
		t.Errorf("expected projectID 'legacy-id-123', got %q", p.ProjectID)
	}
	if p.Status != "stopped" || p.ProcessStatus != "stopped" {
		t.Errorf("expected status 'stopped', got status=%q processStatus=%q", p.Status, p.ProcessStatus)
	}
	if p.Config.Publishing.Mode != PublishingModeOff {
		t.Errorf("expected legacy publishing mode to be 'off', got %q", p.Config.Publishing.Mode)
	}
	if p.Config.Health.ExpectedStatus != 200 {
		t.Errorf("expected default health status 200, got %d", p.Config.Health.ExpectedStatus)
	}
	if len(p.Config.Services) != 1 || p.Config.Services[0].DevCommand.Executable != "npm" {
		t.Fatalf("legacy project did not migrate to a launchable npm service: %+v", p.Config.Services)
	}
}

func TestPersistV1MigratesManagedPackageCommands(t *testing.T) {
	for _, test := range []struct {
		runtime    string
		framework  string
		executable string
		args       []string
	}{
		{runtime: "node", framework: "vite", executable: "npm", args: []string{"run", "dev", "--", "--port", "{port}", "--strictPort", "--host", "{host}"}},
		{runtime: "bun", framework: "next", executable: "bun", args: []string{"run", "dev", "-p", "{port}", "--hostname", "{host}"}},
	} {
		t.Run(test.runtime, func(t *testing.T) {
			dir := t.TempDir()
			ResetForTesting(dir)
			run := testConfig(3101, 512)
			run.Runtime, run.ProjectPath = test.runtime, dir
			scan := testScan("migration")
			scan.Framework, scan.ProjectPath = test.framework, dir
			envelope := ProjectsEnvelope{SchemaVersion: 1, Projects: []PersistedProjectEntry{{
				ProjectID: "migrated", Scan: scan,
				Config: ProjectConfig{Run: run, Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig()},
			}}}
			data, err := json.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "projects.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := LoadPersisted(); err != nil {
				t.Fatal(err)
			}
			project, err := SnapshotProject("migrated")
			if err != nil {
				t.Fatal(err)
			}
			if len(project.Config.Services) != 1 {
				t.Fatal("v1 project did not produce a managed service")
			}
			command := project.Config.Services[0].DevCommand
			if command == nil || command.Executable != test.executable || !reflect.DeepEqual(command.Args, test.args) {
				t.Fatalf("migrated command = %+v, expected %s %v", command, test.executable, test.args)
			}
			backup, err := os.ReadFile(filepath.Join(dir, "projects.json.v1.bak"))
			if err != nil || string(backup) != string(data) {
				t.Fatal("migration did not preserve the original v1 configuration")
			}
		})
	}
}

func TestPersistV1PreservesExistingStructuredCommand(t *testing.T) {
	dir := t.TempDir()
	ResetForTesting(dir)
	command := &StructuredCommand{Executable: "custom-server", Args: []string{"--value", "text with spaces", "{port}"}}
	scan := testScan("custom")
	scan.ProjectPath = dir
	config := ProjectConfig{
		Run: testConfig(3101, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig(),
		Services: []ServiceConfig{{ServiceID: "custom-web", Role: ServiceRoleWeb, RootDir: dir, RuntimeKind: RuntimeKindNative, Runtime: ServiceRuntimeCustom, DevCommand: command, Port: 3101, CPUCores: 1, MemoryMB: 512}},
	}
	envelope := ProjectsEnvelope{SchemaVersion: 1, Projects: []PersistedProjectEntry{{ProjectID: "custom", Scan: scan, Config: config}}}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadPersisted(); err != nil {
		t.Fatal(err)
	}
	project, err := SnapshotProject("custom")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(project.Config.Services[0].DevCommand, command) {
		t.Fatal("migration rewrote user-supplied structured argv")
	}
}

func TestPersistDuplicateIDsDeduplicated(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	projectDir := filepath.Join(testDir, "dup-app")
	_ = os.Mkdir(projectDir, 0755)

	envelopeJSON := `{
  "schemaVersion": 1,
  "revision": 1,
  "projects": [
    {
      "projectID": "same-uuid",
      "scan": { "name": "FirstInstance", "projectPath": "` + filepath.ToSlash(projectDir) + `" },
      "config": {
        "run": { "projectPath": "` + filepath.ToSlash(projectDir) + `", "runtime": "node", "scriptName": "dev", "port": 3000, "memoryMB": 256, "cpuCores": 1 },
        "health": { "path": "/", "expectedStatus": 200, "startupSeconds": 45 },
        "publishing": { "mode": "off" }
      }
    },
    {
      "projectID": "same-uuid",
      "scan": { "name": "DuplicateInstance", "projectPath": "` + filepath.ToSlash(projectDir) + `" },
      "config": {
        "run": { "projectPath": "` + filepath.ToSlash(projectDir) + `", "runtime": "node", "scriptName": "dev", "port": 3001, "memoryMB": 256, "cpuCores": 1 },
        "health": { "path": "/", "expectedStatus": 200, "startupSeconds": 45 },
        "publishing": { "mode": "off" }
      }
    }
  ]
}`

	projectsPath := filepath.Join(testDir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte(envelopeJSON), 0600); err != nil {
		t.Fatal(err)
	}

	if err := LoadPersisted(); err != nil {
		t.Fatalf("LoadPersisted failed: %v", err)
	}

	projects := ListProjects()
	if len(projects) != 1 {
		t.Fatalf("expected 1 project after deduplication, got %d", len(projects))
	}
	if projects[0].Name != "FirstInstance" {
		t.Errorf("expected first instance to be retained, got %q", projects[0].Name)
	}
}

func TestPersistCorruptFilePreserved(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	corruptContent := `{"schemaVersion": 1, invalid json truncate`
	projectsPath := filepath.Join(testDir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte(corruptContent), 0600); err != nil {
		t.Fatal(err)
	}

	err := LoadPersisted()
	if err == nil {
		t.Fatal("expected LoadPersisted to return error on corrupt JSON, got nil")
	}

	var corruptErr *ErrConfigCorrupt
	if !errors.As(err, &corruptErr) {
		t.Fatalf("expected ErrConfigCorrupt, got: %T: %v", err, err)
	}

	// Verify the original bytes remain intact on disk
	data, readErr := os.ReadFile(projectsPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != corruptContent {
		t.Fatalf("corrupt content was modified on disk! got: %q", string(data))
	}
}

func TestPersistUnknownNewerSchema(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	futureJSON := `{
  "schemaVersion": 99,
  "revision": 1,
  "projects": []
}`
	projectsPath := filepath.Join(testDir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte(futureJSON), 0600); err != nil {
		t.Fatal(err)
	}

	err := LoadPersisted()
	if err == nil {
		t.Fatal("expected error on newer schema version 99, got nil")
	}
	if !strings.Contains(err.Error(), "unsupported newer schema version 99") {
		t.Errorf("expected newer schema error message, got: %v", err)
	}
}

func TestPersistMissingPathNeedsAttention(t *testing.T) {
	testDir := t.TempDir()
	ResetForTesting(testDir)

	nonexistentPath := filepath.Join(testDir, "deleted-folder")

	envelopeJSON := `{
  "schemaVersion": 1,
  "revision": 1,
  "projects": [
    {
      "projectID": "missing-folder-proj",
      "scan": { "name": "MissingFolderApp", "projectPath": "` + filepath.ToSlash(nonexistentPath) + `" },
      "config": {
        "run": { "projectPath": "` + filepath.ToSlash(nonexistentPath) + `", "runtime": "node", "scriptName": "dev", "port": 3000, "memoryMB": 256, "cpuCores": 1 },
        "health": { "path": "/", "expectedStatus": 200, "startupSeconds": 45 },
        "publishing": { "mode": "off" }
      }
    }
  ]
}`
	projectsPath := filepath.Join(testDir, "projects.json")
	if err := os.WriteFile(projectsPath, []byte(envelopeJSON), 0600); err != nil {
		t.Fatal(err)
	}

	if err := LoadPersisted(); err != nil {
		t.Fatalf("LoadPersisted failed: %v", err)
	}

	projects := ListProjects()
	if len(projects) != 1 {
		t.Fatalf("expected project to be retained, got %d projects", len(projects))
	}
	p := projects[0]
	if !p.NeedsAttention {
		t.Error("expected project with nonexistent folder to have NeedsAttention == true")
	}
	if p.AttentionReason == "" {
		t.Error("expected non-empty AttentionReason")
	}
}
