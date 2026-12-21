package main

import (
	"context"
	"embed"
	"runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailsWindows "github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/projects"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Create an instance of the app structure
	app := NewApp()

	ready := make(chan struct{})
	var instanceLock *options.SingleInstanceLock
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		instanceLock = &options.SingleInstanceLock{
			UniqueId: "io.poorcloud.desktop",
			OnSecondInstanceLaunch: func(args options.SecondInstanceData) {
				if isLoginLaunch(args.Args) {
					return
				}
				select {
				case <-ready:
					app.openWindow()
				default:
					// Startup already opens the window.
				}
			},
		}
	}

	// Create application with options
	err := wails.Run(&options.App{
		SingleInstanceLock: instanceLock,
		WindowStartState:   loginStartState(loginPending.Load()),
		Title:              "localcloud",
		Width:              1024,
		Height:             768,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: true,
			CSSDropProperty:    "--wails-drop-target",
			CSSDropValue:       "drop",
		},
		OnStartup: func(ctx context.Context) {
			app.startup(ctx)
			close(ready)
			// Restore projects registered in a previous run as stopped.
			if err := projects.LoadPersisted(); err != nil {
				_, _ = wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
					Type: wailsRuntime.ErrorDialog, Title: "Project configuration unavailable",
					Message: err.Error() + "\nProjects are read-only. Quit before restoring a compatible projects.json backup; do not downgrade the app without restoring a matching schema.",
				})
			}
			app.startTray(ctx)
		},
		OnBeforeClose: app.beforeClose,
		OnShutdown: func(ctx context.Context) {
			app.shutdown()
			if app.nativeAlerts.Swap(false) {
				wailsRuntime.CleanupNotifications(ctx)
			}
		},
		Bind: []interface{}{
			app,
		},
		Windows: &wailsWindows.Options{
			// Hardening: Prevent capturing sensitive API tokens and credentials in screenshots or screen recording
			ContentProtection: true,
			// Hardening: Restrict DLL loading path to System32 and Application directory to prevent DLL hijacking
			DLLSearchPaths: wailsWindows.DLLSearchSystem32 | wailsWindows.DLLSearchApplicationDir,
		},
	})

	if err != nil {
		println("Error:", err.Error())
		return
	}
	app.tray.mu.Lock()
	path, asset := app.tray.updatePath, app.tray.updateAsset
	app.tray.mu.Unlock()
	if path != "" {
		if err := launchVerifiedUpdate(path, asset); err != nil {
			_ = core.RecordNotification("", "", "update", "Could not open verified update: "+err.Error())
		}
	}
}
