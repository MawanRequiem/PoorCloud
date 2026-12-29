package runtimes

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCatalogIncludesVerifiedNodeLinuxVersions(t *testing.T) {
	for _, tc := range []struct {
		id   string
		arch string
		url  string
	}{
		{"node-22.17.1-linux-x64", "amd64", "https://nodejs.org/dist/v22.17.1/node-v22.17.1-linux-x64.tar.gz"},
		{"node-22.17.1-linux-arm64", "arm64", "https://nodejs.org/dist/v22.17.1/node-v22.17.1-linux-arm64.tar.gz"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			entry, err := LookupCatalog(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if entry.Product != "node" || entry.Version != "22.17.1" || entry.OS != "linux" || entry.Arch != tc.arch {
				t.Fatalf("unexpected Node entry: %+v", entry)
			}
			if entry.URL != tc.url {
				t.Fatalf("unexpected Node publisher URL: got %q, want %q", entry.URL, tc.url)
			}
			if entry.Format != "tar.gz" {
				t.Fatalf("unexpected Node archive format: got %q, want %q", entry.Format, "tar.gz")
			}
			if err := entry.ValidateProbeOutput("v22.17.1"); err != nil {
				t.Fatalf("publisher runtime probe rejected version: %v", err)
			}
		})
	}
}
func TestCatalogIncludesVerifiedNodeWindowsVersion(t *testing.T) {
	entry, err := LookupCatalog("node-22.17.1-windows-x64")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Product != "node" || entry.Version != "22.17.1" || entry.OS != "windows" || entry.Arch != "amd64" || entry.ExpectedSHA256 != "b1fdb5635ba860f6bf71474f2ca882459a582de49b1d869451e3ad188e3943eb" {
		t.Fatalf("unexpected verified Node entry: %+v", entry)
	}
	if err := entry.ValidateProbeOutput("v22.17.1"); err != nil {
		t.Fatalf("publisher runtime probe rejected version: %v", err)
	}
}

func TestCatalogLookupAndHostSupport(t *testing.T) {
	if len(StaticCatalog) == 0 {
		t.Fatal("StaticCatalog is empty")
	}

	for _, entry := range StaticCatalog {
		if entry.ID == "" || entry.Product == "" || entry.Version == "" {
			t.Errorf("incomplete catalog entry %+v", entry)
		}
		if len(entry.ExpectedSHA256) != 64 {
			t.Errorf("invalid sha256 for %s: %s", entry.ID, entry.ExpectedSHA256)
		}
		if entry.MaxCompressedBytes <= 0 || entry.MaxExtractedBytes <= 0 || entry.MaxFileCount <= 0 {
			t.Errorf("invalid byte/entry ceilings for %s", entry.ID)
		}
		if entry.RelativeExecutable == "" || len(entry.ProbeArgv) == 0 || entry.ExpectedVersionPattern == "" {
			t.Errorf("missing executable or probe definitions for %s", entry.ID)
		}

		found, err := LookupCatalog(entry.ID)
		if err != nil || found.ID != entry.ID {
			t.Errorf("LookupCatalog failed for %s: %v", entry.ID, err)
		}
	}

	// Unknown catalog ID
	if _, err := LookupCatalog("unknown-catalog-999"); err == nil {
		t.Fatal("expected error for unknown catalog ID")
	}
}

func TestCatalogRejectsUnrecognizedHostRequirements(t *testing.T) {
	for _, entry := range []CatalogEntry{
		{OS: runtime.GOOS, Arch: runtime.GOARCH, CPURequirement: "unknown-cpu"},
		{OS: runtime.GOOS, Arch: runtime.GOARCH, LibcRequirement: "unknown-libc"},
	} {
		if entry.IsSupportedOnHost() {
			t.Fatalf("unsupported runtime requirements advertised: %+v", entry)
		}
	}
}

func TestCatalogValidateProbeOutput(t *testing.T) {
	entry, err := LookupCatalog("node-20.18.0-linux-x64")
	if err != nil {
		t.Fatal(err)
	}

	if err := entry.ValidateProbeOutput("v20.18.0\n"); err != nil {
		t.Fatalf("expected valid match: %v", err)
	}
	if err := entry.ValidateProbeOutput("v18.19.0\n"); err == nil {
		t.Fatal("expected mismatch error for wrong version")
	}
}

