//go:build linux

package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"fmt"
	"localcloud/engine/core"
	"os"
	"os/user"
	"path/filepath"

	"github.com/godbus/dbus/v5"
)

func getSecretsDirLinux() (string, error) {
	base, err := core.GetStorageDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "secrets")

	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

func storeSecretPlatform(service, key, value string) error {
	// Secret Service over D-Bus is the only OS-secured persistence mechanism on Linux.
	// We do NOT write unencrypted or weakly-keyed AES fallback files for new writes.
	return storeSecretDBus(service, key, value)
}

func getSecretPlatform(service, key string) (string, error) {
	// Try D-Bus Secret Service first
	if val, err := getSecretDBus(service, key); err == nil {
		return val, nil
	}

	// If not found in D-Bus, check for a legacy encrypted file from earlier versions
	dir, err := getSecretsDirLinux()
	if err != nil {
		return "", err
	}

	filePath := filepath.Join(dir, service, key+".enc")
	encrypted, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}

	return decryptAES(encrypted)
}

func deleteSecretPlatform(service, key string) error {
	dbusErr := deleteSecretDBus(service, key)

	// Clean up legacy fallback file if it exists
	if dir, err := getSecretsDirLinux(); err == nil {
		filePath := filepath.Join(dir, service, key+".enc")
		_ = os.Remove(filePath)
	}

	return dbusErr
}

// storeSecretDBus interacts with Freedesktop Secret Service API over D-Bus
func storeSecretDBus(service, key, value string) error {
	conn, err := dbus.SessionBus()
	if err != nil {
		return fmt.Errorf("D-Bus session bus unavailable: %w", err)
	}

	// Open session (plain text transport over local unix socket)
	obj := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets")
	var session dbus.ObjectPath
	var output dbus.Variant
	call := obj.Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant(""))
	if call.Err != nil {
		return fmt.Errorf("OpenSession failed: %w", call.Err)
	}
	if err := call.Store(&output, &session); err != nil {
		return fmt.Errorf("OpenSession store failed: %w", err)
	}
	defer func() {
		sessionObj := conn.Object("org.freedesktop.secrets", session)
		_ = sessionObj.Call("org.freedesktop.Secret.Session.Close", 0)
	}()

	// Secret structure: [session_path, parameters, value_bytes, content_type]
	secret := struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}{
		Session:     session,
		Parameters:  []byte{},
		Value:       []byte(value),
		ContentType: "text/plain",
	}

	attributes := map[string]string{
		"service":     service,
		"key":         key,
		"application": "localcloud",
	}

	// In Secret Service specification: Attributes belong inside Item properties dictionary
	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label":      dbus.MakeVariant(fmt.Sprintf("LocalCloud - %s/%s", service, key)),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(attributes),
	}

	// Call CreateItem on default collection
	// Signature: CreateItem (IN Dict<String, Variant> properties, IN Secret secret, IN Boolean replace, OUT ObjectPath item, OUT ObjectPath prompt)
	defaultCol := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets/aliases/default")
	var item dbus.ObjectPath
	var prompt dbus.ObjectPath
	createCall := defaultCol.Call("org.freedesktop.Secret.Collection.CreateItem", 0, props, secret, true)
	if createCall.Err != nil {
		return fmt.Errorf("CreateItem failed: %w", createCall.Err)
	}
	if err := createCall.Store(&item, &prompt); err != nil {
		return err
	}
	if prompt != "/" || item == "/" {
		return fmt.Errorf("unlock the default collection before storing credentials")
	}
	return nil
}

