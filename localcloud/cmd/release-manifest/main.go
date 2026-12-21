package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"localcloud/engine/core"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 4 {
		return fmt.Errorf("usage: release-manifest VERSION OUTPUT_DIR ASSETS...")
	}
	block, _ := pem.Decode([]byte(os.Getenv("RELEASE_SIGNING_KEY")))
	if block == nil {
		return fmt.Errorf("release signing key is missing")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return fmt.Errorf("release key must be Ed25519")
	}
	if hex.EncodeToString(key.Public().(ed25519.PublicKey)) != os.Getenv("RELEASE_PUBLIC_KEY") {
		return fmt.Errorf("release signing key does not match the embedded public key")
	}
	manifest := core.ReleaseManifest{Version: os.Args[1]}
	for _, name := range os.Args[3:] {
		file, err := os.Open(name)
		if err != nil {
			return err
		}
		h := sha256.New()
		size, err := io.Copy(h, file)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		manifest.Assets = append(manifest.Assets, core.ReleaseAsset{Name: filepath.Base(name), SHA256: hex.EncodeToString(h.Sum(nil)), Size: size})
	}
	if err := manifest.Validate(); err != nil {
		return err
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	signature := ed25519.Sign(key, body)
	if err := os.WriteFile(filepath.Join(os.Args[2], "release-manifest.json"), body, 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(os.Args[2], "release-manifest.sig"), signature, 0644)
}