func TestSystemCandidateDiscovery(t *testing.T) {
	candidates := ListRuntimeCandidates(context.Background())
	for _, c := range candidates {
		if c.Product == "" || c.Version == "" || c.Path == "" {
			t.Errorf("invalid system candidate %+v", c)
		}
		if c.Source != "system" {
			t.Errorf("unexpected source %q", c.Source)
		}
	}
}

func TestDownloadChecksumMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("different content than expected"))
	}))
	defer server.Close()

	entry := &CatalogEntry{
		ID:                 "test-dl-mismatch",
		URL:                server.URL + "/archive.tar.gz",
		ExpectedSHA256:     "0000000000000000000000000000000000000000000000000000000000000000",
		MaxCompressedBytes: 1024 * 1024,
	}

	dest := filepath.Join(t.TempDir(), "test.download")
	err := DownloadAndVerifyArchive(context.Background(), entry, dest, DownloadOptions{HTTPClient: server.Client()})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
}

func TestDownloadTruncation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "50000")
		_, _ = w.Write([]byte("short"))
	}))
	defer server.Close()

	entry := &CatalogEntry{
		ID:                 "test-dl-trunc",
		URL:                server.URL + "/archive.tar.gz",
		ExpectedSHA256:     "any",
		MaxCompressedBytes: 1024 * 1024,
	}

	dest := filepath.Join(t.TempDir(), "test.download")
	err := DownloadAndVerifyArchive(context.Background(), entry, dest, DownloadOptions{HTTPClient: server.Client()})
	if err == nil || !strings.Contains(err.Error(), "truncated download") {
		t.Fatalf("expected truncated download error, got: %v", err)
	}
}

func TestDownloadByteCeilingExceeded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("A"), 2000))
	}))
	defer server.Close()

	entry := &CatalogEntry{
		ID:                 "test-dl-ceiling",
		URL:                server.URL + "/archive.tar.gz",
		ExpectedSHA256:     "any",
		MaxCompressedBytes: 1000,
	}

	dest := filepath.Join(t.TempDir(), "test.download")
	err := DownloadAndVerifyArchive(context.Background(), entry, dest, DownloadOptions{HTTPClient: server.Client()})
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum compressed size") {
		t.Fatalf("expected ceiling exceeded error, got: %v", err)
	}
}

func TestDownloadRedirectAllowlist(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://disallowed-host.evil.com/payload.tar.gz", http.StatusFound)
	}))
	defer server.Close()

	entry := &CatalogEntry{
		ID:                     "test-dl-redirect",
		URL:                    server.URL + "/start",
		PermittedRedirectHosts: []string{"trusted.com"},
		ExpectedSHA256:         "any",
		MaxCompressedBytes:     1024 * 1024,
	}

	dest := filepath.Join(t.TempDir(), "test.download")
	err := DownloadAndVerifyArchive(context.Background(), entry, dest, DownloadOptions{HTTPClient: server.Client()})
	if err == nil || !strings.Contains(err.Error(), "not permitted") {
		t.Fatalf("expected redirect host disallowed error, got: %v", err)
	}
}

func TestDownloadContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte("delayed"))
	}))
	defer server.Close()

	entry := &CatalogEntry{
		ID:                 "test-dl-cancel",
		URL:                server.URL + "/archive.tar.gz",
		ExpectedSHA256:     "any",
		MaxCompressedBytes: 1024 * 1024,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	dest := filepath.Join(t.TempDir(), "test.download")
	err := DownloadAndVerifyArchive(ctx, entry, dest, DownloadOptions{HTTPClient: server.Client()})
	if err == nil {
		t.Fatal("expected context cancellation error")
	}
}

