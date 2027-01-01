package process

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type artifactReceiptData struct {
	Owner   string `json:"owner"`
	Version int    `json:"version"`
	Token   string `json:"token"`
}

var artifactProcessToken struct {
	once  sync.Once
	value string
	err   error
}

func artifactOwnershipToken() (string, error) {
	artifactProcessToken.once.Do(func() {
		value, err := randomArtifactName()
		artifactProcessToken.value = value
		artifactProcessToken.err = err
	})
	return artifactProcessToken.value, artifactProcessToken.err
}

func writeArtifactReceipt(staged *os.Root) error {
	token, err := artifactOwnershipToken()
	if err != nil {
		return err
	}
	contents, err := json.Marshal(artifactReceiptData{Owner: "localcloud", Version: 1, Token: token})
	if err != nil {
		return err
	}
	contents = append(contents, '\n')
	receipt, err := staged.OpenFile(artifactReceiptName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := receipt.Write(contents); err != nil {
		receipt.Close()
		return err
	}
	return receipt.Close()
}

func validArtifactDirectoryName(name string) bool {
	const prefix = ".artifact-"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	value := name[len(prefix):]
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// A stopped store can still have leases. Track open origins across store
// instances, including multiple restores of the same cached directory.
var artifactPins = struct {
	sync.Mutex
	refs map[string]int
}{refs: make(map[string]int)}

func removableArtifact(storage *os.Root, name string) bool {
	if artifactPins.refs[name] != 0 {
		return false
	}
	directory, err := openArtifactChild(storage, name)
	if err != nil {
		return false
	}
	defer directory.Close()
	file, _, err := openArtifactRegular(directory, artifactReceiptName)
	if err != nil {
		return false
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return false
	}
	var receipt artifactReceiptData
	if json.Unmarshal(contents, &receipt) != nil || receipt.Owner != "localcloud" || receipt.Version != 1 || receipt.Token == "" {
		return false
	}
	return true
}

func cleanupAbandonedArtifacts(storage *os.Root) error {
	artifactPins.Lock()
	defer artifactPins.Unlock()
	cached, _ := readArtifactCache(storage)
	listing, err := storage.Open(".")
	if err != nil {
		return err
	}
	defer listing.Close()
	var cleanupErr error
	for {
		batch, readErr := listing.ReadDir(128)
		for _, entry := range batch {
			name := entry.Name()
			if name == cached.Name || !validArtifactDirectoryName(name) || !removableArtifact(storage, name) {
				continue
			}
			if err := storage.RemoveAll(name); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
		if readErr == io.EOF {
			return cleanupErr
		}
		if readErr != nil {
			return errors.Join(cleanupErr, readErr)
		}
	}
}

type artifactOrigin struct {
	mu          sync.Mutex
	storage     *os.Root
	root        *os.Root
	name        string
	metadata    StaticArtifact
	cached      bool
	owner       *StaticArtifactStore
	transferred bool
	disposed    bool
}

func randomArtifactName() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate artifact name: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}

func (origin *artifactOrigin) disposeStaged() error {
	origin.mu.Lock()
	if origin.disposed {
		origin.mu.Unlock()
		return nil
	}
	if origin.transferred || origin.owner != nil {
		origin.mu.Unlock()
		return errors.New("artifact ownership has already transferred")
	}
	return origin.disposeLocked()
}

func (origin *artifactOrigin) disposeOwned() error {
	origin.mu.Lock()
	if origin.disposed {
		origin.mu.Unlock()
		return nil
	}
	return origin.disposeLocked()
}

func (origin *artifactOrigin) disposeLocked() error {
	origin.disposed = true
	storage, root, name := origin.storage, origin.root, origin.name
	origin.storage, origin.root = nil, nil
	origin.mu.Unlock()
	artifactPins.Lock()
	defer artifactPins.Unlock()
	artifactPins.refs[name]--
	if artifactPins.refs[name] > 0 {
		return closeOrigin(storage, root, name, false)
	}
	delete(artifactPins.refs, name)
	remove := true
	if origin.cached {
		cached, err := readArtifactCache(storage)
		remove = os.IsNotExist(err) || (err == nil && cached.Name != name)
	}
	return closeOrigin(storage, root, name, remove)
}

func closeOrigin(storage *os.Root, root *os.Root, name string, remove bool) error {
	var disposeErr error
	if root != nil {
		disposeErr = root.Close()
	}
	if remove && storage != nil {
		disposeErr = errors.Join(disposeErr, storage.RemoveAll(name))
	}
	if storage != nil {
		if err := storage.Close(); err != nil {
			disposeErr = errors.Join(disposeErr, err)
		}
	}
	return disposeErr
}

type artifactSnapshot struct {
	origin  *artifactOrigin
	refs    int
	retired bool
}

type ArtifactLease struct {
	store    *StaticArtifactStore
	snapshot *artifactSnapshot
	release  sync.Once
}

func (lease *ArtifactLease) Metadata() StaticArtifact {
	if lease == nil || lease.snapshot == nil {
		return StaticArtifact{}
	}
	return cloneArtifact(lease.snapshot.origin.metadata)
}

func (lease *ArtifactLease) Open(relativePath string) (*os.File, os.FileInfo, error) {
	if lease == nil || lease.snapshot == nil {
		return nil, nil, errors.New("artifact lease is unavailable")
	}
	file, found := findArtifactFile(lease.snapshot.origin.metadata.Files, relativePath)
	if !found {
		return nil, nil, fmt.Errorf("artifact path is not in manifest: %s", relativePath)
	}
	return openArtifactFile(lease.snapshot.origin.root, file.Path)
}

func (lease *ArtifactLease) Release() {
	if lease == nil {
		return
	}
	lease.release.Do(func() {
		lease.store.releaseSnapshot(lease.snapshot)
	})
}

type StaticArtifactStore struct {
	mu          sync.Mutex
	storage     *os.Root
	storageInfo fs.FileInfo
	current     *artifactSnapshot
	closed      bool
}

func NewStaticArtifactStore(storageDirectory string) (*StaticArtifactStore, error) {
	if strings.TrimSpace(storageDirectory) == "" {
		return nil, errors.New("artifact storage directory is required")
	}
	storage, err := openArtifactDirectory(storageDirectory)
	if err != nil {
		return nil, fmt.Errorf("open artifact storage: %w", err)
	}
	info, err := storage.Stat(".")
	if err != nil {
		storage.Close()
		return nil, fmt.Errorf("inspect artifact storage: %w", err)
	}
	if err := cleanupAbandonedArtifacts(storage); err != nil {
		storage.Close()
		return nil, fmt.Errorf("clean abandoned artifacts: %w", err)
	}
	return &StaticArtifactStore{storage: storage, storageInfo: info}, nil
}

func (store *StaticArtifactStore) sameStorage(storage *os.Root) error {
	if storage == nil {
		return errors.New("artifact origin has no storage root")
	}
	info, err := storage.Stat(".")
	if err != nil {
		return fmt.Errorf("inspect artifact origin storage: %w", err)
	}
	if !os.SameFile(info, store.storageInfo) {
		return errors.New("artifact belongs to a different store")
	}
	return nil
}

func (store *StaticArtifactStore) Activate(artifact *StaticArtifact) error {
	if artifact == nil || artifact.origin == nil {
		return errors.New("artifact was not created by the staging operation")
	}
	origin := artifact.origin
	if err := store.sameStorage(origin.storage); err != nil {
		return err
	}

	origin.mu.Lock()
	if origin.disposed || origin.storage == nil || origin.root == nil {
		origin.mu.Unlock()
		return errors.New("artifact origin is no longer available")
	}
	if !sameArtifactMetadata(*artifact, origin.metadata) {
		origin.mu.Unlock()
		return errors.New("artifact metadata does not match its owned origin")
	}
	if origin.owner != nil {
		if origin.owner != store {
			origin.mu.Unlock()
			return errors.New("artifact belongs to a different store")
		}
		store.mu.Lock()
		current := store.current
		store.mu.Unlock()
		origin.mu.Unlock()
		if current != nil && current.origin == origin {
			return nil
		}
		return errors.New("artifact ownership was already transferred")
	}

	store.mu.Lock()
	if store.closed {
		store.mu.Unlock()
		origin.mu.Unlock()
		return errors.New("artifact store is closed")
	}
	if current := store.current; current != nil && !origin.cached && artifactDeduplicate(current.origin.metadata, origin.metadata) {
		store.mu.Unlock()
		origin.mu.Unlock()
		return origin.disposeStaged()
	}
	previous := store.current
	origin.owner = store
	origin.transferred = true
	store.current = &artifactSnapshot{origin: origin}
	store.mu.Unlock()
	origin.mu.Unlock()

	if previous != nil {
		store.retireSnapshot(previous)
	}
	return nil
}

func artifactDeduplicate(current, candidate StaticArtifact) bool {
	if current.ID != candidate.ID || current.TotalSize != candidate.TotalSize || len(current.Files) != len(candidate.Files) {
		return false
	}
	for index := range current.Files {
		if current.Files[index] != candidate.Files[index] {
			return false
		}
	}
	return true
}

func (store *StaticArtifactStore) Current() (*StaticArtifact, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed {
		return nil, errors.New("artifact store is closed")
	}
	if store.current == nil {
		return nil, nil
	}
	metadata := cloneArtifact(store.current.origin.metadata)
	return &metadata, nil
}

func (store *StaticArtifactStore) Discard(artifact *StaticArtifact) error {
	if artifact == nil || artifact.origin == nil {
		return errors.New("artifact was not created by the staging operation")
	}
	origin := artifact.origin
	origin.mu.Lock()
	disposed := origin.disposed
	origin.mu.Unlock()
	if disposed {
		return nil
	}
	if err := store.sameStorage(origin.storage); err != nil {
		return err
	}
	origin.mu.Lock()
	if origin.owner != nil || origin.disposed {
		origin.mu.Unlock()
		if origin.disposed {
			return nil
		}
		return errors.New("artifact ownership has already transferred")
	}
	origin.mu.Unlock()

	store.mu.Lock()
	closed := store.closed
	store.mu.Unlock()
	if closed {
		return errors.New("artifact store is closed")
	}
	return origin.disposeStaged()
}

func (store *StaticArtifactStore) Close() error {
	store.mu.Lock()
	if store.closed {
		store.mu.Unlock()
		return nil
	}
	store.closed = true
	current := store.current
	store.current = nil
	var retire bool
	if current != nil {
		current.retired = true
		retire = current.refs == 0
	}
	storage := store.storage
	store.storage = nil
	store.mu.Unlock()

	var closeErr error
	if current != nil && retire {
		closeErr = errors.Join(closeErr, current.origin.disposeOwned())
	}
	if storage != nil {
		closeErr = errors.Join(closeErr, storage.Close())
	}
	return closeErr
}

func (store *StaticArtifactStore) acquireSnapshot(artifactID string) (*artifactSnapshot, error) {
	if strings.TrimSpace(artifactID) == "" {
		return nil, errors.New("artifact ID is required")
	}
	store.mu.Lock()
	if store.closed || store.current == nil {
		store.mu.Unlock()
		return nil, errors.New("artifact store is unavailable")
	}
	if store.current.origin.metadata.ID != artifactID {
		store.mu.Unlock()
		return nil, errors.New("artifact is not active")
	}
	snapshot := store.current
	snapshot.refs++
	store.mu.Unlock()
	return snapshot, nil
}

func (store *StaticArtifactStore) Acquire(artifactID string) (*ArtifactLease, error) {
	snapshot, err := store.acquireSnapshot(artifactID)
	if err != nil {
		return nil, err
	}
	return &ArtifactLease{store: store, snapshot: snapshot}, nil
}

func (store *StaticArtifactStore) acquireCurrentLease() (*ArtifactLease, error) {
	snapshot, err := store.acquireCurrentSnapshot()
	if err != nil {
		return nil, err
	}
	return &ArtifactLease{store: store, snapshot: snapshot}, nil
}

func (store *StaticArtifactStore) acquireCurrentSnapshot() (*artifactSnapshot, error) {
	store.mu.Lock()
	if store.closed || store.current == nil {
		store.mu.Unlock()
		return nil, errors.New("artifact store is unavailable")
	}
	snapshot := store.current
	snapshot.refs++
	store.mu.Unlock()
	return snapshot, nil
}

func (store *StaticArtifactStore) releaseSnapshot(snapshot *artifactSnapshot) {
	if snapshot == nil {
		return
	}
	store.mu.Lock()
	if snapshot.refs <= 0 {
		store.mu.Unlock()
		return
	}
	snapshot.refs--
	dispose := snapshot.retired && snapshot.refs == 0
	store.mu.Unlock()
	if dispose {
		_ = snapshot.origin.disposeOwned()
	}
}

func (store *StaticArtifactStore) retireSnapshot(snapshot *artifactSnapshot) {
	store.mu.Lock()
	if store.current == snapshot {
		store.current = nil
	}
	snapshot.retired = true
	dispose := snapshot.refs == 0
	store.mu.Unlock()
	if dispose {
		_ = snapshot.origin.disposeOwned()
	}
}

func (store *StaticArtifactStore) Handler(spaFallback bool) http.Handler {
	return store.HandlerWithAPIPrefix(spaFallback, "/api")
}

func (store *StaticArtifactStore) HandlerWithAPIPrefix(spaFallback bool, apiPrefix string) http.Handler {
	apiPrefix = normalizeArtifactAPIPrefix(apiPrefix)
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			response.Header().Set("Allow", "GET, HEAD")
			http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		relative, err := artifactRequestPathFromURL(request.URL)
		if err != nil {
			http.NotFound(response, request)
			return
		}
		lease, err := store.acquireCurrentLease()
		if err != nil {
			http.Error(response, "artifact store unavailable", http.StatusServiceUnavailable)
			return
		}
		defer lease.Release()
		metadata := lease.Metadata()
		file, found := findArtifactFile(metadata.Files, relative)
		if !found {
			file, found = findArtifactFile(metadata.Files, directoryIndexCandidate(relative))
		}
		if !found && spaFallback && artifactSPAEligible(request, relative, apiPrefix) {
			file, found = findArtifactFile(metadata.Files, "index.html")
		}
		if !found {
			http.NotFound(response, request)
			return
		}
		content, info, err := lease.Open(file.Path)
		if err != nil {
			http.NotFound(response, request)
			return
		}
		defer content.Close()
		if info.Size() != file.Size {
			http.Error(response, "artifact changed", http.StatusInternalServerError)
			return
		}
		response.Header().Set("ETag", `"`+metadata.ID+`"`)
		response.Header().Set("X-Content-Type-Options", "nosniff")
		response.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(response, request, file.Path, metadata.CreatedAt, content)
	})
}

