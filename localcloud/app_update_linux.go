package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"localcloud/engine/core"
)

func launchVerifiedUpdate(path string, asset core.ReleaseAsset) error {
	current := os.Getenv("APPIMAGE")
	backup, err := replaceAppImage(current, path, asset)
	if err != nil {
		return err
	}
	cmd := exec.Command(current)
	// The new image must not inherit the old image mount's runtime environment.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "APPIMAGE", "APPDIR", "ARGV0", "OWD", "LD_LIBRARY_PATH", "LD_PRELOAD":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	if err := cmd.Start(); err != nil {
		if restoreErr := os.Rename(backup, current); restoreErr != nil {
			return fmt.Errorf("launch update: %w; previous image retained at %s: %v", err, backup, restoreErr)
		}
		return err
	}
	return cmd.Process.Release()
}

// Replace the persistent image atomically, retaining the previous executable
// for explicit rollback. Never modify the mounted AppImage filesystem.
func replaceAppImage(current, downloaded string, asset core.ReleaseAsset) (string, error) {
	if !filepath.IsAbs(current) || !strings.HasSuffix(current, ".AppImage") {
		return "", fmt.Errorf("persistent AppImage path unavailable")
	}
	info, err := os.Lstat(current)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0100 == 0 {
		return "", fmt.Errorf("current AppImage must be an executable regular file")
	}
	if current == downloaded {
		return "", fmt.Errorf("update must not replace its own download")
	}
	input, err := os.Open(downloaded)
	if err != nil {
		return "", err
	}
	defer input.Close()
	stage, err := os.CreateTemp(filepath.Dir(current), ".poorcloud-update-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err := io.Copy(stage, io.LimitReader(input, asset.Size+1)); err != nil {
		return "", err
	}
	if err := stage.Chmod(info.Mode().Perm()); err != nil {
		return "", err
	}
	if err := stage.Sync(); err != nil {
		return "", err
	}
	if err := stage.Close(); err != nil {
		return "", err
	}
	if err := asset.VerifyFile(stage.Name()); err != nil {
		return "", err
	}
	// Hard link preserves the old image without another large copy.
	backup := stage.Name() + ".previous.AppImage"
	if err := os.Link(current, backup); err != nil {
		return "", err
	}
	if err := os.Rename(stage.Name(), current); err != nil {
		return "", err
	}
	return backup, nil
}
