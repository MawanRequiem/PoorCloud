package runtimes

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
)

// Manager coordinates installation, verification, leases, and removal of managed runtimes.
type Manager struct {
	mu           sync.RWMutex
	storageDir   string         // Root runtimes directory: <appDataDir>/runtimes
	leases       map[string]int // catalogID -> active lease count
	installLocks sync.Map       // catalogID -> *sync.Mutex
	httpClient   interface{}    // optional download client override for tests
}

// SetDownloadOptions sets testing download options such as a custom mock HTTP client.
func (m *Manager) SetDownloadOptions(opts DownloadOptions) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.httpClient = opts
}

// RuntimeLease represents an active lease on an installed runtime.
// Removal of a runtime is rejected while active leases exist.
type RuntimeLease struct {
	catalogID string
	mgr       *Manager
	receipt   *InstallationReceipt
	released  sync.Once
}

// CatalogID returns the catalog identifier of the leased runtime.
func (l *RuntimeLease) CatalogID() string {
	return l.catalogID
}

// Executable returns the absolute path to the main runtime binary.
func (l *RuntimeLease) Executable() string {
	if l == nil || l.receipt == nil {
		return ""
	}
	return filepath.Join(l.receipt.InstallDir, filepath.FromSlash(l.receipt.RelativeExecutable))
}

// PackageExecutable returns the absolute path to the package manager binary, if available.
func (l *RuntimeLease) PackageExecutable() string {
	if l == nil || l.receipt == nil || l.receipt.RelativePackageExec == "" {
		return ""
	}
	return filepath.Join(l.receipt.InstallDir, filepath.FromSlash(l.receipt.RelativePackageExec))
}

// Release releases the runtime lease. Safe to call multiple times.
func (l *RuntimeLease) Release() {
	if l == nil {
		return
	}
	l.released.Do(func() {
		l.mgr.releaseLease(l.catalogID)
	})
}

// NewManager creates a new runtime manager backed by storageDir.
func NewManager(storageDir string) (*Manager, error) {
	if storageDir == "" {
		return nil, fmt.Errorf("storage directory is required")
	}
	cleanDir, err := filepath.Abs(storageDir)
	if err != nil {
		return nil, fmt.Errorf("resolve storage directory: %w", err)
	}
	if err := os.MkdirAll(cleanDir, 0700); err != nil {
		return nil, fmt.Errorf("create runtimes storage directory: %w", err)
	}

	m := &Manager{
		storageDir: cleanDir,
		leases:     make(map[string]int),
	}
	m.CleanIncompleteStages()
	return m, nil
}

// CleanIncompleteStages removes orphaned .stage-* directories left from crashes or cancellations.
func (m *Manager) CleanIncompleteStages() {
	entries, err := os.ReadDir(m.storageDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".stage-") {
			_ = os.RemoveAll(filepath.Join(m.storageDir, entry.Name()))
		}
	}
}

func (m *Manager) getInstallLock(catalogID string) *sync.Mutex {
	val, _ := m.installLocks.LoadOrStore(catalogID, &sync.Mutex{})
	return val.(*sync.Mutex)
}