func sameArtifactMetadata(left, right StaticArtifact) bool {
	if left.ID != right.ID || left.Root != right.Root || left.TotalSize != right.TotalSize || !left.CreatedAt.Equal(right.CreatedAt) || len(left.Files) != len(right.Files) {
		return false
	}
	for index := range left.Files {
		if left.Files[index] != right.Files[index] {
			return false
		}
	}
	return true
}

func findArtifactFile(files []ArtifactFile, path string) (ArtifactFile, bool) {
	for _, file := range files {
		if file.Path == path {
			return file, true
		}
	}
	return ArtifactFile{}, false
}

func artifactRequestPath(requestPath string) (string, error) {
	if strings.ContainsAny(requestPath, "\x00\r\n\\") {
		return "", errors.New("invalid artifact path")
	}
	if !strings.HasPrefix(requestPath, "/") {
		return "", errors.New("artifact path must be absolute")
	}
	path := strings.TrimPrefix(requestPath, "/")
	if path == "" || strings.HasSuffix(path, "/") {
		return path + "index.html", nil
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, " .") != part || strings.Contains(part, ":") {
			return "", errors.New("invalid artifact path component")
		}
	}
	return path, nil
}

func artifactRequestPathFromURL(requestURL *url.URL) (string, error) {
	escapedPath := requestURL.EscapedPath()
	escapedLower := strings.ToLower(escapedPath)
	for _, encoded := range []string{"%2f", "%5c", "%00"} {
		if strings.Contains(escapedLower, encoded) {
			return "", errors.New("encoded separator or NUL in artifact path")
		}
	}
	return artifactRequestPath(requestURL.Path)
}

