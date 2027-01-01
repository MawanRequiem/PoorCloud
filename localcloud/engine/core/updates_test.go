package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReleaseVersionRejectsDowngrade(t *testing.T) {
	if newerRelease("v1.2.3", "v1.2.3") || newerRelease("v1.9.0", "v1.10.0") || !newerRelease("v2.0.0", "v1.99.99") {
		t.Fatal("version order incorrect")
	}
}

func TestPublishReleaseAssetPreservesExecutableMode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AppImage is a Linux release format")
	}
	data := []byte("appimage fixture")
	digest := sha256.Sum256(data)
	for _, test := range []struct {
		name string
		mode os.FileMode
	}{{"poorcloud.AppImage", 0700}, {"poorcloud.zip", 0600}} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			staged := filepath.Join(dir, "staged")
			target := filepath.Join(dir, test.name)
			if err := os.WriteFile(staged, data, 0600); err != nil {
				t.Fatal(err)
			}
			asset := ReleaseAsset{Name: test.name, SHA256: hex.EncodeToString(digest[:]), Size: int64(len(data))}
			if err := publishReleaseAsset(staged, target, asset); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != test.mode {
				t.Fatalf("download mode = %o, want %o", got, test.mode)
			}
		})
	}
}

func TestReviewedUpdateFileRejectsTamperingAndWrongPlatform(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	name := "localcloud-amd64-installer.exe"
	if runtime.GOOS == "linux" {
		name = "poorcloud-v1.2.3-x86_64.AppImage"
		t.Setenv("APPIMAGE", "/tmp/current.AppImage")
	}
	data := []byte("verified fixture")
	sum := sha256.Sum256(data)
	state := UpdateState{Installed: "v1.0.0", Manifest: &ReleaseManifest{Version: "v1.2.3", Assets: []ReleaseAsset{{Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}}}}
	dir, _ := GetStorageDir()
	path := filepath.Join(dir, "updates", "v1.2.3", name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, asset, err := reviewedUpdateFile(state, "v1.2.3", name); err != nil || got != path || asset != state.Manifest.Assets[0] {
		t.Fatalf("verified file: %q %v", got, err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reviewedUpdateFile(state, "v1.2.3", name); err == nil {
		t.Fatal("modified update accepted")
	}
	if _, _, err := reviewedUpdateFile(state, "v1.2.2", name); err == nil {
		t.Fatal("stale release accepted")
	}
	state.PackageManaged = true
	if _, _, err := reviewedUpdateFile(state, "v1.2.3", name); err == nil {
		t.Fatal("package-managed update accepted")
	}
}

func TestSignedUpdateManifestAndArtifact(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("release fixture")
	sum := sha256.Sum256(data)
	manifest := ReleaseManifest{Version: "v1.2.3", Assets: []ReleaseAsset{{Name: "poorcloud.zip", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}}}
	body, _ := json.Marshal(manifest)
	signature := ed25519.Sign(private, body)
	verified, err := verifyReleaseManifest(public, body, signature)
	if err != nil || verified.Version != manifest.Version {
		t.Fatalf("verified=%+v %v", verified, err)
	}
	body[0] = ' '
	if _, err := verifyReleaseManifest(public, body, signature); err == nil {
		t.Fatal("tampered manifest accepted")
	}
	file := filepath.Join(t.TempDir(), "asset")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Assets[0].VerifyFile(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Assets[0].VerifyFile(file); err == nil {
		t.Fatal("tampered archive accepted")
	}
}
