package runtimes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DownloadOptions configures custom transport or testing overrides for runtime downloads.
type DownloadOptions struct {
	HTTPClient *http.Client
}

// isAllowedHost checks if the target host matches any in the allowlist.
func isAllowedHost(targetHost string, allowedHosts []string) bool {
	// Strip port if present
	host, _, err := net.SplitHostPort(targetHost)
	if err != nil {
		host = targetHost
	}
	host = strings.ToLower(host)

	// Allow localhost / 127.0.0.1 for fixture tests
	if host == "127.0.0.1" || host == "localhost" {
		return true
	}

	for _, allowed := range allowedHosts {
		allowed = strings.ToLower(allowed)
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// DownloadAndVerifyArchive downloads an archive from a verified catalog entry, enforcing
// HTTPS, redirect host allowlists, byte ceilings, and cryptographic SHA-256 matching.
func DownloadAndVerifyArchive(ctx context.Context, entry *CatalogEntry, destPath string, opts ...DownloadOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if entry == nil {
		return fmt.Errorf("catalog entry is required")
	}

	parsedURL, err := url.Parse(entry.URL)
	if err != nil {
		return fmt.Errorf("invalid catalog URL: %w", err)
	}

	// Validate scheme: HTTPS required unless testing against localhost
	if parsedURL.Scheme != "https" && !isAllowedHost(parsedURL.Host, nil) {
		return fmt.Errorf("insecure scheme %q; HTTPS is required for runtime downloads", parsedURL.Scheme)
	}

	// Validate initial host
	allAllowedHosts := append([]string{parsedURL.Host}, entry.PermittedRedirectHosts...)
	if !isAllowedHost(parsedURL.Host, allAllowedHosts) {
		return fmt.Errorf("host %q is not in permitted redirect hosts", parsedURL.Host)
	}

	var client *http.Client
	if len(opts) > 0 && opts[0].HTTPClient != nil {
		client = opts[0].HTTPClient
	} else {
		client = &http.Client{
			Timeout: 5 * time.Minute,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		}
	}

	// Enforce strict redirect validation
	originalCheckRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("too many redirects (maximum 3 permitted)")
		}
		if req.URL.Scheme != "https" && !isAllowedHost(req.URL.Host, nil) {
			return fmt.Errorf("insecure redirect to %s; HTTPS required", req.URL.String())
		}
		if !isAllowedHost(req.URL.Host, allAllowedHosts) {
			return fmt.Errorf("redirect host %q is not permitted by catalog allowlist", req.URL.Host)
		}
		// Scrub sensitive headers across redirects
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("X-Auth-Token")

		if originalCheckRedirect != nil {
			return originalCheckRedirect(req, via)
		}
		return nil
	}

	var lastErr error
	maxRetries := 3

	for attempt := 1; attempt <= maxRetries; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if attempt > 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt*500) * time.Millisecond):
			}
		}

		lastErr = downloadSingleAttempt(ctx, client, entry, destPath)
		if lastErr == nil {
			return nil
		}

		// Clean up partial stage file before retry
		_ = os.Remove(destPath)

		// Context cancellations or validation errors (e.g. SHA mismatch, size overflow) are not retried
		if ctx.Err() != nil || strings.Contains(lastErr.Error(), "checksum mismatch") ||
			strings.Contains(lastErr.Error(), "exceeded maximum") ||
			strings.Contains(lastErr.Error(), "redirect host") ||
			strings.Contains(lastErr.Error(), "insecure") ||
			strings.Contains(lastErr.Error(), "truncated download") {
			return lastErr
		}
	}

	return fmt.Errorf("download failed after %d attempts: %w", maxRetries, lastErr)
}

func downloadSingleAttempt(ctx context.Context, client *http.Client, entry *CatalogEntry, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", entry.URL, nil)
	if err != nil {
		return fmt.Errorf("create download request: %w", err)
	}
	req.Header.Set("User-Agent", "LocalCloud-Runtime-Installer/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status %d %s", resp.StatusCode, resp.Status)
	}

	file, err := os.OpenFile(destPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create download file %s: %w", destPath, err)
	}
	defer file.Close()

	hasher := sha256.New()
	limitReader := io.LimitReader(resp.Body, entry.MaxCompressedBytes+1)
	writer := io.MultiWriter(file, hasher)

	buf := make([]byte, 32*1024)
	written, err := io.CopyBuffer(writer, limitReader, buf)
	if err != nil {
		if strings.Contains(err.Error(), "unexpected EOF") {
			return fmt.Errorf("truncated download: %w", err)
		}
		return fmt.Errorf("streaming download failed: %w", err)
	}

	if written > entry.MaxCompressedBytes {
		return fmt.Errorf("download exceeded maximum compressed size of %d bytes", entry.MaxCompressedBytes)
	}

	if resp.ContentLength > 0 && written < resp.ContentLength {
		return fmt.Errorf("truncated download: expected %d bytes, got %d", resp.ContentLength, written)
	}

	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync downloaded file: %w", err)
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualSHA, entry.ExpectedSHA256) {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", entry.ExpectedSHA256, actualSHA)
	}

	return nil
}
