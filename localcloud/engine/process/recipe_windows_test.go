//go:build windows

package process

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveNPMOnWindowsUsesNodeAndCLIScript(t *testing.T) {
	executable, args, err := ResolveRuntimeCommand(context.Background(), "npm", []string{"run", "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Base(executable), "node.exe") {
		t.Fatalf("npm resolved to %s; expected node.exe", executable)
	}
	if len(args) != 3 || !strings.HasSuffix(args[0], "npm-cli.js") || args[1] != "run" || args[2] != "dev" {
		t.Fatalf("npm argv = %#v", args)
	}
}
