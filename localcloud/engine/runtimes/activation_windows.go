//go:build windows

package runtimes

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const activationRenameAttempts = 8

func renameRuntime(ctx context.Context, oldPath, newPath string) error {
	return renameWithRetry(ctx, oldPath, newPath, os.Rename)
}

func renameWithRetry(ctx context.Context, oldPath, newPath string, rename func(string, string) error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := rename(oldPath, newPath)
		if err == nil || !transientRenameError(err) || attempt+1 >= activationRenameAttempts {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func transientRenameError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
