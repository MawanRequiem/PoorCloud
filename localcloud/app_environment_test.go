package main

import (
	"context"
	"testing"
)

func TestPickEnvironmentUpdateRefusesCanceledContext(t *testing.T) {
	app := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	app.ctx = ctx

	updated, err := app.PickEnvironmentUpdate("project", "service", "KEY", 1)
	if err == nil {
		t.Fatal("PickEnvironmentUpdate() error = nil, want unavailable application context")
	}
	if updated {
		t.Fatal("PickEnvironmentUpdate() updated = true, want false")
	}
}
