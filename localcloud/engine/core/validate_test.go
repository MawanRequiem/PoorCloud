package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidatePort(t *testing.T) {
	validPorts := []int{1025, 3000, 8080, 65535}
	for _, p := range validPorts {
		if err := ValidatePort(p); err != nil {
			t.Errorf("expected port %d to be valid, got error: %v", p, err)
		}
	}

	invalidPorts := []int{-1, 0, 80, 443, 1024, 65536, 70000}
	for _, p := range invalidPorts {
		if err := ValidatePort(p); err == nil {
			t.Errorf("expected port %d to be invalid, got nil", p)
		}
	}
}

func TestValidatePath(t *testing.T) {
	// 1. Valid existing directory
	tempDir := t.TempDir()
	if err := ValidatePath(tempDir); err != nil {
		t.Fatalf("expected valid dir %s, got %v", tempDir, err)
	}

	// 2. Harmless folder name containing ".." as a substring
	harmlessDir := filepath.Join(tempDir, "my..project..folder")
	if err := os.Mkdir(harmlessDir, 0755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := ValidatePath(harmlessDir); err != nil {
		t.Fatalf("expected folder with '..' substring to be valid, got %v", err)
	}

	// 3. Path traversal attempts
	traversals := []string{
		"../relative",
		filepath.Join(tempDir, "..", "..", "etc"),
		"..",
	}
	for _, trav := range traversals {
		if err := ValidatePath(trav); err == nil {
			t.Errorf("expected traversal %q to be rejected, got nil", trav)
		}
	}

	// 4. Nonexistent path
	nonexistent := filepath.Join(tempDir, "does-not-exist")
	if err := ValidatePath(nonexistent); err == nil {
		t.Errorf("expected nonexistent path to be rejected, got nil")
	}

	// 5. File instead of directory
	filePath := filepath.Join(tempDir, "regular-file.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := ValidatePath(filePath); err == nil {
		t.Errorf("expected file path to be rejected as not a directory, got nil")
	}
}

func TestValidateProjectPath(t *testing.T) {
	tempDir := t.TempDir()

	// Initially no package.json
	if err := ValidateProjectPath(tempDir); err == nil {
		t.Error("expected error when package.json is missing, got nil")
	}

	// Create package.json as a directory (invalid)
	pkgDir := filepath.Join(tempDir, "package.json")
	if err := os.Mkdir(pkgDir, 0755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := ValidateProjectPath(tempDir); err == nil {
		t.Error("expected error when package.json is a directory, got nil")
	}
	_ = os.Remove(pkgDir)

	// Create valid readable regular package.json
	pkgFile := filepath.Join(tempDir, "package.json")
	if err := os.WriteFile(pkgFile, []byte(`{"name":"test"}`), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := ValidateProjectPath(tempDir); err != nil {
		t.Errorf("expected valid project path with package.json, got %v", err)
	}
}

func TestValidateScriptName(t *testing.T) {
	scripts := map[string]string{
		"dev":   "vite",
		"build": "vite build",
		"start": "node server.js",
	}

	if err := ValidateScriptName("dev", scripts); err != nil {
		t.Errorf("expected 'dev' to be valid, got: %v", err)
	}
	if err := ValidateScriptName("test", scripts); err == nil {
		t.Error("expected missing script 'test' to return error, got nil")
	}
}
