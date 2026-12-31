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

func setupResolvedHostTool(t *testing.T, root, pathDir string, files []string, setExecDot bool, pathext string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, pathDir), 0755); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		inertHostTool(t, filepath.Join(root, pathDir), file)
	}
	if setExecDot {
		t.Setenv("GODEBUG", "execerrdot=0")
		t.Setenv("PATH", pathDir)
	} else {
		t.Setenv("PATH", filepath.Join(root, pathDir))
	}
	if pathext != "" {
		t.Setenv("PATHEXT", pathext)
	}
}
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
			setupResolvedHostTool(t, root, tt.pathDir, tt.files, tt.setExecDot, tt.pathext)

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

func inertHostTool(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	mode := os.FileMode(0600)
	if runtime.GOOS != "windows" {
		mode = 0700
	}
	if err := os.WriteFile(path, nil, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNewDockerCommandUsesResolvedPathAndLiteralArgs(t *testing.T) {
	root := t.TempDir()
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := inertHostTool(t, filepath.Join(root, "tools"), name)
	t.Setenv("PATH", filepath.Dir(path))
	args := []string{"--context", "literal value;$(not-run)"}
	cmd := newDockerCommand(context.Background(), args...)
	if cmd.Path != path {
		t.Errorf("Path = %q, want %q", cmd.Path, path)
	}
	if !slices.Equal(cmd.Args, append([]string{path}, args...)) {
		t.Errorf("Args = %#v, want executable plus %#v", cmd.Args, args)
	}
}

func TestDockerCommandErrDotDiagnostic(t *testing.T) {
	root := t.TempDir()
	name := "docker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	setupResolvedHostTool(t, root, "bin", []string{name}, true, "")
	t.Chdir(root)
	_, err := dockerCommand(context.Background(), "version")
	if err == nil || errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("dockerCommand error = %v, want sanitized ErrDot diagnostic", err)
	}
	const want = "Docker CLI requires an absolute directory on PATH"
	if err.Error() != want || strings.Contains(err.Error(), "bin") {
		t.Fatalf("dockerCommand error = %q, want %q without executable path", err, want)
	}
}

func TestGitOutputMissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := gitOutput(context.Background(), t.TempDir(), "status")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("gitOutput error = %v, want errors.Is(_, exec.ErrNotFound)", err)
	}
}
