//go:build !windows

package runtimes

import (
	"context"
	"os"
)

func renameRuntime(_ context.Context, oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}
