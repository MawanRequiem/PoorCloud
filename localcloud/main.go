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
	"localcloud/engine/process"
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
					wailsRuntime.WindowUnminimise(app.appContext())
					wailsRuntime.WindowShow(app.appContext())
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
				println("[projects] load:", err.Error())
			}
		},
		OnBeforeClose: func(ctx context.Context) bool {
			for _, project := range projects.ListProjects() {
				switch project.ProcessStatus {
				case "running", "partial", "starting", "stopping":
					answer, err := wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
						Type: wailsRuntime.QuestionDialog, Title: "Quit PoorCloud?",
						Message: "Active local services and tunnels will stop. Quit?", Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
					})
					return err != nil || answer != "Yes"
				}
			}
			return false
		},
		OnShutdown: func(ctx context.Context) {
			// Stop all active runs on shutdown (starting, running, stopping, reconnecting)
			app.CancelRecovery()
			projects.ShutdownAllProjects()
			process.CleanupZombies()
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
	}
}
