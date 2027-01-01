package projects

import (
	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevokeVaultSecretRemovesBindingAndAuthorization(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	id := registerSecretServiceProject(t)
	consumer := VaultConsumer{ProjectID: id, ServiceID: "backend", EnvKey: "DATABASE_URL"}
	item, err := CreateVaultSecret("database", "fixture-secret", keyring.StorageModeSession)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyring.DeleteSecret(vaultNamespace, vaultKey(item)) })
	if err := BindVaultSecret(item.ID, consumer); err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := RevokeVaultSecret(item.ID, consumer); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveVaultSecret(item.ID, id, consumer.ServiceID, consumer.EnvKey); err == nil {
		t.Fatal("revoked consumer resolved its old reference")
	}
	after, err := SnapshotProject(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Config.Services[0].SecretRefs[consumer.EnvKey] != "" || after.ConfigRevision != before.ConfigRevision+1 {
		t.Fatalf("revocation did not persist the updated binding and revision: %+v", after.Config.Services[0].SecretRefs)
	}
}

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
	if _, err := authorizeVaultConsumer(item.ID, VaultConsumer{ProjectID: "p", ServiceID: "s", EnvKey: "DATABASE_URL"}); err != nil {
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