func directoryIndexCandidate(relativePath string) string {
	if relativePath == "" || strings.HasSuffix(relativePath, "/") {
		return "index.html"
	}
	return relativePath + "/index.html"
}

func normalizeArtifactAPIPrefix(apiPrefix string) string {
	if strings.TrimSpace(apiPrefix) == "" {
		return "/api"
	}
	apiPrefix = strings.TrimSpace(apiPrefix)
	if !strings.HasPrefix(apiPrefix, "/") {
		apiPrefix = "/" + apiPrefix
	}
	return strings.TrimSuffix(apiPrefix, "/")
}

func artifactSPAEligible(request *http.Request, path, apiPrefix string) bool {
	if !wantsHTMLNavigation(request.Header.Get("Accept")) {
		return false
	}
	if path == "api" || strings.HasPrefix(path, "api/") || path == strings.TrimPrefix(apiPrefix, "/") || strings.HasPrefix(path, strings.TrimPrefix(apiPrefix, "/")+"/") {
		return false
	}
	if strings.HasPrefix(path, "assets/") || strings.HasPrefix(path, "static/") || strings.HasPrefix(path, "private/") || isPrivateArtifactPath(path) {
		return false
	}
	_, extension := filepath.Split(path)
	return !strings.Contains(extension, ".")
}

func wantsHTMLNavigation(accept string) bool {
	for _, item := range strings.Split(accept, ",") {
		mediaType, params, err := mime.ParseMediaType(item)
		if err != nil || mediaType != "text/html" {
			continue
		}
		quality := 1.0
		if value, ok := params["q"]; ok {
			quality, err = strconv.ParseFloat(value, 64)
			if err != nil {
				continue
			}
		}
		if quality > 0 {
			return true
		}
	}
	return false
}
