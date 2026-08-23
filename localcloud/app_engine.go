package main

import (
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/tunnel"
)

// GetSystemInfo returns system RAM and CPU info.
func (a *App) GetSystemInfo() core.SystemInfo {
	return core.GetSystemInfo()
}

// DownloadBunPortable downloads bun portable, emits progress, returns path to binary.
func (a *App) DownloadBunPortable(destDir string) (string, error) {
	return process.DownloadBunPortable(a.ctx, destDir, func(percent int) {
		wailsRuntime.EventsEmit(a.ctx, "bun-download-progress", map[string]int{
			"percent": percent,
		})
	})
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
	return tunnel.InstallCloudflared(a.ctx, func(percent int) {
		wailsRuntime.EventsEmit(a.ctx, "cloudflared-download-progress", map[string]int{
			"percent": percent,
		})
	})
}
