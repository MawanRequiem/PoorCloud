package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
)

const CurrentSchemaVersion = 3
const maxPersistFileSize = 10 * 1024 * 1024 // 10 MiB bounded input

type ErrConfigCorrupt struct {
	Path string
	Err  error
}

func (e *ErrConfigCorrupt) Error() string {
	return fmt.Sprintf("CONFIG_CORRUPT: configuration file at %s is corrupted: %v", e.Path, e.Err)
}

func (e *ErrConfigCorrupt) Unwrap() error {
	return e.Err
}

// PersistedServiceEntry represents a single service within a persisted project.
// Section 2.3: services are persisted alongside the project.
type PersistedServiceEntry struct {
	ServiceID string        `json:"serviceID"`
	Config    ServiceConfig `json:"config"`
	CreatedAt time.Time     `json:"createdAt"`
}

// PersistedProjectEntry represents a single project stored in the envelope.
// Tokens and transient runtime states (PIDs, live status) are NEVER persisted here.
type PersistedProjectEntry struct {
	ProjectID       string                        `json:"projectID"`
	Scan            *scanner.ScanResult           `json:"scan"`
	Config          ProjectConfig                 `json:"config"`
	ConfigRevision  int64                         `json:"configRevision,omitempty"`
	Deployment      *FrontendDeployment           `json:"deployment,omitempty"`
	Builds          map[string]ServiceBuildRecord `json:"builds,omitempty"`
	CreatedAt       time.Time                     `json:"createdAt"`
	NeedsAttention  bool                          `json:"needsAttention,omitempty"`
	AttentionReason string                        `json:"attentionReason,omitempty"`
	// Section 2.3: persisted services collection.
	Services []PersistedServiceEntry `json:"services,omitempty"`
}

// ProjectsEnvelope is the versioned envelope for projects.json.
type ProjectsEnvelope struct {
	SchemaVersion int                     `json:"schemaVersion"`
	Revision      int64                   `json:"revision"`
	Preferences   ProjectsPreferences     `json:"preferences,omitempty"`
	Projects      []PersistedProjectEntry `json:"projects"`
}

type ProjectsPreferences struct {
	CloseToTray    bool `json:"closeToTray,omitempty"`
	StartMinimized bool `json:"startMinimized,omitempty"`
	ConfirmQuit    bool `json:"confirmQuit,omitempty"`
}

type legacyPersistedProject struct {
	ProjectID string              `json:"projectID"`
	Scan      *scanner.ScanResult `json:"scan"`
	Config    process.RunConfig   `json:"config"`
}

