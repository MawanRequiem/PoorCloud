package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ponytail: pure validation functions, zero deps, no struct.

// ValidatePort checks that port is between 1025 and 65535.
func ValidatePort(port int) error {
	if port <= 1024 || port > 65535 {
		return fmt.Errorf("port must be between 1025 and 65535, got %d", port)
	}
	return nil
}

// ValidatePath checks that path exists, is a directory, and has no traversal components.
// Harmless directory names containing ".." as a substring (e.g. "/path/to/my..project") are allowed.
func ValidatePath(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("path cannot be empty")
	}
	cleaned := filepath.Clean(filepath.FromSlash(path))
	for _, part := range strings.Split(cleaned, string(filepath.Separator)) {
		if part == ".." {
			return fmt.Errorf("path traversal not allowed: %s", path)
		}
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("path does not exist: %s", cleaned)
		}
		return fmt.Errorf("cannot access path: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory: %s", cleaned)
	}
	return nil
}

// ValidateProjectPath checks that dir exists, is a directory, has no traversal,
// and contains a readable regular package.json file.
func ValidateProjectPath(dir string) error {
	if err := ValidatePath(dir); err != nil {
		return err
	}
	pkgPath := filepath.Join(dir, "package.json")
	info, err := os.Stat(pkgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("package.json not found in %s", dir)
		}
		return fmt.Errorf("cannot access package.json: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("package.json is not a regular file in %s", dir)
	}
	f, err := os.Open(pkgPath)
	if err != nil {
		return fmt.Errorf("package.json is not readable: %w", err)
	}
	_ = f.Close()
	return nil
}

// ValidateScriptName checks that name is a key in the scripts map.
func ValidateScriptName(name string, scripts map[string]string) error {
	if _, ok := scripts[name]; !ok {
		return fmt.Errorf("script '%s' not found in package.json", name)
	}
	return nil
}
