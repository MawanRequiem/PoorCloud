package keyring

import (
	"testing"
)

func TestValidateIdentifier(t *testing.T) {
	valid := []string{
		"service",
		"token",
		"connection-123",
		"app_secret_v1",
		"cloudflare.token",
	}
	for _, id := range valid {
		if err := ValidateIdentifier(id); err != nil {
			t.Errorf("expected valid identifier %q, got: %v", id, err)
		}
	}

	invalid := []string{
		"",
		" ",
		"../traversal",
		"service/key",
		"service\\key",
		"..",
		"token$with$special#chars",
		"key with space",
		" leading-space",
		"trailing-space ",
	}
	for _, id := range invalid {
		if err := ValidateIdentifier(id); err == nil {
			t.Errorf("expected invalid identifier %q to fail, got nil", id)
		}
	}
}

func TestSessionCredentials(t *testing.T) {
	service := "test-session-svc"
	key := "token-abc"
	value := "super-secret-token-12345"

	// Initially not found
	if HasSecret(service, key) {
		t.Fatal("secret should not exist initially")
	}

	// Store in session
	if err := StoreSessionSecret(service, key, value); err != nil {
		t.Fatalf("StoreSessionSecret: %v", err)
	}

	if !HasSecret(service, key) {
		t.Fatal("secret should exist after StoreSessionSecret")
	}

	retrieved, mode, err := GetSecretWithMode(service, key)
	if err != nil {
		t.Fatalf("GetSecretWithMode: %v", err)
	}
	if retrieved != value {
		t.Fatalf("expected value %q, got %q", value, retrieved)
	}
	if mode != StorageModeSession {
		t.Fatalf("expected storage mode %q, got %q", StorageModeSession, mode)
	}

	// Delete secret
	if err := DeleteSecret(service, key); err != nil {
		t.Fatalf("DeleteSecret: %v", err)
	}

	if HasSecret(service, key) {
		t.Fatal("secret should not exist after DeleteSecret")
	}
}

func TestStoreSecretIdentifierRejection(t *testing.T) {
	if _, err := StoreSecret("../bad-svc", "key", "val"); err == nil {
		t.Error("expected error with traversal in service, got nil")
	}
	if _, err := StoreSecret("svc", "../bad-key", "val"); err == nil {
		t.Error("expected error with traversal in key, got nil")
	}
}
