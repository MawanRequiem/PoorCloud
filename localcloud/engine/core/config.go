package core

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const maxConfigFileSize = 2 * 1024 * 1024
const currentConfigSchema = 1

type RunConfigSave struct {
	ScriptName      string  `json:"scriptName"`
	Port            int     `json:"port"`
	MemoryMB        int64   `json:"memoryMB"`
	CPUCores        float64 `json:"cpuCores"`
	VercelSync      bool    `json:"vercelSync"`
	VercelEnvKey    string  `json:"vercelEnvKey"`
	TunnelMode      string  `json:"tunnelMode"` // "ephemeral" or "permanent"
	CloudflaredPath string  `json:"cloudflaredPath,omitempty"`
}

type WindowBounds struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type ProviderConnection struct {
	ConnectionID string `json:"connectionID"`
	Provider     string `json:"provider"`    // "cloudflare" | "vercel"
	DisplayName  string `json:"displayName"` // e.g. "Personal"
	StorageMode  string `json:"storageMode"` // "secure" | "session"
	CreatedAt    int64  `json:"createdAt"`
	LastValidAt  int64  `json:"lastValidAt"`
}

type RecoveryProject struct {
	ProjectID string `json:"projectID"`
	Priority  string `json:"priority"`
}

type RecoveryConfig struct {
	DelaySeconds   int               `json:"delaySeconds"`
	RetryLimit     *int              `json:"retryLimit,omitempty"`
	StartMinimized bool              `json:"startMinimized,omitempty"`
	Projects       []RecoveryProject `json:"projects"`
}

type LogRetention struct {
	Days      int   `json:"days"`
	ProjectMB int64 `json:"projectMB"`
	TotalMB   int64 `json:"totalMB"`
}

func (r LogRetention) Validate() error {
	if r.Days < 1 || r.Days > 30 || r.ProjectMB < 4 || r.ProjectMB > r.TotalMB || r.TotalMB > 2048 {
		return fmt.Errorf("log retention requires 1–30 days and 4 MB ≤ project limit ≤ total limit ≤ 2048 MB")
	}
	return nil
}

var nonSecretEnvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ValidateEnvironment(bindings map[string]string) error {
	if len(bindings) > 128 {
		return fmt.Errorf("at most 128 environment variables are supported")
	}
	seen := make(map[string]bool, len(bindings))
	for key, value := range bindings {
		upper := strings.ToUpper(key)
		if !nonSecretEnvKey.MatchString(key) || len(key) > 128 || len(value) > 4096 || strings.ContainsRune(value, 0) || seen[upper] {
			return fmt.Errorf("invalid or duplicate environment key %q", key)
		}
		seen[upper] = true
		if upper == "HOST" || upper == "PORT" || strings.HasPrefix(upper, "CLOUDFLARE_") || strings.HasPrefix(upper, "CF_API_") || strings.HasPrefix(upper, "VERCEL_") || strings.HasPrefix(upper, "GITHUB_TOKEN") {
			return fmt.Errorf("environment key %q is reserved", key)
		}
	}
	return nil
}

type AppConfig struct {
	SchemaVersion    int                  `json:"schemaVersion,omitempty"`
	Revision         int64                `json:"revision,omitempty"`
	LastProjectPath  string               `json:"lastProjectPath"`
	LastRunConfig    *RunConfigSave       `json:"lastRunConfig,omitempty"`
	DefaultRunConfig *RunConfigSave       `json:"defaultRunConfig,omitempty"`
	CloudflaredPath  string               `json:"cloudflaredPath,omitempty"`
	WindowBounds     *WindowBounds        `json:"windowBounds,omitempty"`
	Connections      []ProviderConnection `json:"connections,omitempty"`
	HostProtection   *HostProtection      `json:"hostProtection,omitempty"`
	Recovery         *RecoveryConfig      `json:"recovery,omitempty"`
	LogRetention     *LogRetention        `json:"logRetention,omitempty"`
	Environment      map[string]string    `json:"environment,omitempty"`
}

var (
	configMu         sync.Mutex
	storageMu        sync.RWMutex
	customStorageDir string
)

