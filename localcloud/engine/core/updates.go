package core

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type ReleaseAsset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type ReleaseManifest struct {
	Version string         `json:"version"`
	Assets  []ReleaseAsset `json:"assets"`
}

// ReleasePublicKey is set by the signed release build; never accepted over IPC.
var ReleasePublicKey string
var InstalledVersion = "dev"

const releaseOrigin = "https://github.com/MawanRequiem/PoorCloud/releases/"

type UpdateState struct {
	Installed      string           `json:"installed"`
	Manifest       *ReleaseManifest `json:"manifest,omitempty"`
	PackageManaged bool             `json:"packageManaged"`
}

func releaseHTTP(ctx context.Context, address string, limit int64, writer io.Writer) error {
	client := &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || !(req.URL.Hostname() == "github.com" || strings.HasSuffix(req.URL.Hostname(), ".githubusercontent.com")) {
			return fmt.Errorf("untrusted release redirect")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("release server returned HTTP %d", response.StatusCode)
	}
	size, err := io.Copy(writer, io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if size > limit {
		return fmt.Errorf("release response exceeds size limit")
	}
	return nil
}

func CheckUpdates(ctx context.Context) (UpdateState, error) {
	result := UpdateState{Installed: InstalledVersion, PackageManaged: runtime.GOOS == "linux" && !strings.HasSuffix(os.Getenv("APPIMAGE"), ".AppImage")}
	public, err := hex.DecodeString(ReleasePublicKey)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return result, fmt.Errorf("signed update trust key is unavailable in this build")
	}
	var body, signature strings.Builder
	if err := releaseHTTP(ctx, releaseOrigin+"latest/download/release-manifest.json", 64<<10, &body); err != nil {
		return result, err
	}
	if err := releaseHTTP(ctx, releaseOrigin+"latest/download/release-manifest.sig", ed25519.SignatureSize, &signature); err != nil {
		return result, err
	}
	manifest, err := verifyReleaseManifest(public, []byte(body.String()), []byte(signature.String()))
	if err != nil {
		return result, err
	}
	if !newerRelease(manifest.Version, InstalledVersion) {
		return result, nil
	}
	result.Manifest = &manifest
	return result, nil
}

func DownloadUpdate(ctx context.Context, version, name string) (string, error) {
	state, err := CheckUpdates(ctx)
	if err != nil {
		return "", err
	}
	if state.PackageManaged {
		return "", fmt.Errorf("update through your Linux package manager")
	}
	if state.Manifest == nil || state.Manifest.Version != version {
		return "", fmt.Errorf("release changed; review again")
	}
	for _, asset := range state.Manifest.Assets {
		if asset.Name != name {
			continue
		}
		dir, err := GetStorageDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(dir, "updates", version)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		file, err := os.CreateTemp(dir, ".download-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(file.Name())
		err = releaseHTTP(ctx, releaseOrigin+"download/"+version+"/"+name, asset.Size, file)
		closeErr := file.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		target := filepath.Join(dir, name)
		if err := publishReleaseAsset(file.Name(), target, asset); err != nil {
			return "", err
		}
		return target, nil
	}
	return "", fmt.Errorf("asset not in signed release")
}

// VerifyDownloadedUpdate binds installation to the signed metadata checked before consent.
func VerifyDownloadedUpdate(ctx context.Context, version, name string) (string, ReleaseAsset, error) {
	state, err := CheckUpdates(ctx)
	if err != nil {
		return "", ReleaseAsset{}, err
	}
	return reviewedUpdateFile(state, version, name)
}

func reviewedUpdateFile(state UpdateState, version, name string) (string, ReleaseAsset, error) {
	if state.PackageManaged {
		return "", ReleaseAsset{}, fmt.Errorf("update through your Linux package manager")
	}
	if state.Manifest == nil || state.Manifest.Version != version || !newerRelease(version, state.Installed) {
		return "", ReleaseAsset{}, fmt.Errorf("release changed; review again")
	}
	if runtime.GOOS == "windows" && !strings.HasSuffix(name, "-installer.exe") || runtime.GOOS == "linux" && !strings.HasSuffix(name, ".AppImage") || runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return "", ReleaseAsset{}, fmt.Errorf("select a compatible installer; portable archives must be extracted manually")
	}
	for _, asset := range state.Manifest.Assets {
		if asset.Name != name {
			continue
		}
		dir, err := GetStorageDir()
		if err != nil {
			return "", ReleaseAsset{}, err
		}
		file := filepath.Join(dir, "updates", version, name)
		if err := asset.VerifyFile(file); err != nil {
			return "", ReleaseAsset{}, err
		}
		return file, asset, nil
	}
	return "", ReleaseAsset{}, fmt.Errorf("asset not in signed release")
}

func publishReleaseAsset(staged, target string, asset ReleaseAsset) error {
	if err := asset.VerifyFile(staged); err != nil {
		return err
	}
	if runtime.GOOS == "linux" && strings.HasSuffix(asset.Name, ".AppImage") {
		if err := os.Chmod(staged, 0700); err != nil {
			return err
		}
	}
	return os.Rename(staged, target)
}

var releaseVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
var releaseAssetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func newerRelease(candidate, installed string) bool {
	if !releaseVersion.MatchString(candidate) {
		return false
	}
	if installed == "dev" {
		return true
	}
	if !releaseVersion.MatchString(installed) {
		return false
	}
	a, b := strings.Split(candidate[1:], "."), strings.Split(installed[1:], ".")
	for i := range a {
		x, e := strconv.ParseUint(a[i], 10, 64)
		y, f := strconv.ParseUint(b[i], 10, 64)
		if e != nil || f != nil {
			return false
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func verifyReleaseManifest(public ed25519.PublicKey, body, signature []byte) (ReleaseManifest, error) {
	if len(public) != ed25519.PublicKeySize || len(body) > 64<<10 || !ed25519.Verify(public, body, signature) {
		return ReleaseManifest{}, fmt.Errorf("release metadata signature is invalid")
	}
	var manifest ReleaseManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return ReleaseManifest{}, err
	}
	if err := manifest.Validate(); err != nil {
		return ReleaseManifest{}, err
	}
	return manifest, nil
}

// Validate enforces the metadata contract shared by the signer and updater.
func (manifest ReleaseManifest) Validate() error {
	if !releaseVersion.MatchString(manifest.Version) || len(manifest.Assets) == 0 || len(manifest.Assets) > 16 {
		return fmt.Errorf("invalid release manifest")
	}
	seen := map[string]bool{}
	for _, asset := range manifest.Assets {
		sum, err := hex.DecodeString(asset.SHA256)
		name := strings.ToLower(asset.Name)
		if !releaseAssetName.MatchString(asset.Name) || seen[name] || err != nil || len(sum) != sha256.Size || asset.Size <= 0 || asset.Size > 1<<30 {
			return fmt.Errorf("invalid release asset metadata for %q", asset.Name)
		}
		seen[name] = true
	}
	return nil
}

// VerifyFile checks a local file against trusted release metadata.
func (asset ReleaseAsset) VerifyFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, asset.Size+1))
	if err != nil {
		return err
	}
	if size != asset.Size || hex.EncodeToString(hash.Sum(nil)) != asset.SHA256 {
		return fmt.Errorf("release asset integrity check failed")
	}
	return nil
}
