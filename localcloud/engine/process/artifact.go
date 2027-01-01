package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	DefaultArtifactMaxFiles    = 10_000
	DefaultArtifactMaxBytes    = 100 * 1024 * 1024
	DefaultArtifactMaxFileSize = 25 * 1024 * 1024
	maxArtifactEntries         = 40_000
	maxArtifactDepth           = 64
)

const (
	artifactReceiptName = ".localcloud-artifact"
)

type ArtifactLimits struct {
	MaxFiles    int
	MaxBytes    int64
	MaxFileSize int64
}

func (l ArtifactLimits) withDefaults() ArtifactLimits {
	if l.MaxFiles <= 0 || l.MaxFiles > DefaultArtifactMaxFiles {
		l.MaxFiles = DefaultArtifactMaxFiles
	}
	if l.MaxBytes <= 0 || l.MaxBytes > DefaultArtifactMaxBytes {
		l.MaxBytes = DefaultArtifactMaxBytes
	}
	if l.MaxFileSize <= 0 || l.MaxFileSize > DefaultArtifactMaxFileSize {
		l.MaxFileSize = DefaultArtifactMaxFileSize
	}
	return l
}

type ArtifactFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Metadata is returned by value. The unexported origin proves that the staged
// directory and its manifest came from the validated staging operation.
type StaticArtifact struct {
	ID        string         `json:"id"`
	Root      string         `json:"root"`
	Files     []ArtifactFile `json:"files"`
	TotalSize int64          `json:"totalSize"`
	CreatedAt time.Time      `json:"createdAt"`
	origin    *artifactOrigin
}

func StageStaticArtifact(sourceRoot, outputDir, artifactBase string, limits ArtifactLimits) (*StaticArtifact, error) {
	return StageStaticArtifactContext(context.Background(), sourceRoot, outputDir, artifactBase, limits)
}

func StageStaticArtifactContext(ctx context.Context, sourceRoot, outputDir, artifactBase string, limits ArtifactLimits) (*StaticArtifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(sourceRoot) == "" || strings.TrimSpace(outputDir) == "" {
		return nil, fmt.Errorf("frontend root and static output directory are required")
	}
	limits = limits.withDefaults()
	sourceAbs, err := filepath.Abs(sourceRoot)
	if err != nil {
		return nil, err
	}
	outputAbs, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(sourceAbs, outputAbs)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("static output must be an explicit directory inside frontend root")
	}
	source, err := openArtifactDirectory(sourceAbs)
	if err != nil {
		return nil, fmt.Errorf("open frontend root: %w", err)
	}
	defer source.Close()
	output, err := openArtifactRelativeDirectory(source, relative)
	if err != nil {
		return nil, fmt.Errorf("open static output: %w", err)
	}
	defer output.Close()
	if strings.TrimSpace(artifactBase) == "" {
		return nil, fmt.Errorf("artifact storage directory is required")
	}
	// Storage belongs to the application, never to the project or build command.
	if inside, _ := pathWithin(sourceAbs, artifactBase); inside {
		return nil, fmt.Errorf("artifact storage must be outside the frontend root")
	}
	if err := os.MkdirAll(artifactBase, 0700); err != nil {
		return nil, err
	}
	storage, err := openArtifactDirectory(artifactBase)
	if err != nil {
		return nil, err
	}
	randomName, err := randomArtifactName()
	if err != nil {
		storage.Close()
		return nil, err
	}
	name := ".artifact-" + randomName
	if err := storage.Mkdir(name, 0700); err != nil {
		storage.Close()
		return nil, err
	}
	staged, err := storage.OpenRoot(name)
	if err != nil {
		storage.RemoveAll(name)
		storage.Close()
		return nil, err
	}
	artifactPins.Lock()
	if err := writeArtifactReceipt(staged); err != nil {
		artifactPins.Unlock()
		staged.Close()
		storage.RemoveAll(name)
		storage.Close()
		return nil, err
	}
	artifactPins.refs[name]++
	artifactPins.Unlock()
	origin := &artifactOrigin{storage: storage, root: staged, name: name}
	success := false
	defer func() {
		if !success {
			_ = origin.disposeStaged()
		}
	}()
	files := make([]ArtifactFile, 0)
	var total int64
	entries := 0
	seen := map[string]bool{}
	var walk func(*os.Root, string, int) error
	walk = func(directory *os.Root, prefix string, depth int) error {
		if depth > maxArtifactDepth {
			return fmt.Errorf("static output exceeds maximum directory depth")
		}
		listing, err := directory.Open(".")
		if err != nil {
			return err
		}
		defer listing.Close()
		for {
			batch, readErr := listing.ReadDir(128)
			if readErr != nil && readErr != io.EOF {
				return readErr
			}
			for _, entry := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				entries++
				if entries > maxArtifactEntries {
					return fmt.Errorf("static output exceeds maximum directory entries")
				}
				name := entry.Name()
				rel := prefix + name
				if err := validateArtifactRelativePath(rel); err != nil {
					return err
				}
				caseKey := strings.ToLower(rel)
				if seen[caseKey] {
					return fmt.Errorf("duplicate static output path: %s", rel)
				}
				seen[caseKey] = true
				if isPrivateArtifactPath(rel) {
					continue
				}
				info, err := directory.Lstat(name)
				if err != nil {
					return err
				}
				if info.IsDir() {
					child, err := openArtifactChild(directory, name)
					if err != nil {
						return err
					}
					err = walk(child, rel+"/", depth+1)
					child.Close()
					if err != nil {
						return err
					}
					continue
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("unsupported file type in static output: %s", rel)
				}
				if len(files) >= limits.MaxFiles {
					return fmt.Errorf("static output exceeds maximum file count")
				}
				input, before, err := openArtifactRegular(directory, name)
				if err != nil {
					return err
				}
				budget := min(limits.MaxFileSize, limits.MaxBytes-total)
				if before.Size() > budget {
					input.Close()
					return fmt.Errorf("static output exceeds byte limit: %s", rel)
				}
				artifactCopyStartBarrier(rel)
				if err := staged.MkdirAll(filepath.Dir(filepath.FromSlash(rel)), 0700); err != nil {
					input.Close()
					return err
				}
				destination, err := staged.OpenFile(filepath.FromSlash(rel), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					input.Close()
					return err
				}
				hash := sha256.New()
				written, copyErr := io.Copy(io.MultiWriter(destination, hash), io.LimitReader(&artifactContextReader{ctx: ctx, reader: input}, budget+1))
				after, statErr := input.Stat()
				closeInErr := input.Close()
				closeOutErr := destination.Close()
				if copyErr != nil {
					return copyErr
				}
				if statErr != nil {
					return statErr
				}
				if closeInErr != nil {
					return closeInErr
				}
				if closeOutErr != nil {
					return closeOutErr
				}
				if written > budget {
					return fmt.Errorf("static output exceeds byte limit: %s", rel)
				}
				if before.Size() != written || after.Size() != written || !before.ModTime().Equal(after.ModTime()) {
					return fmt.Errorf("static file changed while staging: %s", rel)
				}
				total += written
				files = append(files, ArtifactFile{Path: rel, Size: written, SHA256: hex.EncodeToString(hash.Sum(nil))})
			}
			if readErr == io.EOF {
				break
			}
		}
		return nil
	}
	if err := walk(output, "", 0); err != nil {
		return nil, fmt.Errorf("stage static output: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("static output contains no publishable files")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	hash := sha256.New()
	for _, f := range files {
		fmt.Fprintf(hash, "%s\x00%d\x00%s\n", f.Path, f.Size, f.SHA256)
	}
	origin.metadata = StaticArtifact{ID: hex.EncodeToString(hash.Sum(nil)), Root: filepath.Join(artifactBase, name), Files: files, TotalSize: total, CreatedAt: time.Now().UTC()}
	result := cloneArtifact(origin.metadata)
	result.origin = origin
	success = true
	return &result, nil
}

type artifactContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *artifactContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// A successful command is necessary but not sufficient: cancellation is also
// checked during staging. Logs are drained and forwarded as bounded events.
func BuildAndStageStaticArtifact(ctx context.Context, build CommandConfig, sourceRoot, outputDir, artifactBase string, limits ArtifactLimits, onEvent func(string, interface{})) (*StaticArtifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if onEvent == nil {
		onEvent = func(string, interface{}) {}
	}
	if build.TimeoutSeconds == 0 {
		build.TimeoutSeconds = 600
	}
	running, err := StartCommand(ctx, build, onEvent)
	if err != nil {
		return nil, err
	}
	logsDone := make(chan struct{})
	go func() {
		defer close(logsDone)
		for line := range running.LogChan {
			onEvent("build-log", map[string]interface{}{"line": line})
		}
	}()
	code := WaitCommand(running)
	<-logsDone
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("frontend build exited with code %d", code)
	}
	return StageStaticArtifactContext(ctx, sourceRoot, outputDir, artifactBase, limits)
}

