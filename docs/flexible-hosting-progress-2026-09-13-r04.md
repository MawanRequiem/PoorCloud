# Flexible hosting R04 progress — 2026-09-13

## Result

R04 is complete on Linux. `BuildService` now accepts only the project ID, service ID, and expected config revision; all paths, commands, environment, endpoint values, and runtime selections come from saved configuration. Builds reserve operation identity, capture endpoint/config generations, enforce one project build and the two-project global bound, execute through the command runner, retain bounded operation logs, stage static output only after success, reject stale successes, and persist only safe deployment identity.

Static preview activates an owned staged artifact without running project code, reuses one gateway URL across rebuilds, serves old in-flight requests through artifact leases, supports frontend-only and frontend/backend routing, and reports `runtimeMode=static` with no PID. Command preview requires a successful production build, then starts through the generic service owner and health gate. Stop, remove, and shutdown cancel builds, drain ingress, stop processes, and release stores without invalidating active leases.

## Real acceptance results

- Static standalone preview served real local HTTP with no Node process and no service PID.
- Static frontend/backend preview served static HTML and routed `/api` to the managed backend.
- Same-gateway rebuild changed content from A to B without restarting the listener.
- Failed static rebuild retained the previous A preview.
- Canceled and stale static builds discarded their new stage and retained no staged artifact.
- An HTTP response lease kept the old artifact readable through activation of B.
- A second build for the same project and a third project build beyond the two-build global bound were rejected.
- A changed external endpoint rejected the old artifact.
- SSR preview rejected startup before a successful build, then served a real request that fetched the backend through the gateway.
- Active SSR rebuild was rejected; a failed explicitly stopped SSR rebuild remained stopped with retained logs.
- Stop during build left no stage, process, or listener.
- Remove during an active artifact lease did not invalidate or delete the leased bytes.
- Restart restored the project stopped, hid unvalidated artifact metadata, and required an explicit rebuild/preview.
- The Wails `BuildService` → operation → artifact → `StartPreview` → real local HTTP gate passed through `App` adapter methods.

The integration fixtures use real child processes and real loopback HTTP. Windows was compile-only; no Windows process, Job Object, npm, or desktop execution was performed.

## Changes

- `localcloud/engine/operations/manager.go`
- `localcloud/engine/projects/config.go`
- `localcloud/engine/projects/application.go`
- `localcloud/engine/projects/project.go`
- `localcloud/engine/projects/persist.go`
- `localcloud/engine/projects/transactions.go`
- `localcloud/engine/projects/build.go` (new)
- `localcloud/engine/projects/preview.go` (new)
- `localcloud/engine/projects/r04_integration_test.go` (new)
- `localcloud/engine/gateway/gateway.go`
- `localcloud/app.go`
- `localcloud/app_projects.go`
- `localcloud/app_projects_r04_test.go` (new)
- `localcloud/frontend/src/screens/ProjectDetail.tsx`
- `localcloud/frontend/wailsjs/go/main/App.d.ts`
- `localcloud/frontend/wailsjs/go/main/App.js`
- `localcloud/frontend/wailsjs/go/models.ts`

## Verification

From the repository root:

```sh
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test ./engine/projects -run '^TestR04' -count=1
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test . -run '^TestR04Wails' -count=1
wails generate module
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -race -count=1 -timeout=600s ./engine/...
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -race -count=1 -timeout=300s .
GOCACHE=/tmp/poorcloud-gocache go -C localcloud vet ./engine/... .
npm --prefix localcloud/frontend run typecheck
npm --prefix localcloud/frontend test
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-r04-final-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-r04-final-gateway-windows.test.exe ./engine/gateway
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-r04-final-operations-windows.test.exe ./engine/operations
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-r04-final-app-windows.test.exe .
git diff --check
```

Results: every listed command passed. Windows checks were compilation only.

## Next task

R05: consolidate endpoint resolution and public site/API routing policy.
