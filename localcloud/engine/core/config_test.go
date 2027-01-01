package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigStorageInjectionAndAtomicSave(t *testing.T) {
	tempDir := t.TempDir()
	SetStorageDir(tempDir)
	defer ResetStorageDir()

	// 1. Initial load should return default empty config when file doesn't exist
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig on nonexistent file: %v", err)
	}
	if cfg.LastProjectPath != "" {
		t.Fatalf("expected empty LastProjectPath, got %q", cfg.LastProjectPath)
	}

	// 2. Save config
	cfg.LastProjectPath = "/test/path"
	cfg.HostProtection = &HostProtection{Mode: "strict", CPUHeadroom: 1.5, MemoryHeadroomMB: 512}
	cfg.LastRunConfig = &RunConfigSave{
		ScriptName: "dev",
		Port:       3000,
		MemoryMB:   512,
		CPUCores:   2.0,
		TunnelMode: "ephemeral",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// 3. Verify file exists in tempDir and not elsewhere
	expectedFile := filepath.Join(tempDir, "config.json")
	if _, err := os.Stat(expectedFile); err != nil {
		t.Fatalf("expected config.json at %s: %v", expectedFile, err)
	}

	// 4. Verify no stray temporary files were left behind
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("unexpected entries in storage dir: %+v", entries)
	}

	// 5. Load and verify contents
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.LastProjectPath != "/test/path" {
		t.Fatalf("expected LastProjectPath '/test/path', got %q", loaded.LastProjectPath)
	}
	if loaded.LastRunConfig == nil || loaded.LastRunConfig.Port != 3000 {
		t.Fatalf("expected Port 3000, got %+v", loaded.LastRunConfig)
	}
	if loaded.HostProtection == nil || *loaded.HostProtection != *cfg.HostProtection || loaded.LastRunConfig.MemoryMB != 512 {
		t.Fatalf("host protection or saved service limits changed: %+v", loaded)
	}
	loaded.HostProtection.Mode = "invalid"
	if err := SaveConfig(loaded); err == nil {
		t.Fatal("saved invalid host protection policy")
	}
	saved, err := LoadConfig()
	if err != nil || saved.Revision != cfg.Revision || saved.HostProtection.Mode != "strict" {
		t.Fatalf("invalid save changed persisted settings: %+v, %v", saved, err)
	}

	// 6. Test corrupt config handling
	if err := os.WriteFile(expectedFile, []byte("{invalid json"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected error on corrupt config.json, got nil")
	}
}

func TestConfigDowngradePreservesNewerSchema(t *testing.T) {
	dir := t.TempDir()
	SetStorageDir(dir)
	t.Cleanup(ResetStorageDir)
	path := filepath.Join(dir, "config.json")
	original := []byte(`{"schemaVersion":2,"revision":3,"futureSetting":"keep"}`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(); err == nil {
		t.Fatal("newer config accepted")
	}
	if err := SaveConfig(&AppConfig{Revision: 3}); err == nil {
		t.Fatal("newer config overwritten")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(original) {
		t.Fatalf("configuration changed: %s %v", data, err)
	}
}

func TestRecoveryRetryLimitPersistsAndRejectsInvalidValues(t *testing.T) {
	SetStorageDir(t.TempDir())
	t.Cleanup(ResetStorageDir)
	cfg := &AppConfig{Recovery: &RecoveryConfig{RetryLimit: new(0)}}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig()
	if err != nil || loaded.Recovery.RetryLimit == nil || *loaded.Recovery.RetryLimit != 0 {
		t.Fatalf("disabled retries not preserved: %+v, %v", loaded, err)
	}
	for _, limit := range []int{-1, 6} {
		cfg.Recovery.RetryLimit = &limit
		if err := SaveConfig(cfg); err == nil {
			t.Fatalf("accepted retry limit %d", limit)
		}
	}
}

func TestConfigSentinelIsolation(t *testing.T) {
	sentinelDir := t.TempDir()
	sentinelFile := filepath.Join(sentinelDir, "sentinel.txt")
	if err := os.WriteFile(sentinelFile, []byte("untouched"), 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	testDir := t.TempDir()
	SetStorageDir(testDir)
	defer ResetStorageDir()

	cfg := &AppConfig{LastProjectPath: "/sentinel/test"}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Sentinel file must remain untouched
	content, err := os.ReadFile(sentinelFile)
	if err != nil || string(content) != "untouched" {
		t.Fatalf("sentinel was modified or missing: %v, content=%q", err, string(content))
	}
}
