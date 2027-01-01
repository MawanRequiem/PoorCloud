package runtimes

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type deferredLink struct {
	linkPath   string
	linkTarget string
}

// ExtractArchive extracts an archive into targetDir enforcing byte ceilings, entry limits,
// path traversal guards, minimal permissions, and strict internal symlink validation.
func ExtractArchive(ctx context.Context, entry *CatalogEntry, archivePath, targetDir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if entry == nil {
		return fmt.Errorf("catalog entry is required")
	}

	cleanTargetDir, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("resolve target directory: %w", err)
	}

	if err := os.MkdirAll(cleanTargetDir, 0700); err != nil {
		return fmt.Errorf("create target directory: %w", err)
	}

	switch entry.Format {
	case "binary":
		return extractRawBinary(ctx, entry, archivePath, cleanTargetDir)
	case "tar.gz":
		return extractTarGz(ctx, entry, archivePath, cleanTargetDir)
	case "zip":
		return extractZip(ctx, entry, archivePath, cleanTargetDir)
	default:
		return fmt.Errorf("unsupported archive format %q", entry.Format)
	}
}

func extractRawBinary(ctx context.Context, entry *CatalogEntry, archivePath, targetDir string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	destPath := filepath.Join(targetDir, filepath.FromSlash(entry.RelativeExecutable))
	if err := os.MkdirAll(filepath.Dir(destPath), 0700); err != nil {
		return fmt.Errorf("create binary directory: %w", err)
	}

	src, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open binary archive: %w", err)
	}
	defer src.Close()

	dest, err := os.OpenFile(destPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create target binary %s: %w", destPath, err)
	}
	defer dest.Close()

	buf := make([]byte, 32*1024)
	written, err := io.CopyBuffer(dest, io.LimitReader(src, entry.MaxExtractedBytes+1), buf)
	if err != nil {
		return fmt.Errorf("copy binary: %w", err)
	}
	if written > entry.MaxExtractedBytes {
		return fmt.Errorf("binary exceeds maximum extracted size of %d bytes", entry.MaxExtractedBytes)
	}

	if err := dest.Sync(); err != nil {
		return fmt.Errorf("sync binary: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := dest.Chmod(0700); err != nil {
			return fmt.Errorf("set binary permissions: %w", err)
		}
	}
	return nil
}

func extractTarGz(ctx context.Context, entry *CatalogEntry, archivePath, targetDir string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open tar.gz: %w", err)
	}
	defer file.Close()

	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("create gzip reader: %w", err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)
	deadline := time.Now().Add(60 * time.Second)

	var totalExtracted int64
	var fileCount int
	var deferredLinks []deferredLink
	seen := make(map[string]struct{})

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("extraction timed out after 60 seconds")
		}

		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}

		fileCount++
		if fileCount > entry.MaxFileCount {
			return fmt.Errorf("archive file count exceeded maximum of %d entries", entry.MaxFileCount)
		}

		relPath, err := processArchiveRelPath(header.Name, entry.StripComponents, seen)
		if err != nil {
			return err
		}
		if relPath == "" { // Stripped archive root.
			if header.Typeflag != tar.TypeDir {
				return fmt.Errorf("invalid stripped archive entry %q", header.Name)
			}
			continue
		}

		fullPath, err := validateAndResolveTargetPath(targetDir, relPath)
		if err != nil {
			return err
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(fullPath, 0700); err != nil {
				return fmt.Errorf("create directory %s: %w", relPath, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(fullPath), 0700); err != nil {
				return fmt.Errorf("create parent directory for %s: %w", relPath, err)
			}
			written, err := writeExtractedFile(tarReader, fullPath, header.Mode, entry.MaxExtractedBytes-totalExtracted)
			if err != nil {
				return fmt.Errorf("write %s: %w", relPath, err)
			}
			totalExtracted += written
			if totalExtracted > entry.MaxExtractedBytes {
				return fmt.Errorf("archive total extracted bytes exceeded maximum of %d bytes", entry.MaxExtractedBytes)
			}
		case tar.TypeSymlink:
			deferredLinks = append(deferredLinks, deferredLink{
				linkPath:   fullPath,
				linkTarget: header.Linkname,
			})
		default:
			// Reject hardlinks, devices, fifos, sockets
			return fmt.Errorf("unsupported entry type %v in %q", header.Typeflag, header.Name)
		}
	}

	return resolveDeferredLinks(targetDir, deferredLinks)
}

