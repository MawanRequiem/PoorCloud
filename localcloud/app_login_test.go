package main

import "testing"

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
