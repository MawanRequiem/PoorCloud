package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestSignerRefusesMetadataTheUpdaterCannotUse(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RELEASE_PUBLIC_KEY", hex.EncodeToString(public))
	t.Setenv("RELEASE_SIGNING_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	for _, name := range []string{"valid", "invalid version", "duplicate", "empty"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			asset := filepath.Join(dir, "portable.zip")
			data := []byte("artifact")
			if name == "empty" {
				data = nil
			}
			if err := os.WriteFile(asset, data, 0600); err != nil {
				t.Fatal(err)
			}
			os.Args = []string{"release-manifest", "v1.2.3", dir, asset}
			if name == "invalid version" {
				os.Args[1] = "1.2.3"
			} else if name == "duplicate" {
				os.Args = append(os.Args, asset)
			}
			err := run()
			body, bodyErr := os.ReadFile(filepath.Join(dir, "release-manifest.json"))
			sig, sigErr := os.ReadFile(filepath.Join(dir, "release-manifest.sig"))
			if name == "valid" {
				if err != nil || bodyErr != nil || sigErr != nil || !ed25519.Verify(public, body, sig) {
					t.Fatalf("valid release was not signed: %v, %v, %v", err, bodyErr, sigErr)
				}
			} else if err == nil || !os.IsNotExist(bodyErr) || !os.IsNotExist(sigErr) {
				t.Fatalf("invalid release produced output: %v, %v, %v", err, bodyErr, sigErr)
			}
		})
	}
}