func extractionBudget(entry *CatalogEntry) time.Duration {
	if entry.OS == "windows" && entry.Product == "go" {
		return 6 * time.Minute
	}
	return time.Minute
}

func extractZip(ctx context.Context, entry *CatalogEntry, archivePath, targetDir string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer reader.Close()

	budget := extractionBudget(entry)
	deadline := time.Now().Add(budget)
	var totalExtracted int64
	var fileCount int
	var deferredLinks []deferredLink
	seen := make(map[string]struct{})

	for _, file := range reader.File {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("extraction timed out after %s", budget)
		}

		fileCount++
		if fileCount > entry.MaxFileCount {
			return fmt.Errorf("archive file count exceeded maximum of %d entries", entry.MaxFileCount)
		}

		relPath, err := processArchiveRelPath(file.Name, entry.StripComponents, seen)
		if err != nil {
			return err
		}
		if relPath == "" {
			if !file.FileInfo().IsDir() {
				return fmt.Errorf("invalid stripped archive entry %q", file.Name)
			}
			continue
		}

		fullPath, err := validateAndResolveTargetPath(targetDir, relPath)
		if err != nil {
			return err
		}

		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(fullPath, 0700); err != nil {
				return fmt.Errorf("create directory %s: %w", relPath, err)
			}
			continue
		}

		// Handle symlink mode in zip
		if file.Mode()&os.ModeSymlink != 0 {
			target, err := readZipSymlinkTarget(file)
			if err != nil {
				return err
			}
			deferredLinks = append(deferredLinks, deferredLink{
				linkPath:   fullPath,
				linkTarget: target,
			})
			continue
		}

		if err := os.MkdirAll(filepath.Dir(fullPath), 0700); err != nil {
			return fmt.Errorf("create parent directory for %s: %w", relPath, err)
		}

		rc, err := file.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %s: %w", relPath, err)
		}
		written, err := writeExtractedFile(rc, fullPath, int64(file.Mode()), entry.MaxExtractedBytes-totalExtracted)
		rc.Close()
		if err != nil {
			return fmt.Errorf("write %s: %w", relPath, err)
		}

		totalExtracted += written
		if totalExtracted > entry.MaxExtractedBytes {
			return fmt.Errorf("archive total extracted bytes exceeded maximum of %d bytes", entry.MaxExtractedBytes)
		}
	}

	return resolveDeferredLinks(targetDir, deferredLinks)
}

func readZipSymlinkTarget(file *zip.File) (string, error) {
	rc, err := file.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	bytes, err := io.ReadAll(io.LimitReader(rc, 4096))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(bytes)), nil
}

func processArchiveRelPath(rawName string, stripComponents int, seen map[string]struct{}) (string, error) {
	if strings.HasPrefix(rawName, "/") || strings.ContainsAny(rawName, "\\:\x00") || stripComponents < 0 {
		return "", fmt.Errorf("invalid archive path %q", rawName)
	}
	parts := strings.Split(strings.TrimSuffix(rawName, "/"), "/")
	for _, p := range parts {
		if p == ".." || p == "." || p == "" || !filepath.IsLocal(p) || runtime.GOOS == "windows" && strings.TrimRight(p, " .") != p {
			return "", fmt.Errorf("illegal relative path segment in %q", rawName)
		}
	}
	if len(parts) <= stripComponents {
		return "", nil
	}
	rel := strings.Join(parts[stripComponents:], "/")
	key := rel
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	if _, exists := seen[key]; exists {
		return "", fmt.Errorf("duplicate archive destination %q", rel)
	}
	seen[key] = struct{}{}
	return rel, nil
}

