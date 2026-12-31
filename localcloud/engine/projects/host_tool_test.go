package projects

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestResolvedHostTool(t *testing.T) {
	toolFile := func(name string) string {
		if runtime.GOOS == "windows" {
			return name + ".exe"
		}
		return name
	}

	tests := []struct {
		name                string
		tool                string
		pathDir             string
		files               []string
		want                string
		wantErr             error
		pathext             string
		setExecDot          bool
		caseInsensitivePath bool
	}{
		{
			name:    "git absolute path with spaces",
			tool:    "git",
			pathDir: "tools with spaces",
			files:   []string{toolFile("git")},
			want:    filepath.Join("tools with spaces", toolFile("git")),
		},
		{
			name:    "docker absolute path with spaces",
			tool:    "docker",
			pathDir: "docker tools",
			files:   []string{toolFile("docker")},
			want:    filepath.Join("docker tools", toolFile("docker")),
		},
		{
			name:    "missing preserves not found",
			tool:    "git",
			pathDir: "empty tools",
			wantErr: exec.ErrNotFound,
		},
		{
			name:       "relative path match rejects dot",
			tool:       "docker",
			pathDir:    "bin",
			files:      []string{toolFile("docker")},
			wantErr:    exec.ErrDot,
			setExecDot: true,
		},
		{
			name:    "windows ignores batch before executable",
			tool:    "git",
			pathDir: "windows tools",
			files:   []string{"git.cmd", "git.exe"},
			want:    filepath.Join("windows tools", "git.exe"),
			pathext: ".CMD;.EXE",
		},
		{
			name:                "windows mixed-case Git.EXE",
			tool:                "git",
			pathDir:             "windows tools",
			files:               []string{"Git.EXE"},
			want:                filepath.Join("windows tools", "Git.EXE"),
			pathext:             ".EXE",
			caseInsensitivePath: true,
		},
		{
			name:    "windows rejects exe batch suffix",
			tool:    "git.exe",
			pathDir: "windows tools",
			files:   []string{"git.exe.cmd"},
			wantErr: exec.ErrNotFound,
			pathext: ".CMD;.EXE",
		},
		{
			name:    "windows rejects batch for bare git",
			tool:    "git",
			pathDir: "windows tools",
			files:   []string{"git.exe.cmd"},
			wantErr: exec.ErrNotFound,
			pathext: ".CMD;.EXE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.pathext != "" && runtime.GOOS != "windows" {
				t.Skip("PATHEXT is Windows-specific")
			}
			root := t.TempDir()
			t.Chdir(root)
			if err := os.MkdirAll(filepath.Join(root, tt.pathDir), 0755); err != nil {
				t.Fatal(err)
			}
			for _, file := range tt.files {
				mode := os.FileMode(0600)
				if runtime.GOOS != "windows" {
					mode = 0700
				}
				if err := os.WriteFile(filepath.Join(root, tt.pathDir, file), nil, mode); err != nil {
					t.Fatal(err)
				}
			}
			pathDir := filepath.Join(root, tt.pathDir)
			if tt.setExecDot {
				pathDir = tt.pathDir
				t.Setenv("GODEBUG", "execerrdot=0")
			}
			t.Setenv("PATH", pathDir)
			if tt.pathext != "" {
				t.Setenv("PATHEXT", tt.pathext)
			}

			got, err := resolvedHostTool(tt.tool)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("resolvedHostTool(%q) error = %v, want errors.Is(_, %v)", tt.tool, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolvedHostTool(%q): %v", tt.tool, err)
			}
			want := filepath.Join(root, tt.want)
			if tt.caseInsensitivePath && runtime.GOOS == "windows" {
				if !strings.EqualFold(got, want) {
					t.Fatalf("resolvedHostTool(%q) = %q, want case-insensitive match for %q", tt.tool, got, want)
				}
			} else if got != want {
				t.Fatalf("resolvedHostTool(%q) = %q, want %q", tt.tool, got, want)
			}
		})
	}
}

func TestNewDockerCommandUsesResolvedPathAndLiteralArgs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docker")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	mode := os.FileMode(0600)
	if runtime.GOOS != "windows" {
		mode = 0700
	}
	if err := os.WriteFile(path, nil, mode); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)

	args := []string{"--context", "literal value;$(not-run)"}
	cmd := newDockerCommand(context.Background(), args...)
	if cmd.Path != path {
		t.Errorf("Path = %q, want %q", cmd.Path, path)
	}
	if !slices.Equal(cmd.Args, append([]string{path}, args...)) {
		t.Errorf("Args = %#v, want executable plus %#v", cmd.Args, args)
	}
}

func TestGitOutputMissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := gitOutput(context.Background(), t.TempDir(), "status")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("gitOutput error = %v, want errors.Is(_, exec.ErrNotFound)", err)
	}
}

func TestDockerCommandErrDotDiagnostic(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0600)
	if runtime.GOOS != "windows" {
		mode = 0700
	}
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(root, "bin", name), nil, mode); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("PATH", "bin")
	t.Setenv("GODEBUG", "execerrdot=0")
	_, err := dockerCommand(context.Background(), "version")
	if err == nil || errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("dockerCommand error = %v, want sanitized ErrDot diagnostic", err)
	}
	want := "Docker command failed; check the local Docker configuration"
	if err.Error() != want || strings.Contains(err.Error(), "bin") {
		t.Fatalf("dockerCommand error = %q, want %q without executable path", err, want)
	}
}
