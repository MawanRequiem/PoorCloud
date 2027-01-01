package main

import (
	"context"
	"sync"
	"sync/atomic"

	"localcloud/engine/core"
)

const (
	trayOpen = 1 + iota
	trayOnline
	trayStop
	traySettings
	trayQuit
)

var trayActions = []string{"Open", "Bring online", "Stop all projects", "Settings", "Quit"}

type desktopTray struct {
	mu          sync.Mutex
	available   bool
	hidden      bool
	quitting    atomic.Bool
	quitReady   atomic.Bool
	quitDialog  atomic.Bool
	shutdown    sync.Once
	shutdownErr error
	updatePath  string
	updateAsset core.ReleaseAsset
	cancel      context.CancelFunc
	workMu      sync.Mutex
	workCancel  context.CancelFunc
}

func (t *desktopTray) cancelWork() {
	t.workMu.Lock()
	defer t.workMu.Unlock()
	if t.workCancel != nil {
		t.workCancel()
	}
}

func (t *desktopTray) hide(hide func()) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.available {
		return false
	}
	hide()
	t.hidden = true
	return true
}

func (t *desktopTray) setAvailable(available bool, restore func()) {
	t.mu.Lock()
	t.available = available
	restoreWindow := !available && t.hidden
	if restoreWindow {
		t.hidden = false
	}
	t.mu.Unlock()
	if restoreWindow && !t.quitting.Load() {
		restore()
	}
}
