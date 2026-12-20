package projects

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

func registerSecretServiceProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ResetForTesting(dir)
	config := ProjectConfig{
		Run: testConfig(3120, 512), Health: DefaultHealthConfig(), Publishing: DefaultPublishingConfig(),
		Services: []ServiceConfig{
			{
				ServiceID: "backend", Role: ServiceRoleBackend, RootDir: dir, RuntimeKind: RuntimeKindNative,
				Runtime: ServiceRuntimeNode, DevCommand: &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}},
				Port: 3120, BindAddress: "127.0.0.1", Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
			},
			{
				ServiceID: "frontend", Role: ServiceRoleFrontend, RootDir: dir, RuntimeKind: RuntimeKindNative,
				Runtime: ServiceRuntimeNode, DevCommand: &StructuredCommand{Executable: "npm", Args: []string{"run", "dev"}},
				Port: 3121, BindAddress: "127.0.0.1", Health: DefaultHealthConfig(), MemoryMB: 512, CPUCores: 1,
			},
		},
		AuthorizedRoots: []string{dir},
	}
	id, err := RegisterProjectWithConfig(testScan("secrets"), config)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServiceSecretsUseOwnedOpaqueReferences(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	record, err := SetServiceSecret(ServiceSecretWriteRequest{
		ProjectID: projectID, ServiceID: "backend", EnvKey: "DATABASE_URL",
		Value: "database-secret", StorageMode: keyring.StorageModeSession,
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.ReferenceID == "" || record.StorageMode != keyring.StorageModeSession || strings.Contains(strings.ToLower(strings.Join([]string{record.ProjectID, record.ServiceID, record.EnvKey, record.ReferenceID}, " ")), "database-secret") {
		t.Fatalf("secret record leaked or omitted ownership: %+v", record)
	}
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	backend := project.Config.Services[0]
	resolved, err := ResolveServiceSecrets(projectID, backend)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Env["DATABASE_URL"] != "database-secret" || len(resolved.RedactValues) != 1 || resolved.RedactValues[0] != "database-secret" {
		t.Fatalf("owned secret was not resolved: %+v", resolved)
	}

	missing := backend
	missing.SecretRefs["DATABASE_URL"] = uuid.NewString()
	if _, err := ResolveServiceSecrets(projectID, missing); err == nil {
		t.Fatal("expected missing secret reference to fail")
	}
	crossService := project.Config.Services[1]
	crossService.SecretRefs = map[string]string{"DATABASE_URL": backend.SecretRefs["DATABASE_URL"]}
	if _, err := ResolveServiceSecrets(projectID, crossService); err == nil {
		t.Fatal("expected cross-service secret reference to fail")
	}
	provider := backend
	provider.SecretRefs = map[string]string{"VERCEL_TOKEN": backend.SecretRefs["DATABASE_URL"]}
	if _, err := ResolveServiceSecrets(projectID, provider); err == nil {
		t.Fatal("expected provider credential key to fail")
	}
}

func TestEnvironmentImportAcceptsLiteralAssignmentsOnly(t *testing.T) {
	got, err := ParseEnvironmentImport([]byte("# config\r\nAPP_MODE=development\r\nLABEL='two words'\r\nEMPTY=\r\n"))
	if err != nil || len(got) != 3 || got["APP_MODE"] != "development" || got["LABEL"] != "two words" || got["EMPTY"] != "" {
		t.Fatalf("import = %v, %v", got, err)
	}
	for _, invalid := range []string{"X=${TOKEN}", "X=$(command)", "X=ok\nx=duplicate", "VERCEL_TOKEN=private", "X=\"unterminated", "X=foo # comment", "X=a\x00b"} {
		if _, err := ParseEnvironmentImport([]byte(invalid)); err == nil {
			t.Fatal("unsupported, duplicate or reserved assignment accepted")
		}
	}
}

func TestServiceEnvironmentOptInOverrides(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	if err := core.SaveConfig(&core.AppConfig{Environment: map[string]string{"APP_MODE": "global", "REGION": "local"}}); err != nil {
		t.Fatal(err)
	}
	id := registerSecretServiceProject(t)
	if err := changeProject(id, func(p *Project) error {
		p.Config.Environment = map[string]string{"APP_MODE": "project", "WORKSPACE": "demo"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	service := p.Config.Services[0]
	service.EnvBindings = map[string]string{"APP_MODE": "service"}
	for _, optIn := range []bool{false, true} {
		service.InheritEnvironment = optIn
		env, _, err := serviceEnvironment(id, service, true)
		if err != nil || env["APP_MODE"] != "service" || (env["REGION"] == "local") != optIn || (env["WORKSPACE"] == "demo") != optIn {
			t.Fatalf("inherit=%t: %v (%v)", optIn, env, err)
		}
	}
}

func TestServiceSecretWriteRejectsUnsafeKeysAndBrowserBuildRemovesSecrets(t *testing.T) {
	projectID := registerSecretServiceProject(t)
	for _, key := range []string{"HOST", "PORT", "VERCEL_TOKEN", "CF_API_TOKEN", "BAD=KEY"} {
		if _, err := SetServiceSecret(ServiceSecretWriteRequest{
			ProjectID: projectID, ServiceID: "backend", EnvKey: key,
			Value: "value", StorageMode: keyring.StorageModeSession,
		}); err == nil {
			t.Fatalf("expected unsafe key %q to be rejected", key)
		}
	}
	if _, err := SetServiceSecret(ServiceSecretWriteRequest{
		ProjectID: projectID, ServiceID: "backend", EnvKey: "DATABASE_URL",
		Value: "database-secret", StorageMode: keyring.StorageModeSession,
	}); err != nil {
		t.Fatal(err)
	}
	project, err := SnapshotProject(projectID)
	if err != nil {
		t.Fatal(err)
	}
	service := project.Config.Services[0]
	service.EnvBindings = map[string]string{"DATABASE_URL": "non-secret collision"}
	env, removeKeys, err := serviceEnvironment(projectID, service, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := env["DATABASE_URL"]; exists {
		t.Fatal("browser build environment received a service secret")
	}
	if len(removeKeys) != 1 || removeKeys[0] != "DATABASE_URL" {
		t.Fatalf("browser build inherited-secret removal keys = %+v", removeKeys)
	}
}
