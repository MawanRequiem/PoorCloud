package main

import (
	"testing"

	"github.com/wailsapp/wails/v2/pkg/options"
	"localcloud/engine/core"
)

func TestLoginStartState(t *testing.T) {
	core.SetStorageDir(t.TempDir())
	t.Cleanup(core.ResetStorageDir)
	if got := loginStartState(true); got != options.Normal {
		t.Fatalf("default login start state = %v", got)
	}
	if err := core.SaveConfig(&core.AppConfig{Recovery: &core.RecoveryConfig{StartMinimized: true}}); err != nil {
		t.Fatal(err)
	}
	if got := loginStartState(true); got != options.Minimised {
		t.Fatalf("configured login start state = %v", got)
	}
	if got := loginStartState(false); got != options.Normal {
		t.Fatalf("manual launch start state = %v", got)
	}
}

func TestLoginLaunchOnce(t *testing.T) {
	app := NewApp()
	previous := loginPending.Swap(isLoginLaunch([]string{"--poorcloud-login=no"}))
	defer loginPending.Store(previous)
	if app.ConsumeLoginLaunch() {
		t.Fatal("ordinary launch treated as login")
	}
	loginPending.Store(isLoginLaunch([]string{"--poorcloud-login"}))
	if !app.ConsumeLoginLaunch() || app.ConsumeLoginLaunch() {
		t.Fatal("login must be consumed once")
	}
}
