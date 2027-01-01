package main

import (
	"context"
	"fmt"
	"io"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/projects"
	"localcloud/engine/scanner"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct
type App struct {
	ctx                context.Context
	cancelWork         context.CancelFunc
	syncMu             sync.Mutex
	hostDialogMu       sync.Mutex
	recoveryMu         sync.Mutex
	recoveryCancel     context.CancelFunc
	syncs              map[string]*frontendSync
	importRootMu       sync.Mutex
	importRoot         string
	importCompose      string
	dockerActionMu     sync.Mutex
	dockerActionReview *projects.DockerActionReview
	nativeAlerts       atomic.Bool
	tray               desktopTray
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// appContext is safe for unit tests and early lifecycle calls made before
// Wails invokes startup. Production calls always use the Wails context.
func (a *App) appContext() context.Context {
	if a != nil && a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx, a.cancelWork = context.WithCancel(ctx)
	a.nativeAlerts.Store(wailsRuntime.InitializeNotifications(ctx) == nil && wailsRuntime.IsNotificationAvailable(ctx))
	projects.SetRootContext(a.ctx)
	if cfg, err := core.LoadConfig(); err == nil {
		process.SetLogRetention(cfg.LogRetention)
	}
	if dir, err := core.GetStorageDir(); err == nil {
		process.EnableLogArchive(filepath.Join(dir, "logs"), func(err error) {
			wailsRuntime.LogWarning(ctx, "Log archive unavailable: "+err.Error())
		})
	}
	go core.CollectHostHistory(a.ctx, func(err error) {
		wailsRuntime.LogWarning(ctx, "Host history unavailable: "+err.Error())
	})
	projects.SetBuildLogPublisher(func(projectID, serviceID, operationID string, lines []string) {
		entries := process.GetServiceLogs(projectID, serviceID)
		if len(entries) > len(lines) {
			entries = entries[len(entries)-len(lines):]
		}
		wailsRuntime.EventsEmit(ctx, "process-log", map[string]interface{}{
			"projectID": projectID, "serviceID": serviceID, "operationID": operationID,
			"lines": lines, "entries": entries,
		})
	})
}

func (a *App) recordAlert(project, service, kind, message string) {
	_ = core.RecordNotification(project, service, kind, message)
	if a.nativeAlerts.Load() {
		if err := wailsRuntime.SendNotification(a.appContext(), wailsRuntime.NotificationOptions{ID: uuid.NewString(), Title: "PoorCloud", Body: message}); err != nil {
			wailsRuntime.LogDebug(a.appContext(), "Desktop notification unavailable; alert retained in notification center")
		}
	}
}

// PickDirectory opens a native folder picker and returns the chosen path.
func (a *App) PickDirectory() (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.appContext(), wailsRuntime.OpenDialogOptions{
		Title: "Choose a project folder",
	})
}

// PickComposeImport authorizes exactly one local file for the current import.
func (a *App) PickComposeImport() (string, error) {
	path, err := wailsRuntime.OpenFileDialog(a.appContext(), wailsRuntime.OpenDialogOptions{
		Title:   "Select Docker Compose file",
		Filters: []wailsRuntime.FileFilter{{DisplayName: "Compose files", Pattern: "*.yaml;*.yml;*.json"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	a.importRootMu.Lock()
	a.importCompose = path
	a.importRootMu.Unlock()
	return path, nil
}

// PickEnvironmentImport reads only the file explicitly chosen in the native picker.
func (a *App) PickEnvironmentImport() (map[string]string, error) {
	path, err := wailsRuntime.OpenFileDialog(a.appContext(), wailsRuntime.OpenDialogOptions{Title: "Select non-secret environment file", ShowHiddenFiles: true})
	if err != nil || path == "" {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("select a regular environment file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("environment file changed after selection")
	}
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("environment file exceeds 128 KiB")
	}
	return projects.ParseEnvironmentImport(data)
}

// CloneApplication chooses a destination through the native picker before cloning.
func (a *App) CloneApplication(address, branch string) (*scanner.ApplicationScanResult, error) {
	folder, err := a.PickDirectory()
	if err != nil || folder == "" {
		return nil, err
	}
	if err := projects.CloneGitWorkspace(a.appContext(), folder, address, branch); err != nil {
		return nil, err
	}
	return scanner.ScanApplication(folder)
}

// PickImportService grants one secondary import root for this app session.
func (a *App) PickImportService() (*scanner.ApplicationScanResult, error) {
	folder, err := a.PickDirectory()
	if err != nil || folder == "" {
		return nil, err
	}
	scan, err := scanner.ScanApplication(folder)
	if err != nil {
		return nil, err
	}
	if len(scan.Services) != 1 {
		return nil, fmt.Errorf("select a folder containing one service")
	}
	a.importRootMu.Lock()
	a.importRoot = scan.Services[0].RootDir
	a.importRootMu.Unlock()
	return scan, nil
}

// PickEnvironmentUpdate selects a local file and confirms replacement natively.
// The chosen path and file contents never cross the WebView bridge.
func (a *App) PickEnvironmentUpdate(projectID, serviceID, key string, revision int64) (bool, error) {
	ctx := a.appContext()
	if a.ctx == nil || ctx.Err() != nil {
		return false, fmt.Errorf("application context is unavailable")
	}

	a.hostDialogMu.Lock()
	if ctx.Err() != nil {
		a.hostDialogMu.Unlock()
		return false, fmt.Errorf("application context is unavailable")
	}
	path, err := wailsRuntime.OpenFileDialog(ctx, wailsRuntime.OpenDialogOptions{Title: "Select destination environment file", ShowHiddenFiles: true})
	a.hostDialogMu.Unlock()
	if err != nil {
		return false, fmt.Errorf("could not select environment file")
	}
	if path == "" || ctx.Err() != nil {
		return false, nil
	}

	updated, err := projects.UpdateServiceEnvironmentFile(projectID, serviceID, key, revision, path, func(path, key string) bool {
		if ctx.Err() != nil {
			return false
		}
		a.hostDialogMu.Lock()
		defer a.hostDialogMu.Unlock()
		if ctx.Err() != nil {
			return false
		}
		answer, err := wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
			Type: wailsRuntime.QuestionDialog, Title: "Write environment value",
			Message: fmt.Sprintf("Write the saved service value for %s to the selected environment file?\n\n%s", key, path),
			Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
		})
		return err == nil && answer == "Yes" && ctx.Err() == nil
	})
	if ctx.Err() != nil {
		return false, fmt.Errorf("application context is unavailable")
	}
	if err != nil {
		return false, fmt.Errorf("could not update environment value")
	}
	return updated, nil
}

// ScanProject delegates to the engine scanner for framework/port/runtime detection.
// ponytail: delegates to scanner.ScanProject, returns typed result.
func (a *App) ScanProject(projectPath string) (*scanner.ScanResult, error) {
	return scanner.ScanProject(projectPath)
}

// ScanApplication discovers a standalone web service or a bounded
// frontend/backend pair. It returns manifest-derived data only; no process is
// started during scanning.
func (a *App) ScanApplication(projectPath string) (*scanner.ApplicationScanResult, error) {
	return scanner.ScanApplication(projectPath)
}
