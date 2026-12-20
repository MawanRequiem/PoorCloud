# Flexible hosting R02 progress — 2026-09-13

## Result

R02 is complete on Linux. Project configuration now uses schema v3 with compatible v1/v2 migration, non-overwriting private backups, future-schema rejection, typed publication/endpoint ownership, runtime selection, recipes, Docker reservation, authorized roots, and deep-copy isolation. Operations are admitted once per project, retain revision/run ownership, expose redacted snapshots, support cancellation, and preserve unknown recovery records.

Service secrets use opaque service-owned references. Resolution rejects cross-service, cross-project, provider, reserved, missing, and expired references. Command construction applies the specified environment order, removes inherited service-secret keys from static/browser builds, and redacts known secret values from retained logs without serializing the merged child environment.

## Changes

- `localcloud/engine/projects/config.go` (new)
- `localcloud/engine/projects/persist.go`
- `localcloud/engine/projects/transactions.go` (new)
- `localcloud/engine/projects/project.go`
- `localcloud/engine/projects/application.go` (new)
- `localcloud/engine/projects/admission.go` (new)
- `localcloud/engine/projects/service_secrets.go` (new)
- `localcloud/engine/projects/operations.go` (new)
- `localcloud/engine/operations/manager.go` (new)
- `localcloud/engine/process/command.go` (new)
- `localcloud/app_projects.go`
- `localcloud/frontend/wailsjs/go/main/App.d.ts`
- `localcloud/frontend/wailsjs/go/main/App.js`
- `localcloud/frontend/wailsjs/go/models.ts`

## Verification

From `localcloud/`:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/...
GOCACHE=/tmp/poorcloud-gocache go vet ./engine/...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=180s ./engine/projects -run '^TestApplicationStopDuringHealthCheckDoesNotResurrect$'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
npm --prefix frontend run typecheck
npm --prefix frontend test
wails generate module
```

From the repository root:

```sh
git diff --check
```

Results: every listed command passed. `wails generate module` emitted non-fatal `Not found: time.Time` warnings but generated the bindings successfully. Windows checks were compilation only; no Windows filesystem or desktop execution was performed. No provider connection, publication, or R03 command execution was performed.

## Next task

R03: compile and verify deterministic dev, build, and preview commands with strict recipe, runtime, process-tree, limits, and cancellation acceptance.
