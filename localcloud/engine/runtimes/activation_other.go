//go:build !windows

package runtimes

import (
	"context"
	"os"
)

func renameRuntime(_ context.Context, oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}

func removeRuntime(path string) error {
	return os.RemoveAll(path)
}
