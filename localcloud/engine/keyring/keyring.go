package keyring

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

type StorageMode string

const (
	StorageModeSecure  StorageMode = "secure"  // OS Keyring (D-Bus / DPAPI)
	StorageModeSession StorageMode = "session" // In-memory session only
)

var validIdentifierRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`)

// ValidateIdentifier ensures service and key strings are safe identifiers and do not contain path traversal.
func ValidateIdentifier(id string) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return fmt.Errorf("credential identifier cannot be empty")
	}
	if trimmed != id {
		return fmt.Errorf("credential identifier cannot contain surrounding whitespace: %s", id)
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "..") {
		return fmt.Errorf("credential identifier contains illegal path characters: %s", id)
	}
	if !validIdentifierRegex.MatchString(trimmed) {
		return fmt.Errorf("credential identifier must contain only alphanumeric characters, dashes, underscores, and dots: %s", id)
	}
	return nil
}

// In-memory session credentials store for session-only credentials
// or fallback when OS keyring is unavailable.
var (
	sessionMu      sync.RWMutex
	sessionSecrets = make(map[string]string)
)

func sessionKey(service, key string) string {
	return service + "::" + key
}

// StoreSecret stores a credential securely via OS keyring. If sessionOnly is true
// or OS keyring is unavailable, it stores the credential in memory for this session only.
func StoreSecret(service, key, value string) (StorageMode, error) {
	if err := ValidateIdentifier(service); err != nil {
		return "", err
	}
	if err := ValidateIdentifier(key); err != nil {
		return "", err
	}

	// Try OS Keyring
	err := storeSecretPlatform(service, key, value)
	if err == nil {
		stored, readErr := getSecretPlatform(service, key)
		if readErr != nil || stored != value {
			err = fmt.Errorf("secure credential read-back failed")
		}
	}
	if err == nil {
		// Clean up any session copy if OS keyring succeeded
		sessionMu.Lock()
		delete(sessionSecrets, sessionKey(service, key))
		sessionMu.Unlock()
		return StorageModeSecure, nil
	}
	// A platform write can succeed while read-back fails. Remove that entry
	// before falling back to session memory so one credential cannot have two
	// conflicting lifetimes or leave an unreachable orphan in the keyring.
	_ = deleteSecretPlatform(service, key)

	// Fallback to in-memory session only; never write unencrypted or weakly-keyed files to disk.
	sessionMu.Lock()
	sessionSecrets[sessionKey(service, key)] = value
	sessionMu.Unlock()

	return StorageModeSession, nil
}

// StoreSessionSecret stores a credential strictly in memory for the current session.
func StoreSessionSecret(service, key, value string) error {
	if err := ValidateIdentifier(service); err != nil {
		return err
	}
	if err := ValidateIdentifier(key); err != nil {
		return err
	}

	sessionMu.Lock()
	sessionSecrets[sessionKey(service, key)] = value
	sessionMu.Unlock()
	return nil
}

// GetSecret retrieves a credential. It checks the in-memory session store first,
// then the OS keyring.
func GetSecret(service, key string) (string, error) {
	val, _, err := GetSecretWithMode(service, key)
	return val, err
}

// GetSecretWithMode retrieves a credential along with its storage mode.
func GetSecretWithMode(service, key string) (string, StorageMode, error) {
	if err := ValidateIdentifier(service); err != nil {
		return "", "", err
	}
	if err := ValidateIdentifier(key); err != nil {
		return "", "", err
	}

	// 1. Check session store
	sessionMu.RLock()
	val, ok := sessionSecrets[sessionKey(service, key)]
	sessionMu.RUnlock()
	if ok {
		return val, StorageModeSession, nil
	}

	// 2. Check OS keyring
	val, err := getSecretPlatform(service, key)
	if err == nil {
		return val, StorageModeSecure, nil
	}

	return "", "", fmt.Errorf("secret for %s/%s not found", service, key)
}

// HasSecret checks if a secret exists in session or OS keyring.
func HasSecret(service, key string) bool {
	_, err := GetSecret(service, key)
	return err == nil
}

// DeleteSecret removes a credential from both session memory and OS keyring.
func DeleteSecret(service, key string) error {
	if err := ValidateIdentifier(service); err != nil {
		return err
	}
	if err := ValidateIdentifier(key); err != nil {
		return err
	}

	sKey := sessionKey(service, key)
	sessionMu.Lock()
	delete(sessionSecrets, sKey)
	sessionMu.Unlock()

	// Delete from platform storage. Both Linux and Windows implementations
	// return nil if the item does not exist in platform storage.
	// Any returned error is an actual failure that must be propagated.
	return deleteSecretPlatform(service, key)
}
