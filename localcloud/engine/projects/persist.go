package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"localcloud/engine/process"
	"localcloud/engine/scanner"
)

// Projects survive app restarts. Only paths and run settings are stored —
// tokens live in the OS keyring, never here.

type persistedProject struct {
	ProjectID string              `json:"projectID"`
	Scan      *scanner.ScanResult `json:"scan"`
	Config    process.RunConfig   `json:"config"`
}

func persistPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(dir, "localcloud"), 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "localcloud", "projects.json"), nil
}

// savePersisted snapshots the registry to disk. Best effort: a write failure
// is logged, never fatal to the calling operation.
func savePersisted() {
	path, err := persistPath()
	if err != nil {
		fmt.Printf("[persist] %v\n", err)
		return
	}

	registry.mu.RLock()
	list := make([]persistedProject, 0, len(registry.projects))
	for _, p := range registry.projects {
		list = append(list, persistedProject{
			ProjectID: p.ProjectID,
			Scan:      p.ScanResult,
			Config:    p.RunConfig,
		})
	}
	registry.mu.RUnlock()

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		fmt.Printf("[persist] marshal: %v\n", err)
		return
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		fmt.Printf("[persist] write: %v\n", err)
	}
}

// LoadPersisted restores projects saved by a previous run. Each comes back
// as stopped; nothing auto-runs on boot. A missing file is not an error.
func LoadPersisted() error {
	path, err := persistPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var list []persistedProject
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("corrupt projects.json: %w", err)
	}

	registry.mu.Lock()
	defer registry.mu.Unlock()
	for _, entry := range list {
		if entry.ProjectID == "" || entry.Scan == nil {
			continue
		}
		if _, exists := registry.projects[entry.ProjectID]; exists {
			continue // already live (shouldn't happen at startup)
		}
		ctx, cancel := context.WithCancel(context.Background())
		registry.projects[entry.ProjectID] = &Project{
			ProjectID:  entry.ProjectID,
			ScanResult: entry.Scan,
			RunConfig:  entry.Config,
			Status:     StatusStopped,
			Ctx:        ctx,
			Cancel:     cancel,
			CreatedAt:  time.Now(),
		}
	}
	return nil
}
