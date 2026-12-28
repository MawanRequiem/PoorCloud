package runtimes

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExtractionBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		os      string
		product string
		want    time.Duration
	}{
		{name: "windows go", os: "windows", product: "go", want: 6 * time.Minute},
		{name: "other windows product", os: "windows", product: "node", want: time.Minute},
		{name: "other operating system", os: "linux", product: "go", want: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractionBudget(&CatalogEntry{OS: tc.os, Product: tc.product}); got != tc.want {
				t.Fatalf("extractionBudget() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestExtractZipChecksCanceledContextBeforeOpeningArchive(t *testing.T) {
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	w, err := zw.Create("root/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("valid")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "valid.zip")
	if err := os.WriteFile(archive, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = extractZip(ctx, &CatalogEntry{Format: "zip", StripComponents: 1, MaxFileCount: 10, MaxExtractedBytes: 1024}, archive, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("extractZip() error = %v, want context.Canceled", err)
	}
}