func cloneArtifact(a StaticArtifact) StaticArtifact {
	a.Files = append([]ArtifactFile(nil), a.Files...)
	a.origin = nil
	return a
}
func pathWithin(root, candidate string) (bool, error) {
	a, e := filepath.Abs(root)
	if e != nil {
		return false, e
	}
	b, e := filepath.Abs(candidate)
	if e != nil {
		return false, e
	}
	rel, e := filepath.Rel(a, b)
	return e == nil && (rel == "." || filepath.IsLocal(rel)), e
}
func validateArtifactRelativePath(path string) error {
	if path == "" || strings.ContainsAny(path, "\\:\x00\r\n") {
		return fmt.Errorf("invalid static output path %q", path)
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, " .") != part || isReservedArtifactComponent(part) {
			return fmt.Errorf("invalid static output path %q", path)
		}
	}
	return nil
}

func isReservedArtifactComponent(component string) bool {
	base, _, _ := strings.Cut(strings.ToLower(component), ".")
	switch base {
	case "con", "prn", "aux", "nul":
		return true
	}
	for number := 1; number <= 9; number++ {
		if base == fmt.Sprintf("com%d", number) || base == fmt.Sprintf("lpt%d", number) {
			return true
		}
	}
	return false
}

func isPrivateArtifactPath(path string) bool {
	for _, part := range strings.Split(path, "/") {
		lower := strings.ToLower(part)
		switch {
		case strings.HasPrefix(lower, "."):
			return true
		case lower == "node_modules" || lower == "bower_components" || lower == "vendor" || lower == ".cache":
			return true
		case lower == "id_rsa" || lower == "id_ed25519" || lower == "id_ecdsa" || lower == "id_dsa":
			return true
		case lower == "package.json" || lower == "package-lock.json" || lower == "vercel.json" || lower == "credentials" || lower == "secrets":
			return true
		}
		for _, suffix := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".map"} {
			if strings.HasSuffix(lower, suffix) {
				return true
			}
		}
	}
	return false
}
