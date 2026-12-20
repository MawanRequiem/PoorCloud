package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseVersionRejectsDowngrade(t *testing.T) {
	if newerRelease("v1.2.3", "v1.2.3") || newerRelease("v1.9.0", "v1.10.0") || !newerRelease("v2.0.0", "v1.99.99") {
		t.Fatal("version order incorrect")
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
	if err := verifyReleaseAsset(file, manifest.Assets[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyReleaseAsset(file, manifest.Assets[0]); err == nil {
		t.Fatal("tampered archive accepted")
	}
}