func validateAndResolveTargetPath(targetDir, relPath string) (string, error) {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "\\") {
		return "", fmt.Errorf("invalid archive path %q", relPath)
	}
	if strings.Contains(relPath, ":") {
		return "", fmt.Errorf("path %q contains invalid drive/stream delimiter", relPath)
	}

	parts := strings.Split(relPath, "/")
	if len(parts) > 32 {
		return "", fmt.Errorf("path depth of %d exceeds limit of 32 levels", len(parts))
	}
	for _, p := range parts {
		if p == ".." || p == "." || p == "" {
			return "", fmt.Errorf("illegal relative path segment in %q", relPath)
		}
	}

	cleanTargetDir := filepath.Clean(targetDir)
	resolved := filepath.Clean(filepath.Join(cleanTargetDir, filepath.FromSlash(relPath)))
	expectedPrefix := cleanTargetDir + string(filepath.Separator)
	if !strings.HasPrefix(resolved, expectedPrefix) && resolved != cleanTargetDir {
		return "", fmt.Errorf("archive entry %q escapes target directory", relPath)
	}

	return resolved, nil
}

func writeExtractedFile(r io.Reader, fullPath string, mode int64, remainingBudget int64) (int64, error) {
	if remainingBudget <= 0 {
		return 0, fmt.Errorf("extracted bytes budget exhausted")
	}

	dest, err := os.OpenFile(fullPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	defer dest.Close()

	buf := make([]byte, 32*1024)
	written, err := io.CopyBuffer(dest, io.LimitReader(r, remainingBudget+1), buf)
	if err != nil {
		return written, err
	}
	if written > remainingBudget {
		return written, fmt.Errorf("file exceeded remaining extraction budget")
	}

	if err := dest.Sync(); err != nil {
		return written, err
	}

	// Minimal safe permissions: mask out setuid/setgid
	cleanPerm := os.FileMode(mode & 0777)
	if cleanPerm&0111 != 0 {
		cleanPerm = 0700
	} else {
		cleanPerm = 0600
	}
	if runtime.GOOS != "windows" {
		if err := dest.Chmod(cleanPerm); err != nil {
			return written, err
		}
	}

	return written, nil
}

func resolveDeferredLinks(targetDir string, links []deferredLink) error {
	if len(links) == 0 {
		return nil
	}
	root, err := os.OpenRoot(targetDir)
	if err != nil {
		return err
	}
	defer root.Close()
	cleanTargetDir := filepath.Clean(targetDir)
	expectedPrefix := cleanTargetDir + string(filepath.Separator)

	// Some archives omit directories containing only symlinks. Create the
	// parents before installing any links so mkdir cannot follow those links.
	for _, link := range links {
		if err := os.MkdirAll(filepath.Dir(link.linkPath), 0700); err != nil {
			return fmt.Errorf("create symlink parent: %w", err)
		}
	}
	for _, link := range links {
		// Reject absolute symlinks
		if strings.HasPrefix(link.linkTarget, "/") || strings.ContainsAny(link.linkTarget, "\\:\x00") {
			return fmt.Errorf("symlink %q targets absolute path %q", link.linkPath, link.linkTarget)
		}

		// Resolve destination path relative to the symlink's directory
		linkDir := filepath.Dir(link.linkPath)
		resolvedTarget := filepath.Clean(filepath.Join(linkDir, filepath.FromSlash(link.linkTarget)))

		// Verify target is contained inside targetDir
		if !strings.HasPrefix(resolvedTarget, expectedPrefix) && resolvedTarget != cleanTargetDir {
			return fmt.Errorf("symlink %q targets path %q which escapes extract directory", link.linkPath, link.linkTarget)
		}

		// Preserve the original components; cleaning a path before following
		// symlinks can change its meaning and hide an escape through '..'.
		relDir, err := filepath.Rel(cleanTargetDir, linkDir)
		if err != nil {
			return err
		}
		target := filepath.FromSlash(link.linkTarget)
		if _, err := root.Stat(relDir + string(filepath.Separator) + target); err != nil {
			return fmt.Errorf("symlink %q has an inaccessible or escaping target: %w", link.linkPath, err)
		}
		relLink, err := filepath.Rel(cleanTargetDir, link.linkPath)
		if err != nil {
			return err
		}
		if err := root.Symlink(target, relLink); err != nil {
			// On Windows without Developer Mode / SeCreateSymbolicLinkPrivilege, report error
			return fmt.Errorf("create symlink %s -> %s: %w", link.linkPath, link.linkTarget, err)
		}
	}
	return nil
}
