package main

import (
	"fmt"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/scanner"
	"localcloud/engine/tunnel"
)

// GetSystemInfo returns system RAM and CPU info.
func (a *App) GetSystemInfo() core.SystemInfo {
	return core.GetSystemInfo()
}

func (a *App) CheckUpdates() (core.UpdateState, error) { return core.CheckUpdates(a.appContext()) }
func (a *App) DownloadUpdate(version, name string) (string, error) {
	return core.DownloadUpdate(a.appContext(), version, name)
}

// InstallDownloadedUpdate requires native confirmation before stopping workloads.
func (a *App) InstallDownloadedUpdate(version, name string) error {
	if a.ctx == nil || a.tray.quitting.Load() || !a.tray.quitDialog.CompareAndSwap(false, true) {
		return fmt.Errorf("desktop is unavailable or already closing")
	}
	defer a.tray.quitDialog.Store(false)
	path, asset, err := core.VerifyDownloadedUpdate(a.appContext(), version, name)
	if err != nil {
		return err
	}
	answer, err := wailsRuntime.MessageDialog(a.appContext(), wailsRuntime.MessageDialogOptions{
		Type: wailsRuntime.QuestionDialog, Title: "Install verified update?",
		Message: "PoorCloud will quit and stop its local workloads before opening " + name + ". Continue?", Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
	})
	if err != nil {
		return err
	}
	if answer != "Yes" {
		return fmt.Errorf("installation cancelled")
	}
	if !a.tray.quitting.CompareAndSwap(false, true) {
		return fmt.Errorf("desktop is already closing")
	}
	a.shutdown()
	if a.tray.shutdownErr == nil {
		a.tray.mu.Lock()
		a.tray.updatePath, a.tray.updateAsset = path, asset
		a.tray.mu.Unlock()
	} else {
		_, _ = wailsRuntime.MessageDialog(a.appContext(), wailsRuntime.MessageDialogOptions{Type: wailsRuntime.ErrorDialog, Title: "Update not launched", Message: "Workload cleanup was not confirmed. The verified download is retained. " + a.tray.shutdownErr.Error()})
	}
	a.tray.quitReady.Store(true)
	wailsRuntime.Quit(a.appContext())
	return nil
}

func (a *App) GetServiceHistoryWindows(projectID, serviceID string) (core.ServiceHistory, error) {
	return core.LoadServiceHistoryWindows(projectID, serviceID)
}
func (a *App) GetServiceHistory(projectID, serviceID string) ([]core.ServiceDayRollup, error) {
	return core.LoadServiceHistory(projectID, serviceID)
}

func (a *App) GetHostHistory() ([]core.HostDayRollup, error) {
	return core.LoadHostHistory()
}

// DownloadBunPortable downloads bun portable into the app storage directory, emits progress, returns path to binary.
func (a *App) DownloadBunPortable(_ string) (string, error) {
	destDir, err := core.GetStorageDir()
	if err != nil {
		return "", err
	}
	path, err := process.DownloadBunPortable(a.appContext(), destDir, func(percent int) {
		wailsRuntime.EventsEmit(a.appContext(), "bun-download-progress", map[string]int{
			"percent": percent,
		})
	})
	if err == nil {
		scanner.ResetRuntimeCache()
	}
	return path, err
}

// GetEngineStatus returns the current engine operational status.
func (a *App) GetEngineStatus() map[string]interface{} {
	status, url := tunnel.GetTunnelStatus()
	return map[string]interface{}{
		"tunnelStatus": status,
		"tunnelURL":    url,
	}
}

// IsPortBusy reports whether something already listens on localhost:port.
func (a *App) IsPortBusy(port int) bool {
	free, err := core.CheckPort(port)
	if err != nil {
		// Invalid port values count as busy so the UI blocks them.
		return true
	}
	return !free
}

// InstallCloudflared downloads the official binary into the app bin dir and
// emits cloudflared-download-progress events along the way.
func (a *App) InstallCloudflared() (string, error) {
	return tunnel.InstallCloudflared(a.appContext(), func(percent int) {
		wailsRuntime.EventsEmit(a.appContext(), "cloudflared-download-progress", map[string]int{
			"percent": percent,
		})
	})
}

// GetHostSample returns nullable desktop host telemetry.
func (a *App) GetHostSample() core.HostSample { return core.SampleHost() }