func getSecretDBus(service, key string) (string, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return "", fmt.Errorf("D-Bus session bus unavailable: %w", err)
	}

	// Search items by attributes
	defaultCol := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets/aliases/default")
	attributes := map[string]string{
		"service":     service,
		"key":         key,
		"application": "localcloud",
	}
	// Collection.SearchItems returns a single array of matched object paths.
	// (Service.SearchItems returns two arrays: unlocked, locked — but we call the
	// Collection method here.)
	var items []dbus.ObjectPath
	searchCall := defaultCol.Call("org.freedesktop.Secret.Collection.SearchItems", 0, attributes)
	if searchCall.Err != nil {
		return "", fmt.Errorf("SearchItems failed: %w", searchCall.Err)
	}
	if err := searchCall.Store(&items); err != nil {
		return "", err
	}

	if len(items) == 0 {
		return "", fmt.Errorf("secret not found in Secret Service")
	}

	// Open session for retrieval
	obj := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets")
	var session dbus.ObjectPath
	var output dbus.Variant
	openCall := obj.Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant(""))
	if openCall.Err != nil {
		return "", fmt.Errorf("OpenSession failed: %w", openCall.Err)
	}
	if err := openCall.Store(&output, &session); err != nil {
		return "", err
	}
	defer func() {
		sessionObj := conn.Object("org.freedesktop.secrets", session)
		_ = sessionObj.Call("org.freedesktop.Secret.Session.Close", 0)
	}()

	// Call GetSecret on the found item
	itemObj := conn.Object("org.freedesktop.secrets", items[0])
	var secret struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}
	getCall := itemObj.Call("org.freedesktop.Secret.Item.GetSecret", 0, session)
	if getCall.Err != nil {
		return "", fmt.Errorf("GetSecret failed: %w", getCall.Err)
	}
	if err := getCall.Store(&secret); err != nil {
		return "", err
	}

	return string(secret.Value), nil
}

func deleteSecretDBus(service, key string) error {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil // D-Bus session bus unavailable; no platform entry
	}

	defaultCol := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets/aliases/default")
	attributes := map[string]string{
		"service":     service,
		"key":         key,
		"application": "localcloud",
	}
	// Collection.SearchItems returns a single array of matched object paths.
	var items []dbus.ObjectPath
	searchCall := defaultCol.Call("org.freedesktop.Secret.Collection.SearchItems", 0, attributes)
	if searchCall.Err != nil {
		if isDBusMissingEntryError(searchCall.Err) {
			return nil // Known missing collection/service; item is not present
		}
		return searchCall.Err
	}
	if err := searchCall.Store(&items); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}

	itemObj := conn.Object("org.freedesktop.secrets", items[0])
	var prompt dbus.ObjectPath
	delCall := itemObj.Call("org.freedesktop.Secret.Item.Delete", 0)
	if delCall.Err != nil {
		return delCall.Err
	}
	if err := delCall.Store(&prompt); err != nil {
		return err
	}
	if prompt != "/" {
		return fmt.Errorf("unlock the default collection before deleting credentials")
	}
	return nil
}

func isDBusMissingEntryError(err error) bool {
	// godbus returns a value error; Error() exposes the localized body, not the name.
	busErr, ok := err.(dbus.Error)
	if !ok {
		return false
	}
	switch busErr.Name {
	case "org.freedesktop.DBus.Error.UnknownObject", "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner", "org.freedesktop.Secret.Error.NoSuchObject":
		return true
	}
	return false
}

// MigrateLegacySecret copies a legacy AES-encrypted file into D-Bus Secret Service,
// verifies it by reading back, and then removes the legacy file.
func MigrateLegacySecret(service, key string) error {
	dir, err := getSecretsDirLinux()
	if err != nil {
		return err
	}

	filePath := filepath.Join(dir, service, key+".enc")
	encrypted, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // No legacy secret to migrate
		}
		return err
	}

	decrypted, err := decryptAES(encrypted)
	if err != nil {
		return fmt.Errorf("failed to decrypt legacy credential: %w", err)
	}

	// Store in D-Bus Secret Service
	if err := storeSecretDBus(service, key, decrypted); err != nil {
		return fmt.Errorf("failed to write to Secret Service during migration: %w", err)
	}

	// Verify read-back from Secret Service
	readBack, err := getSecretDBus(service, key)
	if err != nil || readBack != decrypted {
		return fmt.Errorf("read-back verification failed after writing to Secret Service: %v", err)
	}

	// Migration succeeded, remove the obsolete legacy file
	_ = os.Remove(filePath)
	return nil
}

func decryptAES(ciphertext []byte) (string, error) {
	key, err := getFallbackKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return "", fmt.Errorf("ciphertext too short")
	}
	nonce := ciphertext[:gcm.NonceSize()]
	plaintext, err := gcm.Open(nil, nonce, ciphertext[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func getFallbackKey() ([]byte, error) {
	machineID, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		machineID, err = os.ReadFile("/var/lib/dbus/machine-id")
		if err != nil {
			machineID = []byte("localcloud-fallback-salt")
		}
	}
	u, err := user.Current()
	var uid string
	if err == nil {
		uid = u.Uid
	} else {
		uid = "unknown"
	}
	seed := string(machineID) + ":" + uid
	hash := sha256.Sum256([]byte(seed))
	return hash[:], nil
}
