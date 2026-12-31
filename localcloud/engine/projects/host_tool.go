package projects

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func resolvedHostTool(name string) (string, error) {
	lookupName := name
	if runtime.GOOS == "windows" {
		ext := filepath.Ext(name)
		if ext == "" {
			lookupName += ".exe"
		} else if !strings.EqualFold(ext, ".exe") {
			return "", exec.ErrNotFound
		}
	}
	path, err := exec.LookPath(lookupName)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Base(path), lookupName) {
		return "", exec.ErrNotFound
	}
	if !filepath.IsAbs(path) {
		return "", exec.ErrDot
	}
	return path, nil
}

func hostToolCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	path, err := resolvedHostTool(name)
	if err != nil {
		return &exec.Cmd{Err: err}
	}
	return exec.CommandContext(ctx, path, args...)
}