func createTarGzFixture(t *testing.T, files map[string]string, symlinks map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	for name, content := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0755,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	for linkName, target := range symlinks {
		hdr := &tar.Header{
			Name:     linkName,
			Mode:     0777,
			Typeflag: tar.TypeSymlink,
			Linkname: target,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func createZipFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArchiveExtractionTraversalGuard(t *testing.T) {
	evilTar := createTarGzFixture(t, map[string]string{
		"root/../../evil.txt": "escaped",
	}, nil)

	archivePath := filepath.Join(t.TempDir(), "evil.tar.gz")
	if err := os.WriteFile(archivePath, evilTar, 0600); err != nil {
		t.Fatal(err)
	}

	targetDir := filepath.Join(t.TempDir(), "extracted")
	entry := &CatalogEntry{
		Format:             "tar.gz",
		StripComponents:    1,
		MaxCompressedBytes: 1024 * 1024,
		MaxExtractedBytes:  1024 * 1024,
		MaxFileCount:       100,
	}

	err := ExtractArchive(context.Background(), entry, archivePath, targetDir)
	if err == nil || !strings.Contains(err.Error(), "illegal relative path segment") {
		t.Fatalf("expected path traversal rejection, got: %v", err)
	}
}

func TestArchiveRejectsUnsafeDestinations(t *testing.T) {
	cases := [][]string{{"/root/file"}, {"C:/file"}, {"../file"}, {"root/file", "root/file"}}
	if runtime.GOOS == "windows" {
		cases = append(cases, []string{"root/CON"}, []string{"root/File", "root/file"})
	}
	for _, names := range cases {
		t.Run(strings.Join(names, ","), func(t *testing.T) {
			var data bytes.Buffer
			zw := zip.NewWriter(&data)
			for _, name := range names {
				w, err := zw.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte("fixture")); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "fixture.zip")
			if err := os.WriteFile(archive, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			entry := &CatalogEntry{Format: "zip", StripComponents: 1, MaxFileCount: 10, MaxExtractedBytes: 1024}
			if err := ExtractArchive(t.Context(), entry, archive, t.TempDir()); err == nil {
				t.Fatal("accepted unsafe archive destinations")
			}
		})
	}
}

func TestArchiveExtractionSymlinkEscapeGuard(t *testing.T) {
	escapingTar := createTarGzFixture(t, map[string]string{
		"root/file.txt": "content",
	}, map[string]string{
		"root/bad_symlink": "../../../etc/passwd",
	})

	archivePath := filepath.Join(t.TempDir(), "symlink.tar.gz")
	if err := os.WriteFile(archivePath, escapingTar, 0600); err != nil {
		t.Fatal(err)
	}

	targetDir := filepath.Join(t.TempDir(), "extracted")
	entry := &CatalogEntry{
		Format:             "tar.gz",
		StripComponents:    1,
		MaxCompressedBytes: 1024 * 1024,
		MaxExtractedBytes:  1024 * 1024,
		MaxFileCount:       100,
	}

	err := ExtractArchive(context.Background(), entry, archivePath, targetDir)
	if err == nil || !strings.Contains(err.Error(), "escapes extract directory") {
		t.Fatalf("expected symlink escape rejection, got: %v", err)
	}
}

func TestArchiveRejectsLinkTraversalThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix symbolic link semantics")
	}
	root := filepath.Join(t.TempDir(), "extracted")
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Join(root, "file"), filepath.Join(filepath.Dir(root), "file")} {
		if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	links := []deferredLink{
		{linkPath: filepath.Join(root, "dir", "alias"), linkTarget: ".."},
		{linkPath: filepath.Join(root, "escape"), linkTarget: "dir/alias/../file"},
	}
	// The lexical target is dir/file, but the filesystem resolves outside root.
	if err := os.WriteFile(filepath.Join(root, "dir", "file"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := resolveDeferredLinks(root, links); err == nil {
		t.Fatal("accepted a link escaping the extraction root")
	}
}

func TestArchiveExtractionSymlinkOnlyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows symlink creation requires Developer Mode or elevated privileges")
	}
	archive := filepath.Join(t.TempDir(), "fixture.tar.gz")
	data := createTarGzFixture(t, map[string]string{"root/a/terminal": "terminal info"}, map[string]string{"root/1/terminal": "../a/terminal"})
	if err := os.WriteFile(archive, data, 0600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	entry := &CatalogEntry{Format: "tar.gz", StripComponents: 1, MaxFileCount: 2, MaxExtractedBytes: 1024}
	if err := ExtractArchive(t.Context(), entry, archive, root); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "1", "terminal"))
	if err != nil || string(got) != "terminal info" {
		t.Fatalf("symlink contents = %q, %v", got, err)
	}
}

