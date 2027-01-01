package process

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCommandChildProcess is launched as a child test binary by the command
// runner tests below. Keeping the fixture in this package lets the tests use
// the same executable on Linux, Windows, and other supported platforms.
func TestCommandChildProcess(t *testing.T) {
	if os.Getenv("LOCALCLOUD_COMMAND_HELPER") != "1" {
		return
	}
	fmt.Fprintln(os.Stdout, "stdout:"+os.Getenv("LOCALCLOUD_TEST_OUTPUT"))
	fmt.Fprintln(os.Stderr, "stderr:"+os.Getenv("LOCALCLOUD_TEST_OUTPUT"))
	if millis, _ := strconv.Atoi(os.Getenv("LOCALCLOUD_TEST_SLEEP_MS")); millis > 0 {
		time.Sleep(time.Duration(millis) * time.Millisecond)
	}
}

func TestSubstituteCommandPlaceholders(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
		err   bool
	}{
		{name: "port", input: "--port={port}", want: "--port=4321"},
		{name: "host", input: "--host={host}", want: "--host=127.0.0.1"},
		{name: "multiple", input: "{host}:{port}", want: "127.0.0.1:4321"},
		{name: "literal", input: "plain-argument", want: "plain-argument"},
		{name: "unknown", input: "{workspace}", err: true},
		{name: "unmatched-open", input: "{port", err: true},
		{name: "unmatched-close", input: "port}", err: true},
		{name: "empty", input: "{}", err: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := substituteCommandPlaceholders(tc.input, 4321, "127.0.0.1")
			if tc.err {
				if err == nil {
					t.Fatalf("expected error for %q", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestForbiddenExecutableNames(t *testing.T) {
	cases := []struct {
		name    string
		windows bool
		want    bool
	}{
		{name: "sh", want: true},
		{name: "/usr/bin/bash", want: true},
		{name: "powershell.exe", windows: true, want: true},
		{name: "npm.cmd", windows: true, want: true},
		{name: "npm.cmd", windows: false, want: false},
		{name: "node", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name+strconv.FormatBool(tc.windows), func(t *testing.T) {
			if got := isForbiddenExecutable(tc.name, tc.windows); got != tc.want {
				t.Fatalf("isForbiddenExecutable(%q, %t) = %t, want %t", tc.name, tc.windows, got, tc.want)
			}
		})
	}
}

func TestBuildCommandEnvScrubsCredentialsAndPreservesOwnership(t *testing.T) {
	base := []string{
		"PATH=/bin",
		"PORT=80",
		"VERCEL_TOKEN=inherited-secret",
		"CF_API_TOKEN=inherited-secret",
		"KEEP=inherited",
	}
	extra := map[string]string{
		"PORT":                  "9999",
		"NODE_ENV":              "production",
		"VERCEL_TOKEN":          "extra-secret",
		"LOCALCLOUD_TEST_VALUE": "extra",
	}
	owned := map[string]string{
		"PORT":     "8888",
		"NODE_ENV": "development",
		"API_URL":  "http://127.0.0.1:4321",
	}

	entries := buildCommandEnvFrom(base, extra, owned, nil, 4321, "127.0.0.1")
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("environment entry %q has no separator", entry)
		}
		normalized := key
		if isWindowsRuntime() {
			normalized = strings.ToUpper(normalized)
		}
		if _, exists := values[normalized]; exists {
			t.Fatalf("duplicate environment key %q in %v", key, entries)
		}
		values[normalized] = value
	}

	assertEnv := func(key, want string) {
		normalized := key
		if isWindowsRuntime() {
			normalized = strings.ToUpper(normalized)
		}
		if got := values[normalized]; got != want {
			t.Fatalf("environment %s = %q, want %q (all=%v)", key, got, want, values)
		}
	}
	assertEnv("PORT", "4321")
	assertEnv("HOST", "127.0.0.1")
	assertEnv("NODE_ENV", "development")
	assertEnv("API_URL", "http://127.0.0.1:4321")
	assertEnv("LOCALCLOUD_TEST_VALUE", "extra")
	if _, ok := values["VERCEL_TOKEN"]; ok {
		t.Fatal("VERCEL_TOKEN leaked into child environment")
	}
	if _, ok := values["CF_API_TOKEN"]; ok {
		t.Fatal("CF_API_TOKEN leaked into child environment")
	}
}

func TestStartCommandRejectsInvalidInputBeforeLaunching(t *testing.T) {
	cases := []struct {
		name string
		cfg  CommandConfig
	}{
		{name: "empty executable", cfg: CommandConfig{}},
		{name: "nul executable", cfg: CommandConfig{Executable: "echo\x00bad"}},
		{name: "negative port", cfg: CommandConfig{Executable: "echo", Port: -1}},
		{name: "negative memory", cfg: CommandConfig{Executable: "echo", MemoryMB: -1}},
		{name: "negative timeout", cfg: CommandConfig{Executable: "echo", TimeoutSeconds: -1}},
		{name: "bad env key", cfg: CommandConfig{Executable: "echo", Env: map[string]string{"BAD=KEY": "value"}}},
		{name: "nul env value", cfg: CommandConfig{Executable: "echo", Env: map[string]string{"KEY": "bad\x00value"}}},
		{name: "unknown placeholder", cfg: CommandConfig{Executable: "echo", Args: []string{"{project}"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := StartCommand(context.Background(), tc.cfg, nil); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestStartCommandCapturesOutputAndLifecycle(t *testing.T) {
	var eventsMu sync.Mutex
	var events []string
	rc, err := StartCommand(context.Background(), CommandConfig{
		Executable: os.Args[0],
		Args:       []string{"-test.run=^TestCommandChildProcess$"},
		Env: map[string]string{
			"LOCALCLOUD_COMMAND_HELPER": "1",
			"LOCALCLOUD_TEST_OUTPUT":    "literal output",
		},
		Port: 4321,
	}, func(event string, _ interface{}) {
		eventsMu.Lock()
		events = append(events, event)
		eventsMu.Unlock()
	})
	if err != nil {
		t.Fatalf("StartCommand failed: %v", err)
	}
	if code := WaitCommand(rc); code != 0 {
		t.Fatalf("child exit code = %d", code)
	}

	var logs []string
	for line := range rc.LogChan {
		logs = append(logs, line)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "stdout:literal output") || !strings.Contains(joined, "stderr:literal output") {
		t.Fatalf("missing child output in logs %v", logs)
	}

	eventsMu.Lock()
	defer eventsMu.Unlock()
	if !containsString(events, "command-started") || !containsString(events, "command-exit") {
		t.Fatalf("lifecycle events = %v", events)
	}
}

func TestStartCommandCancellationStopsCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	rc, err := StartCommand(ctx, CommandConfig{
		Executable: os.Args[0],
		Args:       []string{"-test.run=^TestCommandChildProcess$"},
		Env: map[string]string{
			"LOCALCLOUD_COMMAND_HELPER": "1",
			"LOCALCLOUD_TEST_SLEEP_MS":  "10000",
		},
	}, nil)
	if err != nil {
		t.Fatalf("StartCommand failed: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	started := time.Now()
	cancel()
	WaitCommand(rc)
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func isWindowsRuntime() bool {
	return os.PathSeparator == '\\'
}
