package runtimes

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	nodeVersionRegex       = regexp.MustCompile(`v?(\d+\.\d+\.\d+)`)
	bunVersionRegex        = regexp.MustCompile(`(\d+\.\d+\.\d+)`)
	goVersionRegex         = regexp.MustCompile(`go(\d+\.\d+(\.\d+)?)`)
	pythonVersionRegex     = regexp.MustCompile(`Python\s+(\d+\.\d+\.\d+)`)
	phpVersionRegex        = regexp.MustCompile(`PHP\s+(\d+\.\d+\.\d+)`)
	frankenphpVersionRegex = regexp.MustCompile(`FrankenPHP\s+v?(\d+\.\d+\.\d+)`)
)

type candidateProbe struct {
	product  string
	binaries []string
	argv     []string
	matcher  *regexp.Regexp
}

var probeDefinitions = []candidateProbe{
	{
		product:  "node",
		binaries: []string{"node", "node.exe"},
		argv:     []string{"--version"},
		matcher:  nodeVersionRegex,
	},
	{
		product:  "bun",
		binaries: []string{"bun", "bun.exe"},
		argv:     []string{"--version"},
		matcher:  bunVersionRegex,
	},
	{
		product:  "go",
		binaries: []string{"go", "go.exe"},
		argv:     []string{"version"},
		matcher:  goVersionRegex,
	},
	{
		product:  "python",
		binaries: []string{"python3", "python", "python.exe"},
		argv:     []string{"--version"},
		matcher:  pythonVersionRegex,
	},
	{
		product:  "php",
		binaries: []string{"php", "php.exe"},
		argv:     []string{"-v"},
		matcher:  phpVersionRegex,
	},
	{
		product:  "frankenphp",
		binaries: []string{"frankenphp", "frankenphp.exe"},
		argv:     []string{"version"},
		matcher:  frankenphpVersionRegex,
	},
}

// scrubbedEnvironment returns a minimal environment without repository or provider secrets.
func scrubbedEnvironment() []string {
	safeKeys := []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL"}
	var env []string
	for _, key := range safeKeys {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}

// ListRuntimeCandidates searches system PATH for available runtimes and safely probes versions.
// Discovery never installs, changes PATH, or executes untrusted scripts.
func ListRuntimeCandidates(ctx context.Context) []SystemCandidate {
	if ctx == nil {
		ctx = context.Background()
	}

	seenPaths := make(map[string]struct{})
	var candidates []SystemCandidate

	for _, def := range probeDefinitions {
		for _, bin := range def.binaries {
			path, err := exec.LookPath(bin)
			if err != nil {
				continue
			}
			if _, seen := seenPaths[path]; seen {
				continue
			}
			seenPaths[path] = struct{}{}

			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			cmd := exec.CommandContext(probeCtx, path, def.argv...)
			cmd.Env = scrubbedEnvironment()
			if def.product == "go" {
				cmd.Env = append(cmd.Env, "GOTOOLCHAIN=local", "GOENV=off")
			}
			var stdout bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stdout

			if err := cmd.Run(); err != nil {
				cancel()
				continue
			}
			cancel()

			output := strings.TrimSpace(stdout.String())
			version := ""
			matches := def.matcher.FindStringSubmatch(output)
			if len(matches) > 1 {
				version = matches[1]
			} else if len(matches) > 0 {
				version = matches[0]
			}

			if version != "" {
				candidates = append(candidates, SystemCandidate{
					Product:     def.product,
					Version:     version,
					Path:        path,
					Source:      "system",
					ProbeOutput: output,
				})
				// Found a working binary for this product, skip alternative aliases on this OS
				if runtime.GOOS != "windows" && (bin == "python3" || bin == "python") {
					break
				}
				break
			}
		}
	}

	return candidates
}
