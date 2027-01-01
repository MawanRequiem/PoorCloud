package tunnel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
)

// PinnedCloudflaredVersion defines the exact reviewed release of cloudflared.
const PinnedCloudflaredVersion = "2024.8.3"

// Serialize activation with connector reservation; downloads and probes never
// hold this lock. A reservation protects the selected executable until reaped.
var connectorActivation sync.RWMutex

type CloudflaredAsset struct {
	Version string
	URL     string
	SHA256  string
	MaxSize int64
}

// SHA-256 provenance: https://github.com/cloudflare/cloudflared/releases/tag/2024.8.3
// Compared with the publisher's release body on 2026-09-14.
var pinnedAssets = map[string]CloudflaredAsset{
	"linux/amd64": {
		Version: PinnedCloudflaredVersion,
		URL:     "https://github.com/cloudflare/cloudflared/releases/download/2024.8.3/cloudflared-linux-amd64",
		SHA256:  "a0a4c5ea9df1aab96e3dfc41e63d9ee93afff03cc1690cde89f228aa8891f4ea",
		MaxSize: 85 * 1024 * 1024,
	},
	"linux/arm64": {
		Version: PinnedCloudflaredVersion,
		URL:     "https://github.com/cloudflare/cloudflared/releases/download/2024.8.3/cloudflared-linux-arm64",
		SHA256:  "d9f70fe26a2e050f22ff9532912a9745c4eac268abb9ad10967fe899773b7475",
		MaxSize: 85 * 1024 * 1024,
	},
	"windows/amd64": {
		Version: PinnedCloudflaredVersion,
		URL:     "https://github.com/cloudflare/cloudflared/releases/download/2024.8.3/cloudflared-windows-amd64.exe",
		SHA256:  "38cf822681f0afe89ed6d4b7ee5b2e7fd44880337fcb0d8dd3a1cd9dd8bd83aa",
		MaxSize: 85 * 1024 * 1024,
	},
}

func getPinnedAsset() (CloudflaredAsset, error) {
	key := fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH)
	asset, ok := pinnedAssets[key]
	if !ok {
		return CloudflaredAsset{}, fmt.Errorf("no reviewed cloudflared asset for %s", key)
	}
	return asset, nil
}

func isAllowedRedirectHost(host string, allowLocal bool) bool {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if allowLocal && (host == "127.0.0.1" || host == "localhost") {
		return true
	}
	allowed := []string{
		"github.com",
		"objects.githubusercontent.com",
		"github-releases.githubusercontent.com",
		"raw.githubusercontent.com",
		"release-assets.githubusercontent.com",
	}
	for _, a := range allowed {
		if host == a {
			return true
		}
	}
	return false
}

func validateConnectorDownloadURL(target *url.URL, allowLocal bool) error {
	if target.User != nil || target.Fragment != "" || !isAllowedRedirectHost(target.Host, allowLocal) {
		return fmt.Errorf("download destination has credentials, a fragment, or a disallowed host")
	}
	local := allowLocal && (target.Hostname() == "127.0.0.1" || target.Hostname() == "localhost")
	if target.Scheme != "https" && !(local && target.Scheme == "http") {
		return fmt.Errorf("connector downloads require HTTPS")
	}
	if !local && target.Port() != "" && target.Port() != "443" {
		return fmt.Errorf("connector downloads require the HTTPS default port")
	}
	return nil
}

func appBinDir() (string, error) {
	storageDir, err := core.GetStorageDir()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(storageDir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(bin, 0700); err != nil {
			return "", err
		}
	}
	return bin, nil
}

// InstallCloudflared performs verified connector installation per R06-INST:
// reviewed exact version, digest check, staged download, byte ceiling,
// redirect allowlist, atomic activation, live tunnel protection, and version probe.
func InstallCloudflared(ctx context.Context, onProgress func(percent int)) (string, error) {
	asset, err := getPinnedAsset()
	if err != nil {
		return "", err
	}
	return installCloudflaredAsset(ctx, asset, nil, false, onProgress)
}

