package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func dockerPrepareFixture(t *testing.T, source string) (ServiceConfig, ProjectConfig) {
	t.Helper()
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	root := t.TempDir()
	path := filepath.Join(root, "compose.yaml")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := ServiceConfig{RootDir: root, Port: 3180, Docker: &DockerServiceConfig{AuthorizedComposePaths: []string{path}, SelectedService: "web", DeclaredContainerPort: 8080}, EnvBindings: map[string]string{"REVIEWED": "reviewed-value"}}
	return cfg, ProjectConfig{AuthorizedRoots: []string{root}, Services: []ServiceConfig{cfg}}
}

func TestDockerPrepareRejectsUnsafeSourcesBeforeCLI(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"include: [outside.yaml]\nservices: {web: {image: local}}", "include"},
		{"services: {web: {image: local, extends: {file: outside.yaml, service: other}}}", "extends"},
		{"services: {web: {image: local, env_file: [outside.env]}}", "env_file"},
		{"services: {web: {image: local, environment: [AMBIENT]}}", "environment"},
		{"services: {web: {image: local, environment: {API: '${PROVIDER_TOKEN}'}}}", "interpolation"},
		{"services: {web: {image: local}, hidden: {image: local, privileged: true}}", "privileged"},
		{"services: {web: {image: local, volumes: ['/var/run/docker.sock:/sock']}}", "volumes"},
		{"services: {web: {image: local, volumes: ['data:/data']}}\nvolumes: {data: {external: true}}", "volumes"},
		{"services: {web: {image: local, volumes: ['data:/data']}}\nvolumes: {data: {driver_opts: {device: /}}}", "volumes"},
		{"services: {web: {image: local, network_mode: host}}", "network_mode"},
		{"services: {web: {image: local, depends_on: [db]}, db: {image: local}}", "depends_on"},
		{"services: {web: {image: local, profiles: [hidden]}}", "profiles"},
		{"services: {web: {image: local, build: {context: 'https://example.test/code'}}}", "build"},
		{"services: {web: {image: local, pull_policy: always}}", "pull_policy"},
		{"services: {web: {image: local}}\nnetworks: {default: {external: true}}", "networks"},
		{"services: {web: &shared {image: local}, hidden: *shared}", "anchor"},
		{"services: {web: {image: local, image: other}}", "duplicate"},
		{"services: {web: {image: !reset local}}", "YAML tag"},
		{"services: {web: {image: local}}\n---\nservices: {web: {image: other}}", "document"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			cfg, project := dockerPrepareFixture(t, tc.source)
			run := dockerRunner(func(context.Context, ...string) ([]byte, error) {
				t.Fatal("unsafe source reached Docker CLI")
				return nil, nil
			})
			_, err := run.prepareService(t.Context(), cfg, project)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDockerPrepareRejectsRemoteOverride(t *testing.T) {
	cfg, project := dockerPrepareFixture(t, "services: {web: {image: local}}")
	t.Setenv("DOCKER_HOST", "ssh://private-host")
	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		t.Fatal("daemon action reached CLI despite remote inherited override")
		return nil, nil
	})
	_, err := run.prepareService(t.Context(), cfg, project)
	if err == nil || !strings.Contains(err.Error(), "DOCKER_HOST") || strings.Contains(err.Error(), "private-host") {
		t.Fatalf("remote inherited Docker override diagnostic: %v", err)
	}
}