func TestArchiveDecompressionBombGuard(t *testing.T) {
	bombTar := createTarGzFixture(t, map[string]string{
		"root/big.txt": strings.Repeat("A", 10000),
	}, nil)

	archivePath := filepath.Join(t.TempDir(), "bomb.tar.gz")
	if err := os.WriteFile(archivePath, bombTar, 0600); err != nil {
		t.Fatal(err)
	}

	targetDir := filepath.Join(t.TempDir(), "extracted")
	entry := &CatalogEntry{
		Format:             "tar.gz",
		StripComponents:    1,
		MaxCompressedBytes: 1024 * 1024,
		MaxExtractedBytes:  500, // Budget less than extracted content
		MaxFileCount:       100,
	}

	err := ExtractArchive(context.Background(), entry, archivePath, targetDir)
	if err == nil || (!strings.Contains(err.Error(), "exceeded maximum") && !strings.Contains(err.Error(), "budget")) {
		t.Fatalf("expected decompression budget error, got: %v", err)
	}
}

func createMultiVersionRuntimeFixture(t *testing.T) (*httptest.Server, []CatalogEntry) {
	files := map[string][]byte{}
	entries := make([]CatalogEntry, 2)
	for i, version := range []string{"1.0.0", "2.0.0"} {
		archive := createTarGzFixture(t, map[string]string{"runtime/bin/node": "#!/bin/sh\necho v" + version + "\n"}, nil)
		digest := sha256.Sum256(archive)
		id := "fixture-node-" + version
		files["/"+id+".tar.gz"] = archive
		entries[i] = CatalogEntry{
			ID: id, Product: "node", Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH,
			Format: "tar.gz", StripComponents: 1, MaxCompressedBytes: 1024 * 1024,
			MaxExtractedBytes: 1024 * 1024, MaxFileCount: 10,
			ExpectedSHA256: hex.EncodeToString(digest[:]), RelativeExecutable: "bin/node",
			ProbeArgv: []string{"--version"}, ExpectedVersionPattern: `^v` + strings.ReplaceAll(version, ".", `\.`),
			VerifiedDate: "2026-12-28",
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, ok := files[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	for i := range entries {
		entries[i].URL = server.URL + "/" + entries[i].ID + ".tar.gz"
		entries[i].PermittedRedirectHosts = []string{strings.TrimPrefix(server.URL, "http://")}
	}
	return server, entries
}

func TestManagerKeepsVersionInstallationsAndLeasesIndependent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture runtime uses a POSIX executable probe")
	}
	server, entries := createMultiVersionRuntimeFixture(t)
	defer server.Close()
	previous := StaticCatalog
	StaticCatalog = append(StaticCatalog, entries...)
	t.Cleanup(func() { StaticCatalog = previous })
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager.SetDownloadOptions(DownloadOptions{HTTPClient: server.Client()})
	for _, entry := range entries {
		if _, err := manager.InstallRuntime(t.Context(), entry.ID); err != nil {
			t.Fatalf("install %s: %v", entry.ID, err)
		}
	}
	lease, err := manager.AcquireRuntimeLease(entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := manager.RemoveManagedRuntime(entries[0].ID); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("leased version removal error = %v", err)
	}
	if err := manager.RemoveManagedRuntime(entries[1].ID); err != nil {
		t.Fatalf("unleased version removal: %v", err)
	}
	if _, err := manager.AcquireRuntimeLease(entries[0].ID); err != nil {
		t.Fatalf("first version lost after removing second: %v", err)
	}
}

func TestManagerInstallLifecycleAndActivation(t *testing.T) {
	scriptContent := "#!/bin/sh\necho 'mock-runtime v1.0.0'\n"
	if runtime.GOOS == "windows" {
		scriptContent = "@echo mock-runtime v1.0.0\r\n"
	}

	execName := "bin/mock"
	if runtime.GOOS == "windows" {
		execName = "mock.cmd"
	}

	archiveBytes := createTarGzFixture(t, map[string]string{
		"mock-1.0.0/" + execName: scriptContent,
		"mock-1.0.0/README.txt":  "documentation",
	}, nil)

	hasher := sha256.New()
	hasher.Write(archiveBytes)
	expectedDigest := hex.EncodeToString(hasher.Sum(nil))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archiveBytes)
	}))
	defer server.Close()

	parsed, _ := url.Parse(server.URL)
	catalogID := fmt.Sprintf("mock-1.0.0-%s-%s", runtime.GOOS, runtime.GOARCH)

	mockEntry := CatalogEntry{
		ID:                     catalogID,
		Product:                "mock",
		Version:                "1.0.0",
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		URL:                    server.URL + "/mock.tar.gz",
		PermittedRedirectHosts: []string{parsed.Host},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     10 * 1024 * 1024,
		MaxExtractedBytes:      10 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         expectedDigest,
		RelativeExecutable:     execName,
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `mock-runtime v1\.0\.0`,
		VerifiedDate:           "2026-09-13",
	}

	// Register in StaticCatalog for the test
	previous := StaticCatalog
	StaticCatalog = append(StaticCatalog, mockEntry)
	t.Cleanup(func() { StaticCatalog = previous })

	storageDir := t.TempDir()
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDownloadOptions(DownloadOptions{HTTPClient: server.Client()})

	receipt, err := mgr.InstallRuntime(context.Background(), catalogID)
	if err != nil {
		t.Fatalf("InstallRuntime failed: %v", err)
	}

	if receipt.CatalogID != catalogID || receipt.Version != "1.0.0" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}

	// Verify status in ListRuntimeCatalog
	statuses := mgr.ListRuntimeCatalog()
	var found *RuntimeStatus
	for i := range statuses {
		if statuses[i].CatalogEntry.ID == catalogID {
			found = &statuses[i]
			break
		}
	}
	if found == nil || !found.Installed || found.DiskSizeBytes <= 0 {
		t.Fatalf("expected installed runtime status, got: %+v", found)
	}

	// Re-installing should be a no-op that returns existing receipt
	reReceipt, err := mgr.InstallRuntime(context.Background(), catalogID)
	if err != nil {
		t.Fatalf("re-install failed: %v", err)
	}
	if reReceipt.CatalogID != catalogID {
		t.Fatalf("unexpected re-receipt: %+v", reReceipt)
	}

	// Test leases and in-use removal rejection
	lease, err := mgr.AcquireRuntimeLease(catalogID)
	if err != nil {
		t.Fatalf("AcquireRuntimeLease failed: %v", err)
	}

	if lease.CatalogID() != catalogID {
		t.Fatalf("unexpected lease catalog ID: %s", lease.CatalogID())
	}
	if !strings.HasSuffix(lease.Executable(), filepath.FromSlash(execName)) {
		t.Fatalf("unexpected lease executable: %s", lease.Executable())
	}

	// Removal must be rejected while lease is active
	if err := mgr.RemoveManagedRuntime(catalogID); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("expected in-use removal rejection, got: %v", err)
	}

	// Simulate a publisher replacing an asset at the same version.
	entry, err := LookupCatalog(catalogID)
	if err != nil {
		t.Fatal(err)
	}
	archiveBytes = createTarGzFixture(t, map[string]string{
		"mock-1.0.0/" + execName: scriptContent,
		"mock-1.0.0/README.txt":  "replacement documentation",
	}, nil)
	digest := sha256.Sum256(archiveBytes)
	entry.ExpectedSHA256 = hex.EncodeToString(digest[:])
	if _, err := mgr.InstallRuntime(context.Background(), catalogID); err == nil {
		t.Fatal("replacement allowed while leased")
	}
	lease.Release()
	// A newly verified archive replaces the obsolete receipt without changing project selections.
	replacement, err := mgr.InstallRuntime(context.Background(), catalogID)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.SHA256 != entry.ExpectedSHA256 {
		t.Fatal("replacement receipt still references the old asset")
	}
	newLease, err := mgr.AcquireRuntimeLease(catalogID)
	if err != nil {
		t.Fatal(err)
	}
	newLease.Release()

	// Removal should now succeed
	if err := mgr.RemoveManagedRuntime(catalogID); err != nil {
		t.Fatalf("RemoveManagedRuntime failed after lease release: %v", err)
	}

	// Lease acquisition on removed runtime should fail
	if _, err := mgr.AcquireRuntimeLease(catalogID); err == nil || !strings.Contains(err.Error(), "runtime_missing") {
		t.Fatalf("expected runtime_missing error, got: %v", err)
	}
}

