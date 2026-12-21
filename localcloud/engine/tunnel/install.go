package tunnel

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// ponytail: same shape as process.DownloadBunPortable — stdlib http, temp
// file, atomic-ish move into the app bin dir.

const cloudflaredMaxSize = 200 * 1024 * 1024 // generous cap (~70MB actual)

func cloudflaredAssetName() (string, error) {
	switch runtime.GOOS {
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "cloudflared-linux-amd64", nil
		case "arm64":
			return "cloudflared-linux-arm64", nil
		}
	case "windows":
		if runtime.GOARCH == "amd64" {
			return "cloudflared-windows-amd64.exe", nil
		}
	}
	return "", fmt.Errorf("no cloudflared asset for %s/%s", runtime.GOOS, runtime.GOARCH)
}

func appBinDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "localcloud", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		return "", err
	}
	return bin, nil
}

// InstallCloudflared downloads the official binary into the app bin folder,
// which findCloudflared already checks. Returns the installed path.
func InstallCloudflared(ctx context.Context, onProgress func(percent int)) (string, error) {
	asset, err := cloudflaredAssetName()
	if err != nil {
		return "", err
	}
	url := "https://github.com/cloudflare/cloudflared/releases/latest/download/" + asset

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download cloudflared: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download cloudflared: HTTP %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "cloudflared-*.dl")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	var downloaded int64
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-ctx.Done():
			tmpFile.Close()
			return "", ctx.Err()
		default:
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				tmpFile.Close()
				return "", werr
			}
			downloaded += int64(n)
			if downloaded > cloudflaredMaxSize {
				tmpFile.Close()
				return "", fmt.Errorf("download too large")
			}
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
			tmpFile.Close()
			return "", readErr
		}
	}
	tmpFile.Close()

	binDir, err := appBinDir()
	if err != nil {
		return "", err
	}
	name := "cloudflared"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dest := filepath.Join(binDir, name)
	if err := os.Rename(tmpPath, dest); err != nil {
		// Cross-device fallback: copy.
		src, e1 := os.Open(tmpPath)
		if e1 != nil {
			return "", e1
		}
		defer src.Close()
		dst, e2 := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
		if e2 != nil {
			return "", e2
		}
		if _, e3 := io.Copy(dst, src); e3 != nil {
			dst.Close()
			return "", e3
		}
		dst.Close()
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dest, 0755); err != nil {
			return "", err
		}
	}
	fmt.Printf("[Tunnel] cloudflared installed at %s\n", dest)
	return dest, nil
}