func installCloudflaredAsset(ctx context.Context, asset CloudflaredAsset, httpClient *http.Client, allowLocal bool, onProgress func(percent int)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	// Never overwrite/remove a binary used by a live tunnel (R06-INST).
	if hasActiveTunnel() {
		return "", fmt.Errorf("cannot install or update cloudflared while a tunnel is actively running")
	}

	// Copy injected transports while retaining production redirect policy.
	client := &http.Client{}
	if httpClient != nil {
		*client = *httpClient
	}
	client.Timeout = 10 * time.Minute
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("stopped after 3 redirects")
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		return validateConnectorDownloadURL(req.URL, allowLocal)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	if err := validateConnectorDownloadURL(req.URL, allowLocal); err != nil {
		return "", err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download cloudflared: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download cloudflared: HTTP %d", resp.StatusCode)
	}

	maxSize := asset.MaxSize
	if maxSize <= 0 {
		maxSize = 100 * 1024 * 1024
	}
	if resp.ContentLength > maxSize {
		return "", fmt.Errorf("download too large: content length %d exceeds maximum %d", resp.ContentLength, maxSize)
	}

	binDir, err := appBinDir()
	if err != nil {
		return "", err
	}

	// Staged download to temporary file in destination directory
	tmpFile, err := os.CreateTemp(binDir, ".cloudflared-stage-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create stage file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	var downloaded int64
	buf := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			_ = tmpFile.Close()
			return "", err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxSize {
				_ = tmpFile.Close()
				return "", fmt.Errorf("download exceeded maximum allowed size of %d bytes", maxSize)
			}
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				_ = tmpFile.Close()
				return "", werr
			}
			hasher.Write(buf[:n])
			if onProgress != nil && resp.ContentLength > 0 {
				pct := int(downloaded * 100 / resp.ContentLength)
				if pct > 100 {
					pct = 100
				}
				onProgress(pct)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = tmpFile.Close()
			return "", readErr
		}
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}

	// Digest check before execution (R06-INST)
	actualDigest := hex.EncodeToString(hasher.Sum(nil))
	if len(asset.SHA256) != sha256.Size*2 || !strings.EqualFold(actualDigest, asset.SHA256) {
		return "", fmt.Errorf("sha256 digest mismatch: expected %s, got %s", asset.SHA256, actualDigest)
	}

	// Check again right before atomic activation: never overwrite a binary used by a live tunnel
	if hasActiveTunnel() {
		return "", fmt.Errorf("cannot install or update cloudflared while a tunnel is actively running")
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0700); err != nil {
			return "", fmt.Errorf("chmod binary: %w", err)
		}
	}

	// Verify the staged executable before touching either installed path.
	// Bound retained output even when an otherwise valid binary misbehaves.
	probeCtx, probeCancel := context.WithTimeout(ctx, 5*time.Second)
	defer probeCancel()
	probePath := tmpPath
	if runtime.GOOS == "windows" {
		probePath += ".exe"
		if err := os.Rename(tmpPath, probePath); err != nil {
			return "", err
		}
		tmpPath = probePath
	}
	if err := probeConnectorVersion(probeCtx, probePath, asset.Version); err != nil {
		return "", err
	}
	connectorActivation.Lock()
	defer connectorActivation.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if hasActiveTunnel() {
		return "", fmt.Errorf("cannot install or update cloudflared while a tunnel is actively running")
	}

	exeName := "cloudflared"
	versionedName := fmt.Sprintf("cloudflared-%s", asset.Version)
	if runtime.GOOS == "windows" {
		exeName += ".exe"
		versionedName += ".exe"
	}
	versionedDest := filepath.Join(binDir, versionedName)
	activeDest := filepath.Join(binDir, exeName)

	// Atomic versioned activation: stage -> versioned binary
	if err := os.Rename(tmpPath, versionedDest); err != nil {
		return "", fmt.Errorf("failed activating versioned binary: %w", err)
	}
	tmpPath = "" // staged file successfully moved

	// Copy to active name cloudflared / cloudflared.exe
	if err := copyExecutableFile(versionedDest, activeDest); err != nil {
		return "", fmt.Errorf("failed activating cloudflared binary: %w", err)
	}

	return activeDest, nil
}

type connectorProbeOutput struct{ bytes.Buffer }

func (b *connectorProbeOutput) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 64*1024 - b.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.Buffer.Write(p)
	}
	return n, nil
}

func cloudflaredProbeMatchesVersion(output, expected string) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return false
	}
	fields := strings.Fields(strings.TrimSpace(output))
	for i, field := range fields {
		if strings.EqualFold(field, "version") && i+1 < len(fields) {
			return strings.TrimPrefix(fields[i+1], "v") == strings.TrimPrefix(expected, "v")
		}
	}
	return false
}

func connectorEnvironment() []string {
	env := []string{}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "TMP", "TEMP"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func probeConnectorVersion(ctx context.Context, path, expected string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = connectorEnvironment()
	cmd.WaitDelay = time.Second
	var output connectorProbeOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("connector version probe failed: %w", err)
	}
	if !cloudflaredProbeMatchesVersion(output.String(), expected) {
		return fmt.Errorf("unsupported connector version; select reviewed cloudflared %s in Settings", expected)
	}
	return nil
}

func copyExecutableFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".active-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	mode := os.FileMode(0755)
	if runtime.GOOS != "windows" {
		mode = 0700
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpName, dst); err != nil {
		// Never delete a working executable to make a failed replacement work.
		return err
	}
	tmpName = ""
	return nil
}
