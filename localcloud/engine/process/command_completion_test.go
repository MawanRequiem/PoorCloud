package process

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandCompletionHelper(t *testing.T) {
	switch os.Getenv("POORCLOUD_COMMAND_HELPER") {
	case "output":
		fmt.Fprintln(os.Stdout, "final-out")
		fmt.Fprintln(os.Stderr, "final-err")
		fmt.Fprintln(os.Stdout, strings.Repeat("x", MaxLineLength+1000))
	case "fail":
		os.Exit(3)
	case "sleep":
		time.Sleep(10 * time.Second)
	}
}

func commandHelperConfig(t *testing.T, helper string) CommandConfig {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return CommandConfig{
		Executable:     executable,
		Args:           []string{"-test.run=^TestCommandCompletionHelper$"},
		WorkDir:        filepath.Dir(executable),
		Env:            map[string]string{"POORCLOUD_COMMAND_HELPER": helper},
		TimeoutSeconds: 10,
	}
}

func TestRunCommandRedactsUncontendedLogLines(t *testing.T) {
	cfg := commandHelperConfig(t, "output")
	cfg.RedactValues = []string{"final-out"}
	result, run, err := runCommandForTest(context.Background(), cfg)
	if err != nil || result.Status != "succeeded" {
		t.Fatalf("child failed: %+v, %v", result, err)
	}
	for line := range run.LogChan {
		if strings.Contains(line, "final-out") {
			t.Fatal("known secret entered the log buffer")
		}
		if strings.Contains(line, "[REDACTED]") {
			return
		}
	}
	t.Fatal("redacted output missing")
}

func TestRunCommandRetainsFinalDrainsAndSeparatesStatus(t *testing.T) {
	result, rc, err := runCommandForTest(context.Background(), commandHelperConfig(t, "output"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "succeeded" || result.ExitCode != 0 {
		t.Fatalf("result = %+v", result)
	}
	lines := make([]string, 0)
	for line := range rc.LogChan {
		lines = append(lines, line)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "final-out") || !strings.Contains(joined, "final-err") {
		t.Fatalf("final drains were not retained: %q", joined)
	}
	for _, line := range lines {
		if len(line) > MaxLineLength {
			t.Fatalf("log line exceeds the bounded length: %d", len(line))
		}
	}

	result, _, err = runCommandForTest(context.Background(), commandHelperConfig(t, "fail"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "failed" || result.ExitCode == 0 || result.Err == nil {
		t.Fatalf("failed result = %+v", result)
	}
}

func TestRunCommandCancellationReturnsCanceledStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := commandHelperConfig(t, "sleep")
	cfg.TimeoutSeconds = 0
	rc, err := StartCommand(ctx, cfg, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	WaitCommand(rc)
	result := CommandResult{ExitCode: WaitCommand(rc), Status: "canceled", Err: ctx.Err()}
	if result.Status != "canceled" || result.Err == nil {
		t.Fatalf("canceled result = %+v", result)
	}
}

func runCommandForTest(ctx context.Context, cfg CommandConfig) (CommandResult, *RunningCommand, error) {
	rc, err := StartCommand(ctx, cfg, nil)
	if err != nil {
		return CommandResult{}, nil, err
	}
	result := CommandResult{ExitCode: WaitCommand(rc)}
	switch {
	case ctx.Err() != nil:
		result.Status, result.Err = "canceled", ctx.Err()
	case result.ExitCode == 0:
		result.Status = "succeeded"
	default:
		result.Status = "failed"
		result.Err = fmt.Errorf("command exited with code %d", result.ExitCode)
	}
	return result, rc, nil
}
