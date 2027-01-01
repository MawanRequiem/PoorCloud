package process

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const artifactCacheName = ".localcloud-cache.json"
const maxArtifactCacheBytes = 16 << 20

type artifactCache struct {
	Name string         `json:"name"`
	Data StaticArtifact `json:"artifact"`
}

func readArtifactCache(storage *os.Root) (artifactCache, error) {
	file, _, err := openArtifactRegular(storage, artifactCacheName)
	if err != nil {
		return artifactCache{}, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxArtifactCacheBytes+1))
	if err != nil {
		return artifactCache{}, err
	}
	var cache artifactCache
	if len(body) > maxArtifactCacheBytes || json.Unmarshal(body, &cache) != nil || !validArtifactDirectoryName(cache.Name) {
		return artifactCache{}, fmt.Errorf("invalid static artifact cache")
	}
	return cache, nil
}

// CacheStaticArtifact keeps the staged directory after the process closes. Only
// the latest successful build in this service's store is retained.
func CacheStaticArtifact(artifact *StaticArtifact) error {
	if artifact == nil || artifact.origin == nil {
		return fmt.Errorf("artifact is not owned")
	}
	origin := artifact.origin
	origin.mu.Lock()
	defer origin.mu.Unlock()
	if origin.disposed || !sameArtifactMetadata(*artifact, origin.metadata) {
		return fmt.Errorf("artifact is no longer staged")
	}
	artifactPins.Lock()
	defer artifactPins.Unlock()
	previous, _ := readArtifactCache(origin.storage)
	data := origin.metadata
	data.Root = ""
	body, err := json.Marshal(artifactCache{Name: origin.name, Data: data})
	if err != nil {
		return err
	}
	if len(body) > maxArtifactCacheBytes {
		return fmt.Errorf("static artifact metadata exceeds cache limit")
	}
	id, err := randomArtifactName()
	if err != nil {
		return err
	}
	name := ".cache-" + id
	file, err := origin.storage.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer origin.storage.Remove(name)
	if _, err := file.Write(body); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := origin.storage.Rename(name, artifactCacheName); err != nil {
		return err
	}
	origin.cached = true
	if previous.Name != "" && previous.Name != origin.name && removableArtifact(origin.storage, previous.Name) {
		_ = origin.storage.RemoveAll(previous.Name)
	}
	return nil
}

// RestoreStaticArtifact accepts only the exact manifest digest in the saved
// build record. It rechecks every listed file without copying the directory.
func RestoreStaticArtifact(directory, expectedID string) (*StaticArtifact, error) {
	storage, err := openArtifactDirectory(directory)
	if err != nil {
		return nil, err
	}
	artifactPins.Lock()
	cache, err := readArtifactCache(storage)
	if err != nil {
		artifactPins.Unlock()
		storage.Close()
		return nil, err
	}
	artifactPins.refs[cache.Name]++
	artifactPins.Unlock()
	origin := &artifactOrigin{storage: storage, name: cache.Name, cached: true}
	root, err := openArtifactChild(storage, cache.Name)
	if err != nil {
		_ = origin.disposeStaged()
		return nil, err
	}
	origin.root = root
	metadata := cache.Data
	metadata.Root = filepath.Join(directory, cache.Name)
	if err := verifyCachedArtifact(root, metadata, expectedID); err != nil {
		_ = origin.disposeStaged()
		return nil, err
	}
	origin.metadata = metadata
	result := cloneArtifact(metadata)
	result.origin = origin
	return &result, nil
}

// RemoveStaticArtifactCache drops the restart reference, not live leases.
func RemoveStaticArtifactCache(directory string) error {
	storage, err := openArtifactDirectory(directory)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer storage.Close()
	artifactPins.Lock()
	defer artifactPins.Unlock()
	cache, err := readArtifactCache(storage)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := storage.Remove(artifactCacheName); err != nil {
		return err
	}
	if removableArtifact(storage, cache.Name) {
		return storage.RemoveAll(cache.Name)
	}
	return nil
}

func verifyCachedArtifact(root *os.Root, metadata StaticArtifact, expectedID string) error {
	if expectedID == "" || metadata.ID != expectedID || len(metadata.Files) == 0 || len(metadata.Files) > DefaultArtifactMaxFiles {
		return fmt.Errorf("static cache does not match the saved build")
	}
	digest := sha256.New()
	seen := make(map[string]bool, len(metadata.Files))
	var total int64
	previous := ""
	for _, entry := range metadata.Files {
		folded := strings.ToLower(entry.Path)
		if entry.Path <= previous || seen[folded] || isPrivateArtifactPath(entry.Path) || entry.Size < 0 || entry.Size > DefaultArtifactMaxFileSize || total+entry.Size > DefaultArtifactMaxBytes {
			return fmt.Errorf("invalid cached static file manifest")
		}
		seen[folded] = true
		previous = entry.Path
		file, info, err := openArtifactFile(root, entry.Path)
		if err != nil {
			return err
		}
		if info.Size() != entry.Size {
			file.Close()
			return fmt.Errorf("cached static file size changed")
		}
		hash := sha256.New()
		written, err := io.Copy(hash, io.LimitReader(file, entry.Size+1))
		closeErr := file.Close()
		if err != nil || closeErr != nil || written != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
			return fmt.Errorf("cached static file verification failed")
		}
		total += written
		fmt.Fprintf(digest, "%s\x00%d\x00%s\n", entry.Path, entry.Size, entry.SHA256)
	}
	if total != metadata.TotalSize || hex.EncodeToString(digest.Sum(nil)) != expectedID {
		return fmt.Errorf("cached static artifact digest changed")
	}
	return nil
}
