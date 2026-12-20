package process

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLogPipesDoNotCancelSiblingServices(t *testing.T) {
	ResetLogStoreForTesting()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	frontendLogs := make(chan string, 1)
	backendLogs := make(chan string, 1)
	frontendInput := make(chan string, 1)
	backendInput := make(chan string, 1)
	StartLogPipeForService("project", "frontend", "run-fe", ctx, frontendInput, func(_ string, data interface{}) {
		if payload, ok := data.(map[string]interface{}); ok {
			if lines, ok := payload["lines"].([]string); ok && len(lines) > 0 {
				frontendLogs <- lines[0]
			}
		}
	})
	StartLogPipeForService("project", "backend", "run-be", ctx, backendInput, func(_ string, data interface{}) {
		if payload, ok := data.(map[string]interface{}); ok {
			if lines, ok := payload["lines"].([]string); ok && len(lines) > 0 {
				backendLogs <- lines[0]
			}
		}
	})

	frontendInput <- "frontend"
	backendInput <- "backend"
	select {
	case got := <-frontendLogs:
		if got != "frontend" {
			t.Fatalf("frontend log = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("frontend log pipe did not flush")
	}
	select {
	case got := <-backendLogs:
		if got != "backend" {
			t.Fatalf("backend log = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backend log pipe did not flush")
	}

	StopLogPipeForService("project", "frontend")
	if _, ok := logPipeManager.pipes.Load(servicePipeKey{projectID: "project", serviceID: "backend"}); !ok {
		t.Fatal("stopping frontend pipe canceled the backend pipe")
	}
	StopLogPipeForProject("project")
}

func TestHealthAndMonitorKeysAreServiceScoped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	probeCfg := HealthProbeConfig{Path: "/", ExpectedStatus: 200, Interval: time.Hour}
	StartHealthProbeForService("project", "frontend", "run-fe", ctx, 0, probeCfg, nil)
	StartHealthProbeForService("project", "backend", "run-be", ctx, 0, probeCfg, nil)
	StartResourceMonitorForService("project", "frontend", "run-fe", ctx, os.Getpid(), 0, 0, nil)
	StartResourceMonitorForService("project", "backend", "run-be", ctx, os.Getpid(), 0, 0, nil)

	if _, ok := healthProbes.Load(serviceHealthKey{projectID: "project", serviceID: "frontend"}); !ok {
		t.Fatal("frontend health probe was not registered")
	}
	if _, ok := healthProbes.Load(serviceHealthKey{projectID: "project", serviceID: "backend"}); !ok {
		t.Fatal("backend health probe was not registered")
	}
	if _, ok := monitorManager.monitors.Load(serviceMonitorKey{projectID: "project", serviceID: "frontend"}); !ok {
		t.Fatal("frontend monitor was not registered")
	}
	if _, ok := monitorManager.monitors.Load(serviceMonitorKey{projectID: "project", serviceID: "backend"}); !ok {
		t.Fatal("backend monitor was not registered")
	}

	StopHealthProbeForService("project", "frontend")
	StopMonitorForService("project", "frontend")
	if _, ok := healthProbes.Load(serviceHealthKey{projectID: "project", serviceID: "backend"}); !ok {
		t.Fatal("stopping frontend health probe canceled backend probe")
	}
	if _, ok := monitorManager.monitors.Load(serviceMonitorKey{projectID: "project", serviceID: "backend"}); !ok {
		t.Fatal("stopping frontend monitor canceled backend monitor")
	}
	StopHealthProbeForProject("project")
	StopMonitorForProject("project")
}
