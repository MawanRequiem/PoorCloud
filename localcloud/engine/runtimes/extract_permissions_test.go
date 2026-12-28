package runtimes

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExtractArchiveBinaryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file permissions are not available on Windows")
	}

	const contents = "plain data"
	root := t.TempDir()
	archive := filepath.Join(root, "tool.bin")
	target := filepath.Join(root, "extracted")
	if err := os.WriteFile(archive, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	entry := &CatalogEntry{
		Format:             "binary",
		RelativeExecutable: "bin/tool",
		MaxExtractedBytes:  100,
	}
	if err := ExtractArchive(context.Background(), entry, archive, target); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(target, "bin", "tool")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Errorf("mode = %#o, want %#o", got, 0700)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != contents {
		t.Errorf("contents = %q, want %q", got, contents)
	}
}

func TestArchiveExtractionPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file permissions are not available on Windows")
	}

	for _, tc := range []struct {
		name     string
		data     []byte
		fileMode os.FileMode
	}{
		{name: "tar.gz", data: createTarGzFixture(t, map[string]string{
			"root/explicit/child/payload": "plain data",
		}, nil), fileMode: 0700},
		{name: "zip", data: createZipFixture(t, map[string]string{
			"root/explicit/":              "",
			"root/explicit/child/payload": "plain data",
		}), fileMode: 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			archive := filepath.Join(root, "archive")
			if err := os.WriteFile(archive, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(root, "extracted")
			entry := &CatalogEntry{Format: tc.name, MaxFileCount: 10, MaxExtractedBytes: 100}
			if err := ExtractArchive(context.Background(), entry, archive, target); err != nil {
				t.Fatal(err)
			}

			for _, path := range []string{
				target,
				filepath.Join(target, "root"),
				filepath.Join(target, "root", "explicit"),
				filepath.Join(target, "root", "explicit", "child"),
			} {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != 0700 {
					t.Errorf("directory %s mode = %#o, want %#o", path, got, 0700)
				}
			}
			info, err := os.Stat(filepath.Join(target, "root", "explicit", "child", "payload"))
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tc.fileMode {
				t.Errorf("payload mode = %#o, want %#o", got, tc.fileMode)
			}
		})
	}
}

func TestArchiveExtractionDirectoryBlocker(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "tar.gz", data: createTarGzFixture(t, map[string]string{
			"root/blocker/child/payload": "plain data",
		}, nil)},
		{name: "zip", data: createZipFixture(t, map[string]string{
			"root/blocker/child/payload": "plain data",
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			archive := filepath.Join(root, "archive")
			if err := os.WriteFile(archive, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(root, "extracted")
			if err := os.MkdirAll(filepath.Join(target, "root"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "root", "blocker"), []byte("blocker"), 0600); err != nil {
				t.Fatal(err)
			}
			entry := &CatalogEntry{Format: tc.name, MaxFileCount: 10, MaxExtractedBytes: 100}
			if err := ExtractArchive(context.Background(), entry, archive, target); err == nil || !strings.Contains(err.Error(), "create parent directory") {
				t.Fatalf("error = %v, want parent-directory creation failure", err)
			}
		})
	}
}
func TestWriteExtractedFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file permissions are not available on Windows")
	}

	for _, tc := range []struct {
		name string
		mode int64
		want os.FileMode
	}{
		{name: "executable", mode: 0755, want: 0700},
		{name: "non-executable", mode: 0644, want: 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "file")
			if _, err := writeExtractedFile(strings.NewReader("plain data"), path, tc.mode, 100); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tc.want {
				t.Errorf("mode = %#o, want %#o", got, tc.want)
			}
		})
	}
}
