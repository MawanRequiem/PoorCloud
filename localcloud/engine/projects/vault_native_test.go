package projects

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

func TestVaultNativeSecureRotation(t *testing.T) {
	if runtime.GOOS != "windows" && !(runtime.GOOS == "linux" && os.Getenv("POORCLOUD_TEST_SECRET_SERVICE") == "1") {
		t.Skip("requires DPAPI or an isolated, unlocked Secret Service")
	}
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	if runtime.GOOS == "linux" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Fatal("start an isolated session bus before enabling native vault acceptance")
	}
	core.SetStorageDir(dir)
	t.Cleanup(core.ResetStorageDir)
	item, err := CreateVaultSecret("fixture", "fixture-before-rotation", keyring.StorageModeSecure)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyring.DeleteSecret(vaultNamespace, vaultKey(item)) })
	if item.StorageMode != keyring.StorageModeSecure {
		t.Fatal("vault fell back to session storage")
	}
	consumer := VaultConsumer{ProjectID: "p", ServiceID: "backend", EnvKey: "DATABASE_URL"}
	if _, err := authorizeVaultConsumer(item.ID, consumer); err != nil {
		t.Fatal(err)
	}
	next, err := RotateVaultSecret(item.ID, "fixture-after-rotation", item.Version, []VaultConsumer{consumer})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyring.DeleteSecret(vaultNamespace, vaultKey(next)) })
	if next.StorageMode != keyring.StorageModeSecure || keyring.HasSecret(vaultNamespace, vaultKey(item)) {
		t.Fatal("rotation lost secure storage or kept the old version")
	}
	if value, mode, err := keyring.GetSecretWithMode(vaultNamespace, vaultKey(next)); err != nil || mode != keyring.StorageModeSecure || value != "fixture-after-rotation" {
		t.Fatal("rotated credential was not recoverable from native storage")
	}
	paths := []string{filepath.Join(dir, "vault.json")}
	if runtime.GOOS == "windows" {
		paths = append(paths, filepath.Join(dir, "localcloud", "secrets", vaultNamespace, vaultKey(next)+".enc"))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 || bytes.Contains(data, []byte("fixture-before-rotation")) || bytes.Contains(data, []byte("fixture-after-rotation")) {
			t.Fatal("vault metadata or protected payload missing or exposed")
		}
	}
	if err := keyring.DeleteSecret(vaultNamespace, vaultKey(next)); err != nil || keyring.HasSecret(vaultNamespace, vaultKey(next)) {
		t.Fatal("deleted credential remained accessible")
	}
}