func TestDockerPrepareRejectsUnauthorizedPath(t *testing.T) {
	cfg, project := dockerPrepareFixture(t, "services: {web: {image: local}}")
	outside := filepath.Join(t.TempDir(), "compose.yaml")
	if err := os.WriteFile(outside, []byte("services: {web: {image: local}}"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Docker.AuthorizedComposePaths = []string{outside}
	run := dockerRunner(func(context.Context, ...string) ([]byte, error) {
		t.Fatal("unauthorized path reached Docker CLI")
		return nil, nil
	})
	if _, err := run.prepareService(t.Context(), cfg, project); err == nil || !strings.Contains(err.Error(), "authorized") {
		t.Fatalf("unauthorized Compose path: %v", err)
	}
}

func TestDockerPreparePinsSelectedImage(t *testing.T) {
	cfg, project := dockerPrepareFixture(t, `services:
  web:
    image: local:test
    environment:
      CHECK: ${REVIEWED}
      DOLLAR: "$$HOME"
    entrypoint: ["/bin/sh", "-c"]
    command: ["echo hello"]
    ports: ["127.0.0.1:3180:8080/tcp"]
  unused:
    image: another:tag
`)
	// Original source must not reach Compose, even if edited while preparation runs.
	const endpoint = "unix:///var/run/docker.sock"
	id := "sha256:" + strings.Repeat("a", 64)
	var inspected []string
	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte(endpoint), nil
		}
		if args[0] != "--host" || args[1] != endpoint {
			t.Fatalf("wrong daemon arguments: %v", args)
		}
		switch args[2] {
		case "info":
			return []byte("local-daemon"), nil
		case "compose":
			if args[3] == "version" {
				return []byte("2.40.0"), nil
			}
			if err := os.WriteFile(cfg.Docker.AuthorizedComposePaths[0], []byte("include: [outside.yaml]"), 0600); err != nil {
				t.Fatal(err)
			}
			for i, arg := range args {
				if arg == "--env-file" {
					data, err := os.ReadFile(args[i+1])
					if err != nil || len(data) != 0 {
						t.Fatalf("env-file not empty: %v", err)
					}
				}
				if arg != "-f" {
					continue
				}
				if args[i+1] == cfg.Docker.AuthorizedComposePaths[0] {
					t.Fatal("mutable user file sent to Compose")
				}
				data, err := os.ReadFile(args[i+1])
				if err != nil {
					t.Fatal(err)
				}
				var model struct {
					Services map[string]struct{ Environment map[string]string }
				}
				if err := json.Unmarshal(data, &model); err != nil {
					t.Fatal(err)
				}
				if got := model.Services["web"].Environment; got["CHECK"] != "reviewed-value" || got["DOLLAR"] != "$HOME" {
					t.Fatalf("interpolation snapshot: %v", got)
				}
			}
			return []byte(`{"name":"poorcloud-review","services":{"web":{"image":"local:test","command":["echo hello"],"entrypoint":["/bin/sh","-c"],"environment":{"CHECK":"reviewed-value","DOLLAR":"$HOME"},"networks":{"default":null},"ports":[{"mode":"ingress","host_ip":"127.0.0.1","target":8080,"published":"3180","protocol":"tcp"}]},"unused":{"image":"another:tag","networks":{"default":null}}},"networks":{"default":{"name":"poorcloud-review_default"}}}`), nil
		case "image":
			inspected = append(inspected, args[len(args)-1])
			return []byte(`[{"Id":"` + id + `","Config":{"Cmd":["image-default"],"Entrypoint":["/bin/other"]}}]`), nil
		default:
			return nil, errors.New("unexpected Docker command")
		}
	})
	prepared, err := run.prepareService(t.Context(), cfg, project)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inspected, []string{"local:test"}) || prepared.Image != id || prepared.Endpoint != endpoint || prepared.Daemon != "local-daemon" || prepared.Fingerprint == "" {
		t.Fatalf("selected image identity not pinned: %+v, inspect %v", prepared, inspected)
	}
	if !reflect.DeepEqual(prepared.Entrypoint, []string{"/bin/sh", "-c"}) || !reflect.DeepEqual(prepared.Command, []string{"echo hello"}) || prepared.Environment["DOLLAR"] != "$HOME" {
		t.Fatalf("wrong reviewed argv/env: %+v", prepared)
	}
}

