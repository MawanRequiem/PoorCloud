package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"localcloud/engine/core"
)

func TestAppImageFailedLaunchRestoresPreviousImage(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "PoorCloud.AppImage")
	download := filepath.Join(dir, "verified.AppImage")
	t.Setenv("APPIMAGE", current)
	for path, content := range map[string]string{current: "previous image", download: "not an executable"} {
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte("not an executable")
	asset := core.ReleaseAsset{Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	if err := launchVerifiedUpdate(download, asset); err == nil {
		t.Fatal("invalid executable launched")
	}
	if restored, err := os.ReadFile(current); err != nil || string(restored) != "previous image" {
		t.Fatalf("previous image not restored: %q, %v", restored, err)
	}
}

func TestAppImageReplacementPreservesPreviousImage(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "PoorCloud.AppImage")
	download := filepath.Join(dir, "verified.AppImage")
	if err := os.WriteFile(current, []byte("old image"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(download, []byte("new image"), 0700); err != nil {
		t.Fatal(err)
	}
	asset := core.ReleaseAsset{Size: 9, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("new image")))}
	if _, err := replaceAppImage(current, filepath.Join(dir, "missing"), asset); err == nil {
		t.Fatal("missing update accepted")
	}
	wrong := asset
	wrong.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("not image")))
	if _, err := replaceAppImage(current, download, wrong); err == nil {
		t.Fatal("modified download accepted")
	}
	backup, err := replaceAppImage(current, download, asset)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{current: "new image", backup: "old image", download: "new image"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", path, data, err)
		}
	}
	info, err := os.Stat(current)
	if err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("replacement mode: %v %v", info, err)
	}
}
