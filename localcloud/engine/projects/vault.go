package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/keyring"
)

const vaultNamespace = "application-vault"

type VaultConsumer struct {
	ProjectID string `json:"projectID"`
	ServiceID string `json:"serviceID"`
	EnvKey    string `json:"envKey"`
}
type VaultItem struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	StorageMode keyring.StorageMode `json:"storageMode"`
	Version     int64               `json:"version"`
	Consumers   []VaultConsumer     `json:"consumers"`
}

var vaultMu sync.Mutex

func loadVault() (string, []VaultItem, error) {
	dir, err := core.GetStorageDir()
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(dir, "vault.json")
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return path, []VaultItem{}, nil
	}
	if err != nil {
		return path, nil, err
	}
	if info.Size() > 1<<20 {
		return path, nil, fmt.Errorf("vault metadata too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return path, nil, err
	}
	var items []VaultItem
	err = json.Unmarshal(data, &items)
	return path, items, err
}
func saveVault(path string, items []VaultItem) error {
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".vault-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func vaultKey(item VaultItem) string { return fmt.Sprintf("%s-v%d", item.ID, item.Version) }
func storeVault(item *VaultItem, value string) error {
	if value == "" || len(value) > 64<<10 {
		return fmt.Errorf("secret must contain 1–65536 bytes")
	}
	switch item.StorageMode {
	case keyring.StorageModeSession:
		return keyring.StoreSessionSecret(vaultNamespace, vaultKey(*item), value)
	case keyring.StorageModeSecure:
		mode, err := keyring.StoreSecret(vaultNamespace, vaultKey(*item), value)
		item.StorageMode = mode
		return err
	default:
		return fmt.Errorf("invalid vault storage mode")
	}
}
func CreateVaultSecret(name, value string, mode keyring.StorageMode) (VaultItem, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	path, items, err := loadVault()
	if err != nil {
		return VaultItem{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 || len(items) >= 200 {
		return VaultItem{}, fmt.Errorf("invalid vault name or capacity reached")
	}
	item := VaultItem{ID: uuid.NewString(), Name: name, StorageMode: mode, Version: 1, Consumers: []VaultConsumer{}}
	if err := storeVault(&item, value); err != nil {
		return VaultItem{}, err
	}
	if err := saveVault(path, append(items, item)); err != nil {
		_ = keyring.DeleteSecret(vaultNamespace, vaultKey(item))
		return VaultItem{}, err
	}
	return item, nil
}
func ListVaultSecrets() ([]VaultItem, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	_, items, err := loadVault()
	return items, err
}
func authorizeVaultConsumer(id string, consumer VaultConsumer) (bool, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	if err := validateServiceEnvironmentKey(consumer.EnvKey); err != nil {
		return false, err
	}
	path, items, err := loadVault()
	if err != nil {
		return false, err
	}
	for i := range items {
		if items[i].ID == id {
			if slices.Contains(items[i].Consumers, consumer) {
				return false, nil
			}
			items[i].Consumers = append(items[i].Consumers, consumer)
			return true, saveVault(path, items)
		}
	}
	return false, fmt.Errorf("vault item not found")
}
func resolveVaultSecret(id, project, service, key string) (string, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	_, items, err := loadVault()
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.ID == id && slices.Contains(item.Consumers, VaultConsumer{project, service, key}) {
			return keyring.GetSecret(vaultNamespace, vaultKey(item))
		}
	}
	return "", fmt.Errorf("vault consumer is not authorized")
}
func RotateVaultSecret(id, value string, version int64, reviewed []VaultConsumer) (VaultItem, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	path, items, err := loadVault()
	if err != nil {
		return VaultItem{}, err
	}
	for i, item := range items {
		if item.ID != id {
			continue
		}
		if version != item.Version || !slices.Equal(reviewed, item.Consumers) {
			return VaultItem{}, fmt.Errorf("vault consumers changed; review rotation again")
		}
		next := item
		next.Version++
		if err := storeVault(&next, value); err != nil {
			return VaultItem{}, err
		}
		items[i] = next
		if err := saveVault(path, items); err != nil {
			_ = keyring.DeleteSecret(vaultNamespace, vaultKey(next))
			return VaultItem{}, err
		}
		_ = keyring.DeleteSecret(vaultNamespace, vaultKey(item))
		return next, nil
	}
	return VaultItem{}, fmt.Errorf("vault item not found")
}
func removeProjectVaultConsumers(projectID string) error {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	path, items, err := loadVault()
	if err != nil {
		return err
	}
	changed := false
	for i := range items {
		consumers := items[i].Consumers
		filtered := consumers[:0]
		for _, consumer := range consumers {
			if consumer.ProjectID != projectID {
				filtered = append(filtered, consumer)
			} else {
				changed = true
			}
		}
		items[i].Consumers = filtered
	}
	if changed {
		return saveVault(path, items)
	}
	return nil
}

// RevokeVaultSecret removes authorization before clearing the saved reference.
// If saving the project fails, resolution stays blocked and revocation can be retried.
func RevokeVaultSecret(id string, consumer VaultConsumer) error {
	if err := validateServiceEnvironmentKey(consumer.EnvKey); err != nil {
		return err
	}
	token, err := AcquireProjectAdmission(consumer.ProjectID, "vault revocation")
	if err != nil {
		return err
	}
	defer token.Release()
	if err := removeVaultConsumer(id, consumer); err != nil {
		return err
	}
	if _, err := SnapshotProject(consumer.ProjectID); err != nil {
		return nil // Removed projects have no reference to clear.
	}
	return changeProject(consumer.ProjectID, func(p *Project) error {
		for i := range p.Config.Services {
			service := &p.Config.Services[i]
			if service.ServiceID == consumer.ServiceID && service.SecretRefs[consumer.EnvKey] == "vault:"+id {
				delete(service.SecretRefs, consumer.EnvKey)
				p.ConfigRevision++
				break
			}
		}
		return nil
	})
}

func removeVaultConsumer(id string, consumer VaultConsumer) error {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	path, items, err := loadVault()
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].ID != id {
			continue
		}
		if j := slices.Index(items[i].Consumers, consumer); j >= 0 {
			items[i].Consumers = slices.Delete(items[i].Consumers, j, j+1)
			return saveVault(path, items)
		}
		return nil
	}
	return fmt.Errorf("vault item not found")
}

