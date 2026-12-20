package main

import (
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
