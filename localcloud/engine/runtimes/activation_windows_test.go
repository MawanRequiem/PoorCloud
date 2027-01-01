//go:build windows

package runtimes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRetryWindowsOperationRemovalClassification(t *testing.T) {
	for _, tc := range []struct {
		name        string
		failure     error
		failures    int
		wantSuccess bool
	}{
		{name: "wrapped sharing violation", failure: fmt.Errorf("wrapped: %w", windows.ERROR_SHARING_VIOLATION), failures: 2, wantSuccess: true},
		{name: "wrapped lock violation", failure: fmt.Errorf("wrapped: %w", windows.ERROR_LOCK_VIOLATION), failures: 2, wantSuccess: true},
		{name: "permanent error", failure: windows.ERROR_INVALID_PARAMETER, failures: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			err := retryWindowsOperation(context.Background(), func() error {
				attempts++
				if attempts <= tc.failures || !tc.wantSuccess {
					return tc.failure
				}
				return nil
			}, transientRemovalError)
			wantAttempts := tc.failures
			if tc.wantSuccess {
				wantAttempts++
			}
			if tc.wantSuccess && err != nil || !tc.wantSuccess && !errors.Is(err, tc.failure) || attempts != wantAttempts {
				t.Fatalf("retryWindowsOperation: attempts=%d err=%v; want attempts=%d success=%t", attempts, err, wantAttempts, tc.wantSuccess)
			}
		})
	}
}

func TestRetryWindowsOperationRemovalExhaustsSharingViolation(t *testing.T) {
	underlying := fmt.Errorf("wrapped: %w", windows.ERROR_SHARING_VIOLATION)
	attempts := 0
	err := retryWindowsOperation(context.Background(), func() error {
		attempts++
		return underlying
	}, transientRemovalError)
	if attempts != activationRenameAttempts || err != underlying {
		t.Fatalf("retryWindowsOperation: attempts=%d err=%v; want attempts=%d, original error %v", attempts, err, activationRenameAttempts, underlying)
	}
}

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

func TestRemoveManagedRuntimeRetriesTransientWindowsSharingLock(t *testing.T) {
	if len(StaticCatalog) == 0 {
		t.Fatal("runtime catalog is empty")
	}
	catalogID := StaticCatalog[0].ID
	storageDir := t.TempDir()
	installDir := filepath.Join(storageDir, catalogID)
	if err := os.MkdirAll(installDir, 0700); err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(installDir, "node.exe")
	if err := os.WriteFile(nodePath, []byte("dummy runtime"), 0600); err != nil {
		t.Fatal(err)
	}

	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(nodePath), windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("open exclusive node.exe handle: %v", err)
	}
	if err := os.Remove(nodePath); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("os.Remove locked node.exe: got %v, want sharing violation", err)
	}

	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	time.AfterFunc(50*time.Millisecond, func() { closed <- windows.CloseHandle(handle) })
	removeErr := mgr.RemoveManagedRuntime(catalogID)
	if closeErr := <-closed; closeErr != nil {
		t.Fatalf("release node.exe sharing lock: %v", closeErr)
	}
	if removeErr != nil {
		t.Fatalf("RemoveManagedRuntime: %v", removeErr)
	}
	if _, err := os.Stat(installDir); !os.IsNotExist(err) {
		t.Fatalf("install directory remains after removal: stat err=%v", err)
	}
}
