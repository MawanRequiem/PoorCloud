package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/keyring"
	"localcloud/engine/process"
	"localcloud/engine/projects"
)

type DisconnectReport struct {
	ConnectionID     string   `json:"connectionID"`
	AffectedProjects []string `json:"affectedProjects"`
}

// ConnectProvider stores a provider API token safely, generates an opaque connection ID,
// and records connection metadata in app configuration.
func (a *App) ConnectProvider(provider, token, persistence string) (*core.ProviderConnection, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "cloudflare" && provider != "vercel" {
		return nil, fmt.Errorf("unsupported provider: %s (must be 'cloudflare' or 'vercel')", provider)
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("token cannot be empty")
	}
	if len(token) > 4096 {
		return nil, fmt.Errorf("token exceeds the maximum supported length")
	}

	connID := fmt.Sprintf("conn_%s", uuid.New().String()[:8])
	serviceName := "provider." + provider

	var mode keyring.StorageMode
	var err error
	if persistence == "session" {
		err = keyring.StoreSessionSecret(serviceName, connID, token)
		mode = keyring.StorageModeSession
	} else {
		mode, err = keyring.StoreSecret(serviceName, connID, token)
		if err == nil && mode != keyring.StorageModeSecure {
			_ = keyring.DeleteSecret(serviceName, connID)
			return nil, fmt.Errorf("secure storage is unavailable; unlock your OS keyring or choose session-only storage in Settings")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to store credential: %w", err)
	}

	cfg, err := core.LoadConfig()
	if err != nil {
		// Do not silently create an empty config — this could replace corrupted data.
		// Clean up the newly stored credential since we can't record its metadata.
		_ = keyring.DeleteSecret(serviceName, connID)
		return nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	conn := core.ProviderConnection{
		ConnectionID: connID,
		Provider:     provider,
		DisplayName:  fmt.Sprintf("%s (%s)", strings.Title(provider), mode),
		StorageMode:  string(mode),
		CreatedAt:    time.Now().Unix(),
		LastValidAt:  0, // Not validated yet — requires a real provider check
	}

	cfg.Connections = append(cfg.Connections, conn)
	if err := core.SaveConfig(cfg); err != nil {
		// Clean up the newly stored credential so no orphan secret remains
		_ = keyring.DeleteSecret(serviceName, connID)
		return nil, fmt.Errorf("failed to save connection metadata: %w", err)
	}

	return &conn, nil
}

// DisconnectProvider removes a provider token and metadata, and reports any projects affected.
func (a *App) DisconnectProvider(connectionID string) (*DisconnectReport, error) {
	connectionID = strings.TrimSpace(connectionID)
	if connectionID == "" {
		return nil, fmt.Errorf("connectionID cannot be empty")
	}

	cfg, err := core.LoadConfig()
	if err != nil {
		return nil, err
	}

	var foundProvider string
	found := false
	filteredConns := make([]core.ProviderConnection, 0, len(cfg.Connections))
	for _, c := range cfg.Connections {
		if c.ConnectionID == connectionID {
			foundProvider = c.Provider
			found = true
		} else {
			filteredConns = append(filteredConns, c)
		}
	}
	if !found {
		return nil, fmt.Errorf("provider connection %s not found", connectionID)
	}

	if foundProvider != "" {
		if err := keyring.DeleteSecret("provider."+foundProvider, connectionID); err != nil {
			return nil, fmt.Errorf("failed to delete credential from secure storage: %w", err)
		}
	}

	// Identify affected projects
	var affected []string
	for _, p := range projects.ListProjects() {
		isAffected := false
		if p.Config.Publishing.ConnectionID == connectionID {
			isAffected = true
		}
		if p.Config.Frontend != nil && p.Config.Frontend.ConnectionID == connectionID {
			isAffected = true
		}
		if isAffected {
			affected = append(affected, p.Name)
		}
	}

	cfg.Connections = filteredConns
	if err := core.SaveConfig(cfg); err != nil {
		return nil, fmt.Errorf("failed to update config after disconnecting: %w", err)
	}

	return &DisconnectReport{
		ConnectionID:     connectionID,
		AffectedProjects: affected,
	}, nil
}

// ListConnections returns all stored provider connection metadata.
func (a *App) ListConnections() []core.ProviderConnection {
	cfg, err := core.LoadConfig()
	if err != nil || cfg == nil {
		return nil
	}
	return cfg.Connections
}

// LoadConfig reads the persisted JSON configuration
func (a *App) LoadConfig() (*core.AppConfig, error) {
	return core.LoadConfig()
}

// SaveConfig writes the persistent configuration
func (a *App) SaveConfig(cfg core.AppConfig) error {
	if err := core.SaveConfig(&cfg); err != nil {
		return err
	}
	process.SetLogRetention(cfg.LogRetention)
	return nil
}
