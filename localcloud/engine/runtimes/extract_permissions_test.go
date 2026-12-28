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