func TestDockerPrepareResolvesEffectiveCommand(t *testing.T) {
	for _, tc := range []struct {
		name, overrides             string
		wantCommand, wantEntrypoint []string
	}{
		{"defaults", "", []string{"serve"}, []string{"/bin/entry"}},
		{"command override", `,"command":["other"]`, []string{"other"}, []string{"/bin/entry"}},
		{"entrypoint override", `,"entrypoint":["/bin/new"]`, nil, []string{"/bin/new"}},
		{"empty command", `,"command":[]`, []string{}, []string{"/bin/entry"}},
		{"empty entrypoint", `,"entrypoint":[],"command":["/bin/new"]`, []string{"/bin/new"}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, project := dockerPrepareFixture(t, "services: {web: {image: local}}")
			run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "context" {
					return []byte("unix:///var/run/docker.sock"), nil
				}
				switch args[2] {
				case "info":
					return []byte("local-daemon"), nil
				case "compose":
					if args[3] == "version" {
						return []byte("2.40.0"), nil
					}
					return []byte(`{"services":{"web":{"image":"local"` + tc.overrides + `}}}`), nil
				case "image":
					return []byte(`[{"Id":"sha256:` + strings.Repeat("b", 64) + `","Config":{"Cmd":["serve"],"Entrypoint":["/bin/entry"]}}]`), nil
				default:
					return nil, errors.New("unexpected Docker command")
				}
			})
			prepared, err := run.prepareService(t.Context(), cfg, project)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(prepared.Command, tc.wantCommand) || !reflect.DeepEqual(prepared.Entrypoint, tc.wantEntrypoint) {
				t.Fatalf("effective command %v, entrypoint %v; expected %v, %v", prepared.Command, prepared.Entrypoint, tc.wantCommand, tc.wantEntrypoint)
			}
		})
	}
}

func TestDockerPrepareRejectsSymlinkEscape(t *testing.T) {
	cfg, project := dockerPrepareFixture(t, "services: {web: {image: local}}")
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte("services: {web: {image: local}}"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cfg.RootDir, "link.yaml")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cfg.Docker.AuthorizedComposePaths = []string{link}
	run := dockerRunner(func(context.Context, ...string) ([]byte, error) {
		t.Fatal("symlink escape reached Docker CLI")
		return nil, nil
	})
	if _, err := run.prepareService(t.Context(), cfg, project); err == nil || !strings.Contains(err.Error(), "authorized") {
		t.Fatalf("symlink escape: %v", err)
	}
}

