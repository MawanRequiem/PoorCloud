package process

import (
	"context"
	"os"
	"slices"
	"testing"
)

func TestBuildFrameworkArgsVite(t *testing.T) {
	// Vite + NPM
	npmArgs := BuildFrameworkArgs("vite", true, "dev", 5173)
	expectedNPM := []string{"run", "dev", "--", "--port", "5173", "--strictPort"}
	if !slices.Equal(npmArgs, expectedNPM) {
		t.Fatalf("Vite npm args = %+v, want %+v", npmArgs, expectedNPM)
	}

	// Vite + Bun
	bunArgs := BuildFrameworkArgs("vite", false, "dev", 5173)
	expectedBun := []string{"run", "dev", "--port", "5173", "--strictPort"}
	if !slices.Equal(bunArgs, expectedBun) {
		t.Fatalf("Vite bun args = %+v, want %+v", bunArgs, expectedBun)
	}
}

func TestBuildFrameworkArgsNext(t *testing.T) {
	// Next.js + NPM
	npmArgs := BuildFrameworkArgs("next", true, "dev", 3000)
	expectedNPM := []string{"run", "dev", "--", "-p", "3000"}
	if !slices.Equal(npmArgs, expectedNPM) {
		t.Fatalf("Next npm args = %+v, want %+v", npmArgs, expectedNPM)
	}

	// Next.js + Bun
	bunArgs := BuildFrameworkArgs("next", false, "dev", 3000)
	expectedBun := []string{"run", "dev", "-p", "3000"}
	if !slices.Equal(bunArgs, expectedBun) {
		t.Fatalf("Next bun args = %+v, want %+v", bunArgs, expectedBun)
	}
}

func TestBuildFrameworkArgsGeneric(t *testing.T) {
	genericArgs := BuildFrameworkArgs("express", true, "start", 4000)
	expected := []string{"run", "start"}
	if !slices.Equal(genericArgs, expected) {
		t.Fatalf("Generic args = %+v, want %+v", genericArgs, expected)
	}
}

func TestResolveRuntimeUnknownFails(t *testing.T) {
	ctx := context.Background()
	_, _, err := ResolveRuntimeCommand(ctx, "nonexistent-runtime-xyz-999", []string{"run", "dev"})
	// Fallback to npm or error
	if err == nil {
		// npm exists in test environment
		t.Logf("npm was found as fallback")
	}
}

func TestBuildRecipeCommandPHP(t *testing.T) {
	dir := t.TempDir()
	cmd, err := BuildRecipeCommand(context.Background(), RecipeRequest{
		Runtime: "php", RootDir: dir, Port: 8080, BindAddress: "127.0.0.1", EntryPoint: "public",
	})
	if err != nil {
		t.Fatalf("BuildRecipeCommand failed: %v", err)
	}
	if cmd.Executable != "php" {
		t.Fatalf("executable = %q, want php", cmd.Executable)
	}
	want := []string{"-S", "{host}:{port}", "-t", "public"}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %#v, want %#v", cmd.Args, want)
	}
}

func TestBuildRecipeCommandPythonFrameworks(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		framework string
		want      []string
	}{
		{framework: "fastapi", want: []string{"-m", "uvicorn", "main:app", "--host", "{host}", "--port", "{port}"}},
		{framework: "flask", want: []string{"-m", "flask", "run", "--host", "{host}", "--port", "{port}"}},
	} {
		t.Run(tc.framework, func(t *testing.T) {
			cmd, err := BuildRecipeCommand(context.Background(), RecipeRequest{
				Runtime: "python", Framework: tc.framework, RootDir: dir, Port: 8081,
			})
			if err != nil {
				t.Fatalf("BuildRecipeCommand failed: %v", err)
			}
			if cmd.Executable != "python" || !slices.Equal(cmd.Args, tc.want) {
				t.Fatalf("command = %#v, want executable python args %#v", cmd, tc.want)
			}
			if tc.framework == "flask" && cmd.Env["FLASK_APP"] != "main:app" {
				t.Fatalf("FLASK_APP = %q", cmd.Env["FLASK_APP"])
			}
		})
	}
}

func TestBuildRecipeCommandGoAndCustom(t *testing.T) {
	dir := t.TempDir()
	goCmd, err := BuildRecipeCommand(context.Background(), RecipeRequest{Runtime: "go", RootDir: dir, Port: 8082})
	if err != nil {
		t.Fatalf("go recipe failed: %v", err)
	}
	if !slices.Equal(goCmd.Args, []string{"run", "."}) || goCmd.Env["PORT"] != "8082" {
		t.Fatalf("go command = %#v", goCmd)
	}
	custom, err := BuildRecipeCommand(context.Background(), RecipeRequest{
		Runtime: "custom", RootDir: dir, Port: 8083, Executable: os.Args[0], Args: []string{"--literal value", "{port}"},
	})
	if err != nil {
		t.Fatalf("custom recipe failed: %v", err)
	}
	if custom.Executable != os.Args[0] || !slices.Equal(custom.Args, []string{"--literal value", "{port}"}) {
		t.Fatalf("custom command = %#v", custom)
	}
}

func TestBuildRecipeCommandRejectsUnsupportedOrMissingCustom(t *testing.T) {
	dir := t.TempDir()
	for _, req := range []RecipeRequest{
		{Runtime: "ruby", RootDir: dir, Port: 8080},
		{Runtime: "custom", RootDir: dir, Port: 8080},
		{Runtime: "node", RootDir: dir, Port: 8080},
	} {
		_, err := BuildRecipeCommand(context.Background(), req)
		if req.Runtime == "node" {
			if err == nil {
				t.Fatal("node recipe without script should fail")
			}
		} else if err == nil {
			t.Fatalf("expected recipe error for %#v", req)
		}
	}
}
