package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"localcloud/engine/core"
	"localcloud/engine/process"
	"localcloud/engine/projects"
)

func (a *App) openWindow() {
	a.tray.mu.Lock()
	a.tray.hidden = false
	a.tray.mu.Unlock()
	wailsRuntime.WindowUnminimise(a.appContext())
	wailsRuntime.WindowShow(a.appContext())
}

func (a *App) startTray(ctx context.Context) {
	ctx, a.tray.cancel = context.WithCancel(ctx)
	go runNativeTray(ctx, func(available bool) {
		a.tray.setAvailable(available, a.openWindow)
	}, a.trayAction, traySummary)
}

func (a *App) beforeClose(ctx context.Context) bool {
	if a.tray.quitting.Load() {
		return !a.tray.quitReady.Load()
	}
	if !a.tray.hide(func() { wailsRuntime.WindowHide(ctx) }) {
		a.requestQuit(ctx)
	}
	return true
}

func (a *App) requestQuit(ctx context.Context) {
	if a.tray.quitting.Load() || !a.tray.quitDialog.CompareAndSwap(false, true) {
		return
	}
	defer a.tray.quitDialog.Store(false)
	if !a.confirmQuit(ctx) || !a.tray.quitting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		a.shutdown()
		a.tray.quitReady.Store(true)
		wailsRuntime.Quit(ctx)
	}()
}

// The OS shutdown callback also uses this path if Wails exits directly.
func (a *App) shutdown() {
	a.tray.shutdown.Do(func() {
		a.tray.quitting.Store(true)
		if a.tray.cancel != nil {
			a.tray.cancel()
		}
		a.cancelWork()
		a.tray.shutdownErr = a.stopAllProjects()
		if a.tray.shutdownErr != nil {
			_ = core.RecordNotification("", "", "shutdown", a.tray.shutdownErr.Error())
		}
		process.CleanupZombies()
	})
}

func (a *App) confirmQuit(ctx context.Context) bool {
	for _, project := range projects.ListProjects() {
		switch project.ProcessStatus {
		case "running", "partial", "starting", "stopping", "reconnecting":
			answer, err := wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
				Type: wailsRuntime.QuestionDialog, Title: "Quit PoorCloud?",
				Message: "Active local services and tunnels will stop. Quit?", Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
			})
			return err == nil && answer == "Yes"
		}
	}
	return true
}

func (a *App) trayAction(action int) {
	if a.tray.quitting.Load() {
		return
	}
	switch action {
	case trayOpen:
		a.openWindow()
	case traySettings:
		a.openWindow()
		wailsRuntime.EventsEmit(a.appContext(), "tray:settings")
	case trayOnline:
		a.openWindow()
		cfg, err := core.LoadConfig()
		if err != nil {
			wailsRuntime.LogWarning(a.appContext(), err.Error())
			return
		}
		if cfg.Recovery == nil {
			return
		}
		a.tray.workMu.Lock()
		if a.tray.quitting.Load() || a.tray.workCancel != nil {
			a.tray.workMu.Unlock()
			return
		}
		ctx, cancel := context.WithCancel(a.appContext())
		a.tray.workCancel = cancel
		a.tray.workMu.Unlock()
		defer func() {
			cancel()
			a.tray.workMu.Lock()
			a.tray.workCancel = nil
			a.tray.workMu.Unlock()
		}()
		for _, member := range cfg.Recovery.Projects {
			if ctx.Err() != nil {
				return
			}
			p, err := projects.SnapshotProject(member.ProjectID)
			if err == nil {
				err = a.bringOnlineContext(ctx, p, a.confirmHostWarning)
			}
			if err != nil && ctx.Err() == nil {
				a.recordAlert(member.ProjectID, "", "recovery", err.Error())
			}
		}
	case trayStop:
		if err := a.stopAllProjects(); err != nil {
			a.recordAlert("", "", "shutdown", err.Error())
		}
	case trayQuit:
		a.openWindow()
		a.requestQuit(a.appContext())
	}
}

func (a *App) stopAllProjects() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a.tray.cancelWork()
	a.CancelRecovery()
	return projects.ShutdownAllProjects(ctx)
}

func traySummary() string {
	all := projects.ListProjects()
	running, attention := 0, 0
	for _, p := range all {
		if p.ProcessStatus == "running" || p.ProcessStatus == "partial" {
			running++
		}
		if p.NeedsAttention {
			attention++
		}
	}
	parts := []string{fmt.Sprintf("%d/%d running · %d attention", running, len(all), attention)}
	host := core.SampleHost()
	if host.CPUPercent != nil {
		parts = append(parts, fmt.Sprintf("CPU %.0f%%", *host.CPUPercent))
	}
	if host.MemoryAvailableMB != nil {
		parts = append(parts, fmt.Sprintf("Free RAM %d MB", *host.MemoryAvailableMB))
	}
	return strings.Join(parts, " · ")
}
