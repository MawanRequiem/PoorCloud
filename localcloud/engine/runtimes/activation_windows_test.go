//go:build windows

package runtimes

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRenameWithRetryRetriesTransientWindowsErrors(t *testing.T) {
	attempts := 0
	err := renameWithRetry(context.Background(), "from", "to", func(string, string) error {
		attempts++
		if attempts < 3 {
			return windows.ERROR_ACCESS_DENIED
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("renameWithRetry: attempts=%d err=%v", attempts, err)
	}
}

func TestRenameWithRetryRejectsPermanentError(t *testing.T) {
	permanent := errors.New("permanent failure")
	attempts := 0
	err := renameWithRetry(context.Background(), "from", "to", func(string, string) error {
		attempts++
		return permanent
	})
	if !errors.Is(err, permanent) || attempts != 1 {
		t.Fatalf("renameWithRetry: attempts=%d err=%v", attempts, err)
	}
}

func TestRenameWithRetryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	err := renameWithRetry(ctx, "from", "to", func(string, string) error {
		attempts++
		cancel()
		return windows.ERROR_SHARING_VIOLATION
	})
	if !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("renameWithRetry: attempts=%d err=%v", attempts, err)
	}
}
