package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"localcloud/engine/core"
)

func TestWindowsUpdateRejectsModifiedInstaller(t *testing.T) {
	path := filepath.Join(t.TempDir(), "poorcloud-amd64-installer.exe")
	if err := os.WriteFile(path, []byte("modified fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	original := []byte("original fixture")
	asset := core.ReleaseAsset{Name: filepath.Base(path), Size: int64(len(original)), SHA256: fmt.Sprintf("%x", sha256.Sum256(original))}
	if err := launchVerifiedUpdate(path, asset); err == nil || err.Error() != "release asset integrity check failed" {
		t.Fatalf("modified installer reached launch: %v", err)
	}
}
