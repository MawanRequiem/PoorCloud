package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"localcloud/engine/core"
)

func TestConnectorDownloadDestinationPolicy(t *testing.T) {
	for _, target := range []string{
		"http://github.com/release", "https://attacker.amazonaws.com/release",
		"https://attacker.githubusercontent.com/release", "https://token@github.com/release",
		"https://github.com:444/release", "https://github.com/release#fragment",
	} {
		u, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		if validateConnectorDownloadURL(u, false) == nil {
			t.Fatalf("accepted %s", target)
		}
	}
	u, _ := url.Parse("https://release-assets.githubusercontent.com/asset")
	if err := validateConnectorDownloadURL(u, false); err != nil {
		t.Fatal(err)
	}
}

func TestAppBinDirCorrectsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not enforced on Windows")
	}
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	bin := filepath.Join(tempDir, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0755); err != nil {
		t.Fatal(err)
	}

	got, err := appBinDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != bin {
		t.Fatalf("appBinDir() = %q, want %q", got, bin)
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0700 {
		t.Fatalf("bin directory mode = %04o, want 0700", mode)
	}
}

func TestCopyExecutableFilePreservesPayloadAndOwnerOnlyMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("active executable mode is platform-specific")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "versioned")
	dst := filepath.Join(dir, "cloudflared")
	payload := mockExecutableContent("2024.8.3")
	if err := os.WriteFile(src, payload, 0600); err != nil {
		t.Fatal(err)
	}

	if err := copyExecutableFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("active executable payload = %q, want %q", got, payload)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0700 {
		t.Fatalf("active executable mode = %04o, want 0700", mode)
	}
}

func TestInstallCloudflaredProbeFailurePreservesActiveBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX executable")
	}
	core.SetStorageDir(t.TempDir())
	defer core.ResetStorageDir()
	bin, err := appBinDir()
	if err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(bin, "cloudflared")
	previous := mockExecutableContent("2024.8.3")
	if err := os.WriteFile(active, previous, 0700); err != nil {
		t.Fatal(err)
	}
	payload := mockExecutableContent("wrong-version")
	digest := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) }))
	defer server.Close()
	asset := CloudflaredAsset{Version: "2024.8.3", URL: server.URL, SHA256: hex.EncodeToString(digest[:]), MaxSize: 1024}
	if _, err := installCloudflaredAsset(context.Background(), asset, server.Client(), true, nil); err == nil {
		t.Fatal("wrong version accepted")
	}
	got, err := os.ReadFile(active)
	if err != nil || string(got) != string(previous) {
		t.Fatalf("failed preflight changed working binary: %q, %v", got, err)
	}
}

func mockExecutableContent(version string) []byte {
	if runtime.GOOS == "windows" {
		return []byte("@echo off\r\necho cloudflared version " + version + "\r\n")
	}
	return []byte("#!/bin/sh\necho 'cloudflared version " + version + "'\n")
}

func TestInstallCloudflaredDigestMismatch(t *testing.T) {
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	payload := mockExecutableContent("2024.8.3")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     server.URL,
		SHA256:  "0000000000000000000000000000000000000000000000000000000000000000",
		MaxSize: 10 * 1024 * 1024,
	}

	_, err := installCloudflaredAsset(context.Background(), asset, server.Client(), true, nil)
	if err == nil {
		t.Fatal("expected sha256 mismatch error, got nil")
	}
	if !strings.Contains(err.Error(), "sha256 digest mismatch") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestInstallCloudflaredTruncationAndByteCeiling(t *testing.T) {
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	largePayload := make([]byte, 1024*1024) // 1MB
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(largePayload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(largePayload)
	}))
	defer server.Close()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     server.URL,
		SHA256:  "dummy",
		MaxSize: 512 * 1024, // 512KB limit, less than payload
	}

	_, err := installCloudflaredAsset(context.Background(), asset, server.Client(), true, nil)
	if err == nil {
		t.Fatal("expected size ceiling error, got nil")
	}
	if !strings.Contains(err.Error(), "download too large") && !strings.Contains(err.Error(), "exceeded maximum") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCloudflaredDisallowedRedirect(t *testing.T) {
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	evilServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("evil"))
	}))
	defer evilServer.Close()

	redirectServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilServer.URL, http.StatusFound)
	}))
	defer redirectServer.Close()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     redirectServer.URL,
		SHA256:  "dummy",
		MaxSize: 10 * 1024 * 1024,
	}

	// allowLocal is false, so redirect to 127.0.0.1 must be rejected by isAllowedRedirectHost
	_, err := installCloudflaredAsset(context.Background(), asset, nil, false, nil)
	if err == nil {
		t.Fatal("expected disallowed redirect error, got nil")
	}
	if !strings.Contains(err.Error(), "disallowed host") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestInstallCloudflaredCanceled(t *testing.T) {
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Hang until client cancels
		time.Sleep(2 * time.Second)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     server.URL,
		SHA256:  "dummy",
		MaxSize: 10 * 1024 * 1024,
	}

	_, err := installCloudflaredAsset(ctx, asset, server.Client(), true, nil)
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

func TestInstallCloudflaredRejectsActiveTunnel(t *testing.T) {
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	manager.mu.Lock()
	manager.instances["active-test"] = &TunnelInstance{
		ProjectID: "active-test",
		Status:    "CONNECTED",
	}
	manager.mu.Unlock()
	defer func() {
		manager.mu.Lock()
		delete(manager.instances, "active-test")
		manager.mu.Unlock()
	}()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     "http://127.0.0.1:9999",
		SHA256:  "dummy",
		MaxSize: 10 * 1024 * 1024,
	}

	_, err := installCloudflaredAsset(context.Background(), asset, nil, true, nil)
	if err == nil {
		t.Fatal("expected error due to active tunnel, got nil")
	}
	if !strings.Contains(err.Error(), "actively running") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCloudflaredSuccessAndProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock script execution requires shell")
	}
	tempDir := t.TempDir()
	core.SetStorageDir(tempDir)
	defer core.ResetStorageDir()

	payload := mockExecutableContent("2024.8.3")
	h := sha256.Sum256(payload)
	expectedDigest := hex.EncodeToString(h[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	asset := CloudflaredAsset{
		Version: "2024.8.3",
		URL:     server.URL,
		SHA256:  expectedDigest,
		MaxSize: 10 * 1024 * 1024,
	}

	progressCalled := false
	installedPath, err := installCloudflaredAsset(context.Background(), asset, server.Client(), true, func(pct int) {
		progressCalled = true
	})
	if err != nil {
		t.Fatalf("installation failed: %v", err)
	}
	if !progressCalled {
		t.Fatal("expected progress callback to be invoked")
	}
	info, err := os.Stat(installedPath)
	if err != nil {
		t.Fatalf("installed binary not found: %v", err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Fatalf("installed binary mode = %04o, want owner-only 0700", got)
	}
}