func TestRemoveRuntimeRejectsUnknownPath(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager(filepath.Join(root, "runtimes"))
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RemoveManagedRuntime("../outside"); err == nil {
		t.Fatal("unknown runtime path accepted")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

func TestManagerProbeFailureAbortsInstallation(t *testing.T) {
	scriptContent := "#!/bin/sh\necho 'unrelated wrong version'\n"
	if runtime.GOOS == "windows" {
		scriptContent = "@echo unrelated wrong version\r\n"
	}

	execName := "bin/probe_fail"
	if runtime.GOOS == "windows" {
		execName = "probe_fail.cmd"
	}

	archiveBytes := createTarGzFixture(t, map[string]string{
		"fail-1.0.0/" + execName: scriptContent,
	}, nil)

	hasher := sha256.New()
	hasher.Write(archiveBytes)
	expectedDigest := hex.EncodeToString(hasher.Sum(nil))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archiveBytes)
	}))
	defer server.Close()

	parsed, _ := url.Parse(server.URL)
	catalogID := fmt.Sprintf("probe-fail-1.0.0-%s-%s", runtime.GOOS, runtime.GOARCH)

	mockEntry := CatalogEntry{
		ID:                     catalogID,
		Product:                "mockfail",
		Version:                "1.0.0",
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		URL:                    server.URL + "/fail.tar.gz",
		PermittedRedirectHosts: []string{parsed.Host},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     10 * 1024 * 1024,
		MaxExtractedBytes:      10 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         expectedDigest,
		RelativeExecutable:     execName,
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `expected-probe-match`,
		VerifiedDate:           "2026-09-13",
	}

	StaticCatalog = append(StaticCatalog, mockEntry)

	storageDir := t.TempDir()
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDownloadOptions(DownloadOptions{HTTPClient: server.Client()})

	_, err = mgr.InstallRuntime(context.Background(), catalogID)
	if err == nil || !strings.Contains(err.Error(), "version validation failed") {
		t.Fatalf("expected version validation failure, got: %v", err)
	}

	// Verify nothing is activated in destination
	destDir := filepath.Join(storageDir, catalogID)
	if _, statErr := os.Stat(destDir); !os.IsNotExist(statErr) {
		t.Fatalf("failed install must not leave activated directory: %s", destDir)
	}
}