func BindVaultSecret(id string, consumer VaultConsumer) error {
	token, err := AcquireProjectAdmission(consumer.ProjectID, "vault binding")
	if err != nil {
		return err
	}
	defer token.Release()
	registry.mu.RLock()
	p := registry.projects[consumer.ProjectID]
	if p == nil {
		registry.mu.RUnlock()
		return fmt.Errorf("project not found")
	}
	err = projectCanEditServiceLocked(p, consumer.ServiceID)
	registry.mu.RUnlock()
	if err != nil {
		return err
	}
	added, err := authorizeVaultConsumer(id, consumer)
	if err != nil {
		return err
	}
	var previous string
	err = changeProject(consumer.ProjectID, func(p *Project) error {
		for i := range p.Config.Services {
			s := &p.Config.Services[i]
			if s.ServiceID == consumer.ServiceID {
				if s.SecretRefs == nil {
					s.SecretRefs = map[string]string{}
				}
				previous = s.SecretRefs[consumer.EnvKey]
				s.SecretRefs[consumer.EnvKey] = "vault:" + id
				p.ConfigRevision++
				return nil
			}
		}
		return fmt.Errorf("service not found")
	})
	if err != nil {
		if added {
			return errors.Join(err, removeVaultConsumer(id, consumer))
		}
		return err
	}
	if oldID, ok := strings.CutPrefix(previous, "vault:"); ok && oldID != id {
		return removeVaultConsumer(oldID, consumer)
	}
	return nil
}