// SetStorageDir overrides the configuration storage directory (for tests).
func SetStorageDir(dir string) {
	storageMu.Lock()
	defer storageMu.Unlock()
	customStorageDir = dir
}

// ResetStorageDir resets the configuration storage directory to the system default.
func ResetStorageDir() {
	storageMu.Lock()
	defer storageMu.Unlock()
	customStorageDir = ""
}

// GetStorageDir returns the current configuration/data directory for LocalCloud.
func GetStorageDir() (string, error) {
	storageMu.RLock()
	dir := customStorageDir
	storageMu.RUnlock()

	if dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		return dir, nil
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	appDir := filepath.Join(configDir, "localcloud")
	if err := os.MkdirAll(appDir, 0700); err != nil {
		return "", err
	}
	return appDir, nil
}

func getConfigFile() (string, error) {
	dir, err := GetStorageDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LoadConfig reads the configuration file from disk.
func LoadConfig() (*AppConfig, error) {
	file, err := getConfigFile()
	if err != nil {
		return nil, err
	}

	f, err := os.Open(file)
	if err != nil {
		// If file doesn't exist, return a default empty config
		if os.IsNotExist(err) {
			return &AppConfig{}, nil
		}
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigFileSize {
		return nil, fmt.Errorf("configuration file exceeds maximum allowed size (%d bytes)", maxConfigFileSize)
	}

	var cfg AppConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	if cfg.SchemaVersion < 0 || cfg.SchemaVersion > currentConfigSchema {
		return nil, fmt.Errorf("unsupported configuration schema %d (current version %d); do not downgrade", cfg.SchemaVersion, currentConfigSchema)
	}
	return &cfg, nil
}

// SaveConfig writes the configuration file to disk atomically.
func SaveConfig(cfg *AppConfig) error {
	if cfg == nil {
		return fmt.Errorf("configuration cannot be nil")
	}
	configMu.Lock()
	defer configMu.Unlock()
	current, err := LoadConfig()
	if err != nil {
		return fmt.Errorf("configuration is unreadable: %w", err)
	}
	if cfg.Revision != current.Revision {
		return fmt.Errorf("configuration changed elsewhere; reload before saving")
	}
	candidate := *cfg
	if err := ValidateEnvironment(candidate.Environment); err != nil {
		return err
	}
	if candidate.LogRetention != nil {
		if err := candidate.LogRetention.Validate(); err != nil {
			return err
		}
	}
	if recovery := candidate.Recovery; recovery != nil {
		if recovery.RetryLimit != nil && (*recovery.RetryLimit < 0 || *recovery.RetryLimit > 5) {
			return fmt.Errorf("recovery retry limit must be between 0 and 5")
		}
		if recovery.DelaySeconds < 0 || recovery.DelaySeconds > 300 {
			return fmt.Errorf("recovery delay must be between 0 and 300 seconds")
		}
		seen := make(map[string]bool, len(recovery.Projects))
		for _, project := range recovery.Projects {
			if project.ProjectID == "" || seen[project.ProjectID] {
				return fmt.Errorf("recovery projects must have unique nonempty IDs")
			}
			seen[project.ProjectID] = true
			switch project.Priority {
			case "critical", "high", "normal", "low":
			default:
				return fmt.Errorf("invalid recovery priority %q", project.Priority)
			}
		}
	}
	if candidate.HostProtection != nil {
		if err := candidate.HostProtection.Validate(); err != nil {
			return err
		}
	}
	candidate.Revision = current.Revision + 1
	candidate.SchemaVersion = currentConfigSchema
	if err := writeConfig(&candidate); err != nil {
		return err
	}
	cfg.Revision = candidate.Revision
	return nil
}

func writeConfig(cfg *AppConfig) error {
	if cfg == nil {
		return fmt.Errorf("configuration cannot be nil")
	}
	file, err := getConfigFile()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(file)
	tmpFile, err := os.CreateTemp(dir, ".config.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	if err := os.Chmod(tmpPath, 0600); err != nil {
		// best effort on platforms that support it
		_ = err
	}

	if err := os.Rename(tmpPath, file); err != nil {
		return err
	}
	cleanup = false
	return nil
}