func TestDockerPrepareRejectsUnsafeBindSources(t *testing.T) {
	storage := r04Reset(t)
	for _, tc := range []struct {
		name, source, options, writable string
		setup                           func(*testing.T, string)
	}{
		{name: "escape", source: "../outside"},
		{name: "absolute", source: "/dev/null"},
		{name: "drive", source: `C:\Windows`},
		{name: "daemon pipe", source: `//./pipe/docker_engine`},
		{name: "whole root", source: "."},
		{name: "missing", source: "missing"},
		{name: "auto create", source: "missing", options: `, bind: {create_host_path: true}`},
		{name: "propagation", source: "data", options: `, bind: {propagation: rshared}`},
		{name: "unapproved write", source: "data", options: `, read_only: false`, writable: "other"},
		{name: "hard link descendant", source: "data", setup: func(t *testing.T, root string) {
			if err := os.Link(filepath.Join(root, "original"), filepath.Join(root, "data", "hard-link")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink descendant", source: "data", setup: func(t *testing.T, root string) {
			if err := os.Symlink(filepath.Join(root, "original"), filepath.Join(root, "data", "symbolic-link")); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
		}},
		{name: "socket descendant", source: "data", setup: func(t *testing.T, root string) {
			listener, err := net.Listen("unix", filepath.Join(root, "data", "test.sock"))
			if err != nil {
				t.Skipf("Unix socket unavailable: %v", err)
			}
			t.Cleanup(func() { _ = listener.Close() })
		}},
		{name: "app storage", source: filepath.Base(storage)},
		{name: "keyring", source: "settings", setup: func(t *testing.T, root string) {
			settings := filepath.Join(root, "settings")
			if err := os.Mkdir(settings, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_DATA_HOME", settings)
			t.Setenv("APPDATA", settings)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := fmt.Sprintf("services: {web: {image: local, volumes: [{type: bind, source: %q, target: /test%s}]}}", tc.source, tc.options)
			cfg, project := dockerPrepareFixture(t, yaml)
			if tc.name == "app storage" {
				cfg.RootDir = filepath.Dir(storage)
				project.AuthorizedRoots = append(project.AuthorizedRoots, cfg.RootDir)
			} else {
				if err := os.Mkdir(filepath.Join(cfg.RootDir, "data"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cfg.RootDir, "original"), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.setup != nil {
				tc.setup(t, cfg.RootDir)
			}
			if tc.writable != "" {
				cfg.Docker.WritableMountSubpaths = []string{tc.writable}
			}
			run := dockerRunner(func(context.Context, ...string) ([]byte, error) {
				t.Fatal("unsafe bind source reached Docker CLI")
				return nil, nil
			})
			_, err := run.prepareService(t.Context(), cfg, project)
			if err == nil || !strings.Contains(err.Error(), "bind") {
				t.Fatalf("expected bind rejection, got %v", err)
			}
			if (tc.name == "app storage" || tc.name == "keyring") && !strings.Contains(err.Error(), "storage or keyring") {
				t.Fatalf("expected protected path rejection, got %v", err)
			}
		})
	}
}

func TestDockerPrepareReviewsNamedVolume(t *testing.T) {
	cfg, project := dockerPrepareFixture(t, "services: {web: {image: local, volumes: ['data:/data:ro']}}\nvolumes: {data: {}}")
	run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "context" {
			return []byte("unix:///var/run/docker.sock"), nil
		}
		switch args[2] {
		case "info":
			return []byte("local-daemon"), nil
		case "compose":
			if args[3] == "version" {
				return []byte("2.40.0"), nil
			}
			return []byte(`{"services":{"web":{"image":"local","volumes":[{"type":"volume","source":"data","target":"/data","read_only":true,"volume":{}}]}},"volumes":{"data":{"name":"poorcloud-review_data"}}}`), nil
		case "image":
			return []byte(`[{"Id":"sha256:` + strings.Repeat("a", 64) + `","Config":{"Cmd":["node"],"Volumes":{"/data":{}}}}]`), nil
		default:
			t.Fatalf("unexpected command: %v", args)
			return nil, nil
		}
	})
	prepared, err := run.prepareService(t.Context(), cfg, project)
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.Volumes) != 1 || prepared.Volumes[0].Source != "data" || prepared.Volumes[0].Target != "/data" || !prepared.Volumes[0].ReadOnly {
		t.Fatalf("unexpected review: %+v", prepared)
	}
}

func TestDockerPrepareValidatesNormalizedPolicy(t *testing.T) {
	for _, tc := range []struct{ service, imageConfig, want string }{
		{`{"image":"local","ports":[{"target":8080,"published":"3180","protocol":"tcp"}]}`, `{}`, "ports"},
		{`{"image":"local","ports":[{"target":8080,"published":"3180","host_ip":"127.0.0.1","protocol":"udp"}]}`, `{}`, "ports"},
		{`{"image":"local","ports":[{"target":8081,"published":"3180","host_ip":"127.0.0.1","protocol":"tcp"}]}`, `{}`, "ports"},
		{`{"image":"local","privileged":true}`, `{}`, "privileged"},
		{`{"image":"local","volumes":[{"type":"bind","source":"./unexpected","target":"/data","read_only":true}]}`, `{}`, "does not match reviewed"},
		{`{"image":"local","volumes":[{"type":"bind","source":"./unexpected","target":"/data"}]}`, `{}`, "access mode"},
		{`{"image":"local","volumes":[{"type":"bind","source":"./unexpected","target":"/data","read_only":true,"bind":{"create_host_path":true}}]}`, `{}`, "mount options"},
		{`{"image":"local","networks":{"external":null}}`, `{}`, "networks"},
		{`{"image":"local"}`, `{"Volumes":{"/data":{}}}`, "volume"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			cfg, project := dockerPrepareFixture(t, "services: {web: {image: local}}")
			run := dockerRunner(func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "context" {
					return []byte("unix:///var/run/docker.sock"), nil
				}
				switch args[2] {
				case "info":
					return []byte("local-daemon"), nil
				case "compose":
					if args[3] == "version" {
						return []byte("2.40.0"), nil
					}
					return []byte(`{"services":{"web":` + tc.service + `}}`), nil
				case "image":
					return []byte(`[{"Id":"sha256:` + strings.Repeat("b", 64) + `","Config":` + tc.imageConfig + `}]`), nil
				default:
					return nil, errors.New("unexpected Docker command")
				}
			})
			_, err := run.prepareService(t.Context(), cfg, project)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
