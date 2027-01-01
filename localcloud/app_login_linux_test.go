package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginStartup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	app := NewApp()
	check := func(want bool) {
		t.Helper()
		if got, err := app.LoginEnabled(); err != nil || got != want {
			t.Fatalf("LoginEnabled() = %v, %v; want %v", got, err, want)
		}
	}
	check(false)
	for _, enabled := range []bool{true, true, false, false} {
		if err := app.SetLoginEnabled(enabled); err != nil {
			t.Fatal(err)
		}
		check(enabled)
		if enabled {
			data, err := os.ReadFile(filepath.Join(dir, "autostart", "poorcloud.desktop"))
			if err != nil || !strings.Contains(string(data), `" --poorcloud-login`) {
				t.Fatalf("desktop entry: %q, %v", data, err)
			}
		}
	}
}

func TestLoginAppImageUsesPersistentPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPIMAGE", "/opt/PoorCloud releases/PoorCloud.AppImage")
	app := NewApp()
	if err := app.SetLoginEnabled(true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "autostart", "poorcloud.desktop"))
	if err != nil || !strings.Contains(string(data), `Exec="/opt/PoorCloud releases/PoorCloud.AppImage" --poorcloud-login`) {
		t.Fatalf("AppImage login entry: %q, %v", data, err)
	}
}

func TestLoginUnownedEntry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.Mkdir(filepath.Join(dir, "autostart"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "autostart", "poorcloud.desktop")
	if err := os.WriteFile(path, []byte("user data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		if err := NewApp().SetLoginEnabled(enabled); err == nil {
			t.Fatal("accepted unowned entry")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "user data" {
			t.Fatal("modified unowned file")
		}
	}
}

func TestLoginDesktopEscaping(t *testing.T) {
	entry, err := loginDesktop(`/opt/a %f/"$x\bin`)
	if err != nil || !strings.Contains(entry, `Exec="/opt/a %%f/\\"\\$x\\\\bin" --poorcloud-login`) {
		t.Fatalf("got %s, %v", entry, err)
	}
	if _, err := loginDesktop("/opt/test\nExec=other"); err == nil {
		t.Fatal("accepted newline")
	}
}