func (r *ProjectRegistry) persistPath() (string, error) {
	if r.storageDir != "" {
		if err := os.MkdirAll(r.storageDir, 0700); err != nil {
			return "", err
		}
		return filepath.Join(r.storageDir, "projects.json"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	pDir := filepath.Join(dir, "localcloud")
	if err := os.MkdirAll(pDir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(pDir, "projects.json"), nil
}

// savePersisted snapshots the registry to disk atomically.
func savePersisted() error {
	return registry.savePersisted()
}

func (r *ProjectRegistry) savePersisted() error {
	// Serialize all filesystem writes. This mutex is NEVER held while
	// registry.mu is held — the lock order is: persistMu → (short RLock).
	r.persistMu.Lock()
	defer r.persistMu.Unlock()

	return r.persistCandidate("", nil)
}

// persistCandidate requires persistMu. The candidate is written before becoming visible.
// A nil candidate removes id; an empty id snapshots without changing membership.
func (r *ProjectRegistry) persistCandidate(id string, candidate *Project) error {
	path, err := r.persistPath()
	if err != nil {
		return err
	}
	r.mu.RLock()
	if r.loadErr != nil {
		err := r.loadErr
		r.mu.RUnlock()
		return fmt.Errorf("configuration is read-only after load failure: %w", err)
	}
	candidateRev := r.revision + 1
	entries := make([]PersistedProjectEntry, 0, len(r.projects)+1)
	appendEntry := func(p *Project) {
		entries = append(entries, PersistedProjectEntry{
			ProjectID: p.ProjectID, Scan: p.ScanResult, Config: p.Config, CreatedAt: p.CreatedAt,
			NeedsAttention: p.NeedsAttention, AttentionReason: p.AttentionReason, ConfigRevision: p.ConfigRevision,
			Deployment: p.Deployment,
			Builds:     cloneBuildRecords(p.Builds),
		})
	}
	for key, p := range r.projects {
		if key != id {
			appendEntry(p)
		}
	}
	if candidate != nil {
		appendEntry(candidate)
	}
	r.mu.RUnlock()

	envelope := ProjectsEnvelope{
		SchemaVersion: CurrentSchemaVersion,
		Revision:      candidateRev,
		Projects:      entries,
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return fmt.Errorf("[persist] marshal: %w", err)
	}

	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, ".projects.*.tmp")
	if err != nil {
		return fmt.Errorf("[persist] tempfile: %w", err)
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
		return fmt.Errorf("[persist] write: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		return fmt.Errorf("[persist] sync: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("[persist] close: %w", err)
	}

	if err := os.Chmod(tmpPath, 0600); err != nil {
		_ = err
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("[persist] rename: %w", err)
	}
	cleanup = false

	// Commit the revision ONLY after the atomic rename succeeded.
	// Short write-lock: just the integer assignment.
	r.mu.Lock()
	r.revision = candidateRev
	r.mu.Unlock()

	return nil
}

// LoadPersisted restores projects saved by a previous run. Each comes back
// as stopped; nothing auto-runs on boot. A missing file is not an error.
func LoadPersisted() error {
	return registry.LoadPersisted()
}

func (r *ProjectRegistry) LoadPersisted() (loadErr error) {
	defer func() { r.mu.Lock(); r.loadErr = loadErr; r.mu.Unlock() }()
	path, err := r.persistPath()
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

	if len(data) > maxPersistFileSize {
		return &ErrConfigCorrupt{
			Path: path,
			Err:  fmt.Errorf("file size %d exceeds maximum allowed limit (%d bytes)", len(data), maxPersistFileSize),
		}
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}

	// Legacy format detection: starts with '[' (plain JSON array)
	if trimmed[0] == '[' {
		return r.migrateLegacyProjects(path, trimmed)
	}

	if trimmed[0] != '{' {
		return &ErrConfigCorrupt{
			Path: path,
			Err:  fmt.Errorf("unexpected token %q at beginning of file", trimmed[0]),
		}
	}

	var envelope ProjectsEnvelope
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return &ErrConfigCorrupt{
			Path: path,
			Err:  err,
		}
	}

	if envelope.SchemaVersion > CurrentSchemaVersion {
		// Section 2.3: reject unknown future schemas without rewriting
		return fmt.Errorf("unsupported newer schema version %d (current version is %d); do not downgrade", envelope.SchemaVersion, CurrentSchemaVersion)
	}
	if envelope.SchemaVersion < 1 {
		return &ErrConfigCorrupt{
			Path: path,
			Err:  fmt.Errorf("invalid schema version %d", envelope.SchemaVersion),
		}
	}

	// Section 2.3: migrate old schemas once. Write a non-overwriting backup
	// before any upgrade; future/corrupt files are never rewritten.
	if envelope.SchemaVersion == 1 {
		if _, err := createMigrationBackup(path, trimmed, 1); err != nil {
			return fmt.Errorf("[migrate v1→v3] failed to write backup: %w", err)
		}
		for i := range envelope.Projects {
			entry := &envelope.Projects[i]
			if len(entry.Config.Services) == 0 && entry.Scan != nil {
				if entry.Config.Run.Framework == "" {
					entry.Config.Run.Framework = entry.Scan.Framework
				}
				svc := legacyWebService(entry.ProjectID, entry.Config)
				entry.Config.Services = []ServiceConfig{svc}
				entry.Services = []PersistedServiceEntry{{
					ServiceID: svc.ServiceID,
					Config:    svc,
					CreatedAt: entry.CreatedAt,
				}}
			}
		}
		if err := migrateEnvelopeToCurrent(&envelope); err != nil {
			return fmt.Errorf("[migrate v1→v3]: %w", err)
		}
		migratedData, marshalErr := json.MarshalIndent(envelope, "", "  ")
		if marshalErr != nil {
			return fmt.Errorf("[migrate v1→v3] marshal: %w", marshalErr)
		}
		if writeErr := atomicWriteFile(path, migratedData); writeErr != nil {
			return fmt.Errorf("[migrate v1→v3] write: %w", writeErr)
		}
	} else if envelope.SchemaVersion == 2 {
		if _, err := createMigrationBackup(path, trimmed, 2); err != nil {
			return fmt.Errorf("[migrate v2→v3] failed to write backup: %w", err)
		}
		if err := migrateEnvelopeToCurrent(&envelope); err != nil {
			return fmt.Errorf("[migrate v2→v3]: %w", err)
		}
		migratedData, marshalErr := json.MarshalIndent(envelope, "", "  ")
		if marshalErr != nil {
			return fmt.Errorf("[migrate v2→v3] marshal: %w", marshalErr)
		}
		if writeErr := atomicWriteFile(path, migratedData); writeErr != nil {
			return fmt.Errorf("[migrate v2→v3] write: %w", writeErr)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.revision = envelope.Revision

	seenIDs := make(map[string]bool)
	for _, entry := range envelope.Projects {
		if entry.ProjectID == "" || entry.Scan == nil {
			continue
		}
		if seenIDs[entry.ProjectID] {
			continue // deduplicate duplicate IDs
		}
		seenIDs[entry.ProjectID] = true

		if _, exists := r.projects[entry.ProjectID]; exists {
			continue
		}

		// Validate path to see if project needs attention
		needsAttention := entry.NeedsAttention
		reason := entry.AttentionReason
		// Check both legacy path and service root dirs
		projectPath := entry.Config.Run.ProjectPath
		if projectPath == "" && len(entry.Config.Services) > 0 {
			projectPath = entry.Config.Services[0].RootDir
		}
		if projectPath != "" {
			if err := core.ValidatePath(projectPath); err != nil {
				needsAttention = true
				if reason == "" {
					reason = fmt.Sprintf("Project path invalid: %v", err)
				}
			}
		}

		// Ensure defaults are populated if omitted
		if err := entry.Config.NormalizeAndValidate(); err != nil {
			return fmt.Errorf("invalid saved project %s: %w", entry.ProjectID, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		p := &Project{
			ProjectID:        entry.ProjectID,
			ConfigRevision:   max(int64(1), entry.ConfigRevision),
			Deployment:       entry.Deployment,
			Builds:           cloneBuildRecords(entry.Builds),
			ScanResult:       entry.Scan,
			Config:           entry.Config,
			RunConfig:        entry.Config.Run,
			Status:           StatusStopped,
			ProcessStatus:    "stopped",
			HealthStatus:     "unknown",
			PublishingStatus: string(entry.Config.Publishing.Mode),
			LimitsStatus:     "pending",
			FrontendStatus:   "unlinked",
			Ctx:              ctx,
			Cancel:           cancel,
			CreatedAt:        entry.CreatedAt,
			NeedsAttention:   needsAttention,
			AttentionReason:  reason,
		}
		if entry.Config.Frontend != nil {
			p.FrontendStatus = "idle"
			if p.Deployment != nil {
				// R07 §C.1: On startup, convert a durable creating record without a deployment ID to unknown.
				if p.Deployment.DeploymentID == "" && (p.Deployment.Phase == "creating" || p.Deployment.Phase == "creating_project" || p.Deployment.Phase == "uploading" || p.Deployment.Status == "syncing") {
					p.Deployment.Status = "unknown"
					p.Deployment.Phase = "unknown"
					p.Deployment.Error = "Deployment request had an unconfirmed outcome before restart; reconcile status before retrying."
				}
				p.FrontendStatus = p.Deployment.Status
			}
		}
		if p.CreatedAt.IsZero() {
			p.CreatedAt = time.Now()
		}

		r.projects[entry.ProjectID] = p
	}

	return nil
}

func (r *ProjectRegistry) migrateLegacyProjects(path string, data []byte) error {
	// 1. Keep a last-known-good backup before migration
	if _, err := createMigrationBackup(path, data, 0); err != nil {
		return fmt.Errorf("[migrate] failed to write backup: %w", err)
	}

	var legacyList []legacyPersistedProject
	if err := json.Unmarshal(data, &legacyList); err != nil {
		return &ErrConfigCorrupt{
			Path: path,
			Err:  fmt.Errorf("failed to parse legacy projects: %w", err),
		}
	}

	r.mu.Lock()

	seenIDs := make(map[string]bool)
	for _, leg := range legacyList {
		if leg.ProjectID == "" || leg.Scan == nil {
			continue
		}
		if seenIDs[leg.ProjectID] {
			continue
		}
		seenIDs[leg.ProjectID] = true

		if _, exists := r.projects[leg.ProjectID]; exists {
			continue
		}

		pConfig := ProjectConfig{
			Run:        leg.Config,
			Health:     DefaultHealthConfig(),
			Publishing: DefaultPublishingConfig(), // Publishing mode is "off" for legacy
		}
		if pConfig.Run.Framework == "" {
			pConfig.Run.Framework = leg.Scan.Framework
		}
		pConfig.Services = []ServiceConfig{legacyWebService(leg.ProjectID, pConfig)}
		needsAttention := false
		var reason string
		if err := migrateProjectConfigToV3(&pConfig); err != nil {
			needsAttention = true
			if reason == "" {
				reason = fmt.Sprintf("Config migration warning: %v", err)
			}
		}

		if err := core.ValidatePath(leg.Config.ProjectPath); err != nil {
			needsAttention = true
			reason = fmt.Sprintf("Project path invalid: %v", err)
		}

		if err := pConfig.NormalizeAndValidate(); err != nil {
			needsAttention = true
			if reason == "" {
				reason = fmt.Sprintf("Config validation warning: %v", err)
			}
		}

		ctx, cancel := context.WithCancel(context.Background())
		r.projects[leg.ProjectID] = &Project{
			ProjectID:        leg.ProjectID,
			ScanResult:       leg.Scan,
			Config:           pConfig,
			RunConfig:        leg.Config,
			Builds:           make(map[string]ServiceBuildRecord),
			Status:           StatusStopped,
			ProcessStatus:    "stopped",
			HealthStatus:     "unknown",
			PublishingStatus: string(PublishingModeOff),
			LimitsStatus:     "pending",
			FrontendStatus:   "unlinked",
			Ctx:              ctx,
			Cancel:           cancel,
			CreatedAt:        time.Now(),
			NeedsAttention:   needsAttention,
			AttentionReason:  reason,
		}
	}

	r.revision = 1

	// Save the newly migrated projects in envelope format — synchronous to
	// guarantee the migration is persisted before any subsequent operations.
	// Must unlock before calling savePersisted to avoid recursive lock.
	r.mu.Unlock()
	if err := r.savePersisted(); err != nil {
		return fmt.Errorf("[migrate] failed to persist migrated projects: %w", err)
	}

	return nil
}

func createMigrationBackup(path string, data []byte, sourceVersion int) (string, error) {
	suffix := ".bak"
	if sourceVersion > 0 {
		suffix = fmt.Sprintf(".v%d.bak", sourceVersion)
	}
	backupPath := path + suffix
	if _, err := os.Stat(backupPath); os.IsNotExist(err) {
		return backupPath, os.WriteFile(backupPath, data, 0600)
	} else if err != nil {
		return "", err
	}
	existing, err := os.ReadFile(backupPath)
	if err != nil {
		return "", err
	}
	if bytes.Equal(existing, data) {
		return backupPath, nil
	}
	for attempt := 1; attempt <= 100; attempt++ {
		uniquePath := fmt.Sprintf("%s.%d%s", path, attempt, suffix)
		file, err := os.OpenFile(uniquePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", err
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil {
			_ = os.Remove(uniquePath)
			return "", writeErr
		}
		if closeErr != nil {
			_ = os.Remove(uniquePath)
			return "", closeErr
		}
		return uniquePath, nil
	}
	return "", fmt.Errorf("no unique migration backup name available for %s", path)
}

func migrateEnvelopeToCurrent(envelope *ProjectsEnvelope) error {
	for index := range envelope.Projects {
		entry := &envelope.Projects[index]
		if len(entry.Config.Services) == 0 && entry.Scan != nil {
			if entry.Config.Run.Framework == "" {
				entry.Config.Run.Framework = entry.Scan.Framework
			}
			service := legacyWebService(entry.ProjectID, entry.Config)
			entry.Config.Services = []ServiceConfig{service}
			entry.Services = []PersistedServiceEntry{{
				ServiceID: service.ServiceID,
				Config:    service,
				CreatedAt: entry.CreatedAt,
			}}
		}
		if err := migrateProjectConfigToV3(&entry.Config); err != nil {
			return fmt.Errorf("project %s: %w", entry.ProjectID, err)
		}
	}
	envelope.SchemaVersion = CurrentSchemaVersion
	return nil
}

func migrateProjectConfigToV3(config *ProjectConfig) error {
	roots := make([]string, 0, len(config.Services)+1)
	if config.Run.ProjectPath != "" {
		roots = append(roots, config.Run.ProjectPath)
	}
	for index := range config.Services {
		service := &config.Services[index]
		for envKey, reference := range service.SecretRefs {
			if _, err := uuid.Parse(reference); err == nil {
				continue
			}
			if strings.Contains(reference, "/") || strings.Contains(reference, "::") {
				service.SecretRefs[envKey] = uuid.NewString()
				continue
			}
			return fmt.Errorf("secret %s has an invalid legacy reference", envKey)
		}
		if service.RootDir != "" {
			roots = append(roots, service.RootDir)
		}
	}
	config.AuthorizedRoots = roots
	return config.NormalizeAndValidate()
}

// Both pre-envelope and schema-v1 files must produce the same launchable
// service. Existing structured services are preserved by their migration path.
func legacyWebService(projectID string, config ProjectConfig) ServiceConfig {
	service := ServiceConfig{
		ServiceID: projectID + "-web", Role: ServiceRoleWeb,
		RootDir: config.Run.ProjectPath, RuntimeKind: RuntimeKindNative,
		Runtime: ServiceRuntime(config.Run.Runtime), Port: config.Run.Port,
		BindAddress: "127.0.0.1", Health: config.Health,
		CPUCores: config.Run.CPUCores, MemoryMB: config.Run.MemoryMB,
	}
	if config.Run.ScriptName != "" && (service.Runtime == ServiceRuntimeNode || service.Runtime == ServiceRuntimeBun) {
		command := scanner.PackageServiceCommand(config.Run.Runtime, config.Run.Framework, config.Run.ScriptName)
		service.DevCommand = &StructuredCommand{Executable: command.Executable, Args: command.Args}
	}
	return service
}

// atomicWriteFile writes data to path atomically via temp file + rename.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, ".projects.*.tmp")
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
		_ = err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

type DeploymentTombstone struct {
	ProjectID  string             `json:"projectID"`
	Deployment FrontendDeployment `json:"deployment"`
	CreatedAt  time.Time          `json:"createdAt"`
}

func recordDeploymentTombstone(projectID string, dep FrontendDeployment) error {
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return err
	}
	tombstoneDir := filepath.Join(storageDir, "tombstones")
	if err := os.MkdirAll(tombstoneDir, 0700); err != nil {
		return err
	}
	record := DeploymentTombstone{
		ProjectID:  projectID,
		Deployment: dep,
		CreatedAt:  time.Now().UTC(),
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	filePath := filepath.Join(tombstoneDir, projectID+".json")
	return atomicWriteFile(filePath, data)
}

func ListDeploymentTombstones() ([]DeploymentTombstone, error) {
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return nil, err
	}
	tombstoneDir := filepath.Join(storageDir, "tombstones")
	entries, err := os.ReadDir(tombstoneDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var tombstones []DeploymentTombstone
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(tombstoneDir, entry.Name()))
		if err != nil {
			continue
		}
		var t DeploymentTombstone
		if err := json.Unmarshal(data, &t); err == nil {
			tombstones = append(tombstones, t)
		}
	}
	return tombstones, nil
}

func DismissDeploymentTombstone(projectID string) error {
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return err
	}
	filePath := filepath.Join(storageDir, "tombstones", projectID+".json")
	if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
