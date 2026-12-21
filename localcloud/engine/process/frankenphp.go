package process

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"localcloud/engine/core"
)

// FrankenPHPRequest describes an owned classic-mode run. Preparation never
// reads a repository Caddyfile or installs dependencies.
type FrankenPHPRequest struct {
	Executable   string
	ServiceRoot  string
	DocumentRoot string
	EntryPoint   string
	StorageRoot  string
	Port         int
	Laravel      bool
}

// PreparedFrankenPHP owns only its freshly created private run directory.
// The caller must retain its runtime lease until the resulting child exits.
type PreparedFrankenPHP struct {
	ConfigPath  string
	RunDir      string
	Executable  string
	cleanupOnce sync.Once
}

func (p *PreparedFrankenPHP) Cleanup() {
	p.cleanupOnce.Do(func() { _ = os.RemoveAll(p.RunDir) })
}

// PrepareFrankenPHP validates paths and asks the exact selected binary to
// validate the generated configuration before a serving process is started.
func PrepareFrankenPHP(ctx context.Context, req FrankenPHPRequest) (*PreparedFrankenPHP, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return nil, fmt.Errorf("FrankenPHP hosted mode is verified only for Linux amd64; this platform is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := core.ValidatePort(req.Port); err != nil {
		return nil, err
	}
	root, err := validatePHPDocumentRoot(ctx, req)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(req.Executable) || !filepath.IsAbs(req.StorageRoot) {
		return nil, fmt.Errorf("FrankenPHP executable and private storage must be engine-resolved absolute paths")
	}
	if err := os.MkdirAll(req.StorageRoot, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(req.StorageRoot, "frankenphp-run-")
	if err != nil {
		return nil, err
	}
	p := &PreparedFrankenPHP{RunDir: dir, ConfigPath: filepath.Join(dir, "Caddyfile"), Executable: req.Executable}
	success := false
	defer func() {
		if !success {
			p.Cleanup()
		}
	}()
	config, err := frankenPHPConfig(root, req.Port)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(p.ConfigPath, []byte(config), 0600); err != nil {
		return nil, err
	}
	version, err := frankenPHPProbe(ctx, p, "version")
	if err != nil {
		return nil, fmt.Errorf("FrankenPHP version probe: %w", err)
	}
	// Expand this deliberately only after validating directives against the
	// replacement release. A different system binary is not silently accepted.
	if !strings.HasPrefix(version, "FrankenPHP v1.12.7 PHP 8.5.11 Caddy v2.11.7 ") &&
		!strings.HasPrefix(version, "FrankenPHP v1.12.7 PHP 8.5.10 Caddy v2.11.4 ") {
		return nil, fmt.Errorf("unsupported FrankenPHP binary; select verified 1.12.7 (PHP 8.5.11, Caddy 2.11.7)")
	}
	if err := checkPHPRequirements(ctx, p, req); err != nil {
		return nil, err
	}
	if _, err := frankenPHPProbe(ctx, p, "validate", "--config", p.ConfigPath, "--adapter", "caddyfile"); err != nil {
		return nil, fmt.Errorf("generated FrankenPHP configuration failed validation: %w", err)
	}
	success = true
	return p, nil
}

func validatePHPDocumentRoot(ctx context.Context, req FrankenPHPRequest) (string, error) {
	if !filepath.IsAbs(req.ServiceRoot) || req.DocumentRoot == "" || !filepath.IsLocal(req.DocumentRoot) || req.EntryPoint == "" || !filepath.IsLocal(req.EntryPoint) {
		return "", fmt.Errorf("PHP requires an explicit document root and entry point inside the authorized service root")
	}
	if req.EntryPoint != "index.php" {
		return "", fmt.Errorf("classic PHP hosting currently requires an explicit index.php entry point")
	}
	root := filepath.Join(req.ServiceRoot, req.DocumentRoot)
	// Reject links on every component between the selected service and its
	// public root, even if a link happens to point inside the tree today.
	current := req.ServiceRoot
	for _, part := range append([]string{""}, strings.Split(filepath.Clean(req.DocumentRoot), string(filepath.Separator))...) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("PHP document root must contain only real directories")
		}
	}
	count := 0
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		if count > 40000 {
			return fmt.Errorf("PHP public tree exceeds 40000 entries")
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || len(strings.Split(rel, string(filepath.Separator))) > 64 {
			return fmt.Errorf("PHP public tree exceeds maximum path depth")
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("PHP public symlinks are unsupported; remove the public storage link or prepare a regular public directory")
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("PHP public tree contains a special file")
		}
		return nil
	}); err != nil {
		return "", err
	}
	entry := filepath.Join(root, req.EntryPoint)
	if info, err := os.Stat(entry); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("PHP public entry point is missing")
	}
	if req.Laravel {
		if filepath.Clean(req.DocumentRoot) != "public" || req.EntryPoint != "index.php" {
			return "", fmt.Errorf("Laravel requires public/index.php")
		}
		if info, err := os.Stat(filepath.Join(req.ServiceRoot, "vendor", "autoload.php")); err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("Laravel dependencies missing: prepare vendor/autoload.php with a compatible PHP CLI and Composer before hosting")
		}
		if _, err := os.Lstat(filepath.Join(req.ServiceRoot, "bootstrap", "cache", "config.php")); !os.IsNotExist(err) {
			return "", fmt.Errorf("Laravel config cache can override hosted debug settings; explicitly remove or rebuild it before hosting")
		}
	}
	return root, nil
}

func frankenPHPConfig(root string, port int) (string, error) {
	// Caddy placeholders and control characters are rejected, not interpolated.
	for _, c := range root {
		if c < 32 || c == 127 || c == '{' || c == '}' {
			return "", fmt.Errorf("PHP public path contains unsupported control characters or placeholders")
		}
	}
	quoted := strconv.Quote(filepath.ToSlash(root))
	return fmt.Sprintf(`{
	admin off
	auto_https off
	persist_config off
	frankenphp {
		num_threads 2
		max_threads 2
		max_wait_time 5s
		php_ini {
			display_errors Off
			display_startup_errors Off
			expose_php Off
			log_errors On
			error_log /dev/stderr
		}
	}
}
http://%s {
	bind 127.0.0.1
	root * %s
	@private path_regexp private (?i)(^|/)(\.[^/]*|vendor|app|bootstrap|config|database|resources|routes|storage|tests)(/|$)|\.(bak|backup|old|orig|save|sql|sqlite|ini|log|ya?ml|toml|lock)$|(^|/)(composer\.(json|lock)|artisan|Caddyfile)$
	respond @private 404
	php_server
}
`, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), quoted), nil
}

// boundedProbeWriter consumes output without retaining unbounded diagnostics.
type boundedProbeWriter struct{ data []byte }

func (w *boundedProbeWriter) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 64*1024 - len(w.data); remaining > 0 {
		w.data = append(w.data, p[:min(remaining, len(p))]...)
	}
	return n, nil
}

func frankenPHPProbe(ctx context.Context, p *PreparedFrankenPHP, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, p.Executable, args...)
	cmd.Dir = p.RunDir
	cmd.WaitDelay = time.Second
	// Only OS necessities reach preflight; no application/provider environment.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.RunDir, "XDG_CONFIG_HOME=" + p.RunDir, "XDG_DATA_HOME=" + p.RunDir, "PHP_INI_SCAN_DIR=" + p.RunDir, "PHPRC=" + p.RunDir}
	var output boundedProbeWriter
	cmd.Stdout, cmd.Stderr = &output, io.Discard
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return string(output.data), nil
}