func TestConcurrentSameIDInstalls(t *testing.T) {
	scriptContent := "#!/bin/sh\necho 'concur v2.0.0'\n"
	if runtime.GOOS == "windows" {
		scriptContent = "@echo concur v2.0.0\r\n"
	}

	execName := "bin/concur"
	if runtime.GOOS == "windows" {
		execName = "concur.cmd"
	}

	archiveBytes := createTarGzFixture(t, map[string]string{
		"concur-2.0.0/" + execName: scriptContent,
	}, nil)

	hasher := sha256.New()
	hasher.Write(archiveBytes)
	expectedDigest := hex.EncodeToString(hasher.Sum(nil))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond) // Add slight latency to test concurrency
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archiveBytes)
	}))
	defer server.Close()

	parsed, _ := url.Parse(server.URL)
	catalogID := fmt.Sprintf("concur-2.0.0-%s-%s", runtime.GOOS, runtime.GOARCH)

	mockEntry := CatalogEntry{
		ID:                     catalogID,
		Product:                "concur",
		Version:                "2.0.0",
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		URL:                    server.URL + "/concur.tar.gz",
		PermittedRedirectHosts: []string{parsed.Host},
		Format:                 "tar.gz",
		StripComponents:        1,
		MaxCompressedBytes:     10 * 1024 * 1024,
		MaxExtractedBytes:      10 * 1024 * 1024,
		MaxFileCount:           50,
		ExpectedSHA256:         expectedDigest,
		RelativeExecutable:     execName,
		ProbeArgv:              []string{"--version"},
		ExpectedVersionPattern: `concur v2\.0\.0`,
		VerifiedDate:           "2026-09-13",
	}

	StaticCatalog = append(StaticCatalog, mockEntry)

	storageDir := t.TempDir()
	mgr, err := NewManager(storageDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDownloadOptions(DownloadOptions{HTTPClient: server.Client()})

	var wg sync.WaitGroup
	errs := make(chan error, 5)

	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := mgr.InstallRuntime(context.Background(), catalogID)
			if err != nil {
				errs <- err
			}
		}()
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("concurrent install error: %v", err)
	}
}