// InstallRuntime downloads, verifies, extracts, probes, and atomically activates a catalog runtime.
func (m *Manager) InstallRuntime(ctx context.Context, catalogID string) (*InstallationReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	entry, err := LookupCatalog(catalogID)
	if err != nil {
		return nil, err
	}

	if !entry.IsSupportedOnHost() {
		return nil, fmt.Errorf("runtime %s is not supported on host platform %s/%s", catalogID, entry.OS, entry.Arch)
	}

	lock := m.getInstallLock(catalogID)
	lock.Lock()
	defer lock.Unlock()

	// 1. Check if already installed and valid
	destDir := filepath.Join(m.storageDir, catalogID)
	if receipt, err := m.readReceipt(destDir); err == nil && receipt != nil {
		if m.validateInstallation(ctx, entry, receipt) == nil {
			return receipt, nil
		}
	}

	m.mu.RLock()
	inUse := m.leases[catalogID] > 0
	m.mu.RUnlock()
	if inUse {
		return nil, fmt.Errorf("runtime %s is in use; cannot replace", catalogID)
	}

	// 2. Create unique private staging directory
	randBytes := make([]byte, 6)
	_, _ = rand.Read(randBytes)
	stageDir := filepath.Join(m.storageDir, fmt.Sprintf(".stage-%s-%d-%s", catalogID, time.Now().UnixNano(), hex.EncodeToString(randBytes)))
	if err := os.MkdirAll(stageDir, 0700); err != nil {
		return nil, fmt.Errorf("create stage directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(stageDir)
	}()

	archivePath := filepath.Join(stageDir, "archive.download")
	extractDir := filepath.Join(stageDir, "extracted")

	// 3. Download and verify archive
	var dlOpts []DownloadOptions
	if m.httpClient != nil {
		// Used in unit tests with httptest
		if cl, ok := m.httpClient.(DownloadOptions); ok {
			dlOpts = append(dlOpts, cl)
		}
	}
	if err := DownloadAndVerifyArchive(ctx, entry, archivePath, dlOpts...); err != nil {
		return nil, fmt.Errorf("download runtime %s: %w", catalogID, err)
	}

	// 4. Extract archive
	if err := ExtractArchive(ctx, entry, archivePath, extractDir); err != nil {
		return nil, fmt.Errorf("extract runtime %s: %w", catalogID, err)
	}

	// 5. Run probe verification
	execPath := filepath.Join(extractDir, filepath.FromSlash(entry.RelativeExecutable))
	if info, err := os.Stat(execPath); err != nil || info.IsDir() {
		return nil, fmt.Errorf("expected executable %s not found in extracted archive", entry.RelativeExecutable)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	probeCmd := exec.CommandContext(probeCtx, execPath, entry.ProbeArgv...)
	probeCmd.Env = scrubbedEnvironment()
	if entry.Product == "go" {
		probeCmd.Env = append(probeCmd.Env, "GOTOOLCHAIN=local", "GOENV=off")
	}
	var stdout bytes.Buffer
	probeCmd.Stdout = &stdout
	probeCmd.Stderr = &stdout

	if err := probeCmd.Run(); err != nil {
		return nil, fmt.Errorf("version probe failed: %w (output: %q)", err, stdout.String())
	}
	if err := entry.ValidateProbeOutput(stdout.String()); err != nil {
		return nil, fmt.Errorf("version validation failed: %w", err)
	}

	// 6. Compute extracted disk size
	var totalSize int64
	_ = filepath.Walk(extractDir, func(path string, info fs.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})

	// 7. Write installation receipt inside extracted folder
	receipt := &InstallationReceipt{
		CatalogID:           entry.ID,
		Product:             entry.Product,
		Version:             entry.Version,
		SHA256:              entry.ExpectedSHA256,
		RelativeExecutable:  entry.RelativeExecutable,
		RelativePackageExec: entry.RelativePackageExec,
		InstalledAt:         time.Now().UTC().Format(time.RFC3339),
		InstallDir:          destDir,
		SizeBytes:           totalSize,
	}

	receiptBytes, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal installation receipt: %w", err)
	}
	receiptPath := filepath.Join(extractDir, "localcloud-runtime.json")
	if err := os.WriteFile(receiptPath, receiptBytes, 0600); err != nil {
		return nil, fmt.Errorf("write installation receipt: %w", err)
	}

	// 8. Activate only verified bytes, excluding new leases during replacement.
	_ = os.Remove(archivePath)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.leases[catalogID] > 0 {
		return nil, fmt.Errorf("runtime %s is in use; cannot replace", catalogID)
	}
	backup := ""
	if _, err := os.Lstat(destDir); err == nil {
		backup = filepath.Join(m.storageDir, ".retired-"+filepath.Base(stageDir))
		if err := renameRuntime(ctx, destDir, backup); err != nil {
			return nil, fmt.Errorf("retire obsolete runtime: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := renameRuntime(ctx, extractDir, destDir); err != nil {
		if backup != "" {
			if restoreErr := renameRuntime(context.WithoutCancel(ctx), backup, destDir); restoreErr != nil {
				return nil, fmt.Errorf("activate runtime: %w; previous installation retained at %s: %v", err, backup, restoreErr)
			}
		}
		return nil, fmt.Errorf("activate runtime installation: %w", err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}

	return receipt, nil
}

func (m *Manager) validateInstallation(ctx context.Context, entry *CatalogEntry, receipt *InstallationReceipt) error {
	execPath := filepath.Join(receipt.InstallDir, filepath.FromSlash(receipt.RelativeExecutable))
	if info, err := os.Stat(execPath); err != nil || info.IsDir() {
		return fmt.Errorf("executable missing: %w", err)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, execPath, entry.ProbeArgv...)
	cmd.Env = scrubbedEnvironment()
	if entry.Product == "go" {
		cmd.Env = append(cmd.Env, "GOTOOLCHAIN=local", "GOENV=off")
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stdout

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("probe failed: %w", err)
	}
	return entry.ValidateProbeOutput(stdout.String())
}

func (m *Manager) readReceipt(installDir string) (*InstallationReceipt, error) {
	rel, err := filepath.Rel(m.storageDir, installDir)
	if err != nil || !filepath.IsLocal(rel) || filepath.Base(rel) != rel {
		return nil, fmt.Errorf("invalid runtime installation directory")
	}
	entry, err := LookupCatalog(rel)
	if err != nil {
		return nil, err
	}
	storage, err := os.OpenRoot(m.storageDir)
	if err != nil {
		return nil, err
	}
	defer storage.Close()
	info, err := storage.Lstat(rel)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("runtime installation must be an owned directory")
	}
	root, err := storage.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open("localcloud-runtime.json")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid runtime receipt file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 64*1024+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 64*1024 {
		return nil, fmt.Errorf("runtime receipt exceeds size limit")
	}
	var receipt InstallationReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return nil, err
	}
	if receipt.CatalogID != entry.ID || receipt.Product != entry.Product || receipt.Version != entry.Version || receipt.SHA256 != entry.ExpectedSHA256 || receipt.RelativeExecutable != entry.RelativeExecutable || receipt.RelativePackageExec != entry.RelativePackageExec {
		return nil, fmt.Errorf("runtime receipt does not match the reviewed catalog")
	}
	for _, executable := range []string{entry.RelativeExecutable, entry.RelativePackageExec} {
		if executable == "" {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(executable)) {
			return nil, fmt.Errorf("invalid catalog executable path")
		}
		f, err := root.Open(filepath.FromSlash(executable))
		if err != nil {
			return nil, fmt.Errorf("runtime executable is missing or escapes installation: %w", err)
		}
		stat, err := f.Stat()
		f.Close()
		if err != nil || !stat.Mode().IsRegular() {
			return nil, fmt.Errorf("runtime executable must be a regular file")
		}
	}
	receipt.InstallDir = installDir
	return &receipt, nil
}

// AcquireRuntimeLease acquires a lease on an installed managed runtime.
// Fails if the runtime is not installed or fails validation.
func (m *Manager) AcquireRuntimeLease(catalogID string) (*RuntimeLease, error) {
	if _, err := LookupCatalog(catalogID); err != nil {
		return nil, err
	}
	lock := m.getInstallLock(catalogID)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	installDir := filepath.Join(m.storageDir, catalogID)
	receipt, err := m.readReceipt(installDir)
	if err != nil {
		return nil, fmt.Errorf("runtime_missing: managed runtime %s is not installed; install it or select the system runtime", catalogID)
	}

	execPath := filepath.Join(receipt.InstallDir, filepath.FromSlash(receipt.RelativeExecutable))
	if _, err := os.Stat(execPath); err != nil {
		return nil, fmt.Errorf("runtime_missing: managed runtime %s binary is missing", catalogID)
	}

	m.leases[catalogID]++
	return &RuntimeLease{
		catalogID: catalogID,
		mgr:       m,
		receipt:   receipt,
	}, nil
}

func (m *Manager) releaseLease(catalogID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.leases[catalogID] > 0 {
		m.leases[catalogID]--
		if m.leases[catalogID] == 0 {
			delete(m.leases, catalogID)
		}
	}
}

// RemoveManagedRuntime removes an installed runtime. Rejects removal if active leases exist.
func (m *Manager) RemoveManagedRuntime(catalogID string) error {
	if _, err := LookupCatalog(catalogID); err != nil {
		return err
	}
	lock := m.getInstallLock(catalogID)
	lock.Lock()
	defer lock.Unlock()
	m.mu.Lock()
	if count := m.leases[catalogID]; count > 0 {
		m.mu.Unlock()
		return fmt.Errorf("runtime %s is in use (%d active leases); cannot remove", catalogID, count)
	}
	m.mu.Unlock()

	installDir := filepath.Join(m.storageDir, catalogID)
	if _, err := os.Stat(installDir); os.IsNotExist(err) {
		return nil // Already absent
	}
	return removeRuntime(installDir)
}

// ListRuntimeCatalog returns status for each entry in the catalog.
func (m *Manager) ListRuntimeCatalog() []RuntimeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var statuses []RuntimeStatus
	for _, entry := range StaticCatalog {
		supported := entry.IsSupportedOnHost()
		status := RuntimeStatus{
			CatalogEntry: entry,
			Available:    supported,
			InUse:        m.leases[entry.ID] > 0,
		}

		installDir := filepath.Join(m.storageDir, entry.ID)
		if receipt, err := m.readReceipt(installDir); err == nil && receipt != nil {
			status.Installed = true
			status.InstalledPath = installDir
			status.Version = receipt.Version
			status.DiskSizeBytes = receipt.SizeBytes
		}

		statuses = append(statuses, status)
	}
	return statuses
}

var (
	defaultManagerMu sync.RWMutex
	defaultManager   *Manager
)

// GetDefaultManager returns the shared runtime Manager instance rooted in application storage.
func GetDefaultManager() (*Manager, error) {
	defaultManagerMu.Lock()
	defer defaultManagerMu.Unlock()
	if defaultManager != nil {
		return defaultManager, nil
	}
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return nil, fmt.Errorf("resolve application storage: %w", err)
	}
	runtimesDir := filepath.Join(storageDir, "runtimes")
	mgr, err := NewManager(runtimesDir)
	if err != nil {
		return nil, err
	}
	defaultManager = mgr
	return defaultManager, nil
}

// SetDefaultManagerForTesting overrides the default runtime manager for test isolation.
func SetDefaultManagerForTesting(mgr *Manager) {
	defaultManagerMu.Lock()
	defer defaultManagerMu.Unlock()
	defaultManager = mgr
}
