package process

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func phpFixture(t *testing.T) FrankenPHPRequest {
	t.Helper()
	name := "site with spaces"
	if runtime.GOOS != "windows" {
		name += " and \"quotes\""
	}
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(root, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public", "index.php"), []byte("<?php echo 'php-ready';"), 0600); err != nil {
		t.Fatal(err)
	}
	return FrankenPHPRequest{ServiceRoot: root, DocumentRoot: "public", EntryPoint: "index.php", StorageRoot: t.TempDir(), Port: 34567}
}

func TestFrankenPHPDocumentRoot(t *testing.T) {
	for _, scenario := range []string{"valid", "escape", "missing-entry", "symlink", "laravel-dependencies", "laravel-cache", "placeholder"} {
		t.Run(scenario, func(t *testing.T) {
			req := phpFixture(t)
			switch scenario {
			case "escape":
				req.DocumentRoot = "../private"
			case "missing-entry":
				req.EntryPoint = "absent.php"
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(req.ServiceRoot, "public", "storage")); err != nil {
					t.Skip(err)
				}
			case "laravel-dependencies":
				req.Laravel = true
			case "laravel-cache":
				req.Laravel = true
				for _, path := range []string{"vendor/autoload.php", "bootstrap/cache/config.php"} {
					full := filepath.Join(req.ServiceRoot, path)
					if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(full, []byte("<?php"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "placeholder":
				if _, err := frankenPHPConfig("/tmp/{env.SECRET}", 34567); err == nil {
					t.Fatal("placeholder accepted")
				}
				return
			}
			_, err := validatePHPDocumentRoot(context.Background(), req)
			if (err == nil) != (scenario == "valid") {
				t.Fatalf("validation: %v", err)
			}
		})
	}
}

func TestCommandCleanupOnRejectedStart(t *testing.T) {
	for _, scenario := range []string{"invalid", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := CommandConfig{Cleanup: func() { calls++ }}
			if scenario == "canceled" {
				cfg.Executable = "unused"
				cancel()
			}
			if _, err := StartCommand(ctx, cfg, nil); err == nil {
				t.Fatal("expected rejected start")
			}
			if calls != 1 {
				t.Fatalf("cleanup calls: %d", calls)
			}
		})
	}
}

func TestPHPPlatformConstraintRanges(t *testing.T) {
	for _, test := range []struct {
		version, constraint string
		match, invalid      bool
	}{
		{"8.5.11", "^8.2|^8.3|^8.4|^8.5", true, false},
		{"20031129", "*", true, false},
		{"20031129", "* | >=1.0", true, false},
		{"20031129", "* | dev-main", false, true},
		{"8.6.99", "8.2 - 8.6", true, false},
		{"8.7.0", "8.2 - 8.6", false, false},
		{"8.6.1", "8.2 - 8.6.0", false, false},
		{"8.6.0", "8.2 - 8.6.0", true, false},
		{"8.1.99", "8.2 - 8.6", false, false},
		{"8.5.11", "^8.5 ||| ^9.0", false, true},
		{"8.5.11", "^8.5 | dev-main", false, true},
	} {
		t.Run(test.version+"/"+test.constraint, func(t *testing.T) {
			got, err := phpConstraintMatches(test.version, test.constraint)
			if got != test.match || (err != nil) != test.invalid {
				t.Fatalf("matched=%v err=%v", got, err)
			}
		})
	}
}

// Explicit binary path opts into real selected-release acceptance. Ordinary
// unit runs do not download software or use an unreviewed system binary.
func TestSelectedFrankenPHPClassic(t *testing.T) {
	binary := os.Getenv("POORCLOUD_TEST_FRANKENPHP")
	if binary == "" {
		t.Skip("set POORCLOUD_TEST_FRANKENPHP to verified 1.12.7 binary")
	}
	req := phpFixture(t)
	req.Executable = binary
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	req.Port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err := os.WriteFile(filepath.Join(req.ServiceRoot, "public", ".env"), []byte("PRIVATE"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := PrepareFrankenPHP(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cleanup()
	adapted, err := frankenPHPProbe(context.Background(), p, "adapt", "--config", p.ConfigPath, "--adapter", "caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Admin struct {
			Disabled bool `json:"disabled"`
			Config   struct {
				Persist *bool `json:"persist"`
			} `json:"config"`
		} `json:"admin"`
		Apps struct {
			FrankenPHP struct {
				NumThreads  int   `json:"num_threads"`
				MaxThreads  int   `json:"max_threads"`
				MaxWaitTime int64 `json:"max_wait_time"`
			} `json:"frankenphp"`
			HTTP struct {
				Servers map[string]struct {
					Listen         []string `json:"listen"`
					AutomaticHTTPS struct {
						Disable bool `json:"disable"`
					} `json:"automatic_https"`
				} `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte(adapted), &config); err != nil {
		t.Fatal(err)
	}
	if !config.Admin.Disabled || config.Admin.Config.Persist == nil || *config.Admin.Config.Persist {
		t.Fatalf("admin/autosave enabled: %s", adapted)
	}
	if config.Apps.FrankenPHP.NumThreads != 2 || config.Apps.FrankenPHP.MaxThreads != 2 || config.Apps.FrankenPHP.MaxWaitTime != int64(5*time.Second) {
		t.Fatalf("thread bounds: %s", adapted)
	}
	if len(config.Apps.HTTP.Servers) != 1 {
		t.Fatalf("unexpected servers: %s", adapted)
	}
	for _, server := range config.Apps.HTTP.Servers {
		if len(server.Listen) != 1 || server.Listen[0] != listener.Addr().String() || !server.AutomaticHTTPS.Disable {
			t.Fatalf("unexpected listener/TLS: %s", adapted)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run, err := StartCommand(ctx, CommandConfig{Executable: binary, Args: []string{"run", "--config", p.ConfigPath, "--adapter", "caddyfile"}, WorkDir: p.RunDir, Port: req.Port, BindAddress: "127.0.0.1", Cleanup: p.Cleanup}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer StopCommand(run)
	go func() {
		for range run.LogChan {
		}
	}()
	client := &http.Client{Timeout: time.Second}
	base := "http://" + net.JoinHostPort("127.0.0.1", strings.TrimPrefix(listener.Addr().String(), "127.0.0.1:"))
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(base + "/index.php")
		if err == nil {
			data, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(data) != "php-ready" {
				t.Fatalf("PHP response %d %s", resp.StatusCode, data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, path := range []string{"/.env", "/%2eenv", "/vendor/autoload.php", "/config/app.php", "/backup.sql"} {
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Errorf("private path %s: %d", path, resp.StatusCode)
		}
	}
	StopCommand(run)
	if _, err := os.Stat(p.RunDir); !os.IsNotExist(err) {
		t.Fatalf("run configuration remains: %v", err)
	}
}
