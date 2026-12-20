package projects

import (
	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultAuthorizationAndMetadataNeverContainsSecret(t *testing.T) {
	dir := t.TempDir()
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	item, err := CreateVaultSecret("database", "secret-value-for-test", keyring.StorageModeSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolveVaultSecret(item.ID, "p", "s", "DATABASE_URL"); err == nil {
		t.Fatal("unapproved consumer accepted")
	}
	if err := authorizeVaultConsumer(item.ID, VaultConsumer{ProjectID: "p", ServiceID: "s", EnvKey: "DATABASE_URL"}); err != nil {
		t.Fatal(err)
	}
	value, err := resolveVaultSecret(item.ID, "p", "s", "DATABASE_URL")
	if err != nil || value != "secret-value-for-test" {
		t.Fatalf("authorized credential resolution failed: %v", err)
	}
	consumer := VaultConsumer{ProjectID: "p", ServiceID: "s", EnvKey: "DATABASE_URL"}
	if _, err := RotateVaultSecret(item.ID, "new-secret", item.Version, nil); err == nil {
		t.Fatal("rotation accepted stale consumer review")
	}
	if _, err := RotateVaultSecret(item.ID, "new-secret", item.Version, []VaultConsumer{consumer}); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveVaultSecret(item.ID, "p", "s", "DATABASE_URL"); err != nil || got != "new-secret" {
		t.Fatal("rotation failed")
	}
	data, err := os.ReadFile(filepath.Join(dir, "vault.json"))
	if err != nil || (strings.Contains(string(data), value) || strings.Contains(string(data), "new-secret")) {
		t.Fatal("plaintext secret in vault metadata")
	}
}
