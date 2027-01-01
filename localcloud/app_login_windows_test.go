package main

import (
	"strings"
	"testing"
)

func TestLoginWindowsCommand(t *testing.T) {
	got, err := loginCommand(`C:\Program Files\PoorCloud.exe`)
	if err != nil || got != `"C:\Program Files\PoorCloud.exe" --poorcloud-login` {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := loginCommand(`C:\` + strings.Repeat("a", 260)); err == nil {
		t.Fatal("accepted oversized Run command")
	}
}
