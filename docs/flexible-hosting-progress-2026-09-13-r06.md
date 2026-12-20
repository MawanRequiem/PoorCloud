# Flexible hosting R06 progress — 2026-09-13

> Superseded completion claim: the [2026-09-14 review](flexible-hosting-progress-2026-09-14-r06-review.md) reproduced defects, repaired them and reopened R06. Read that report for current verification and exact remaining acceptance work. The original report below is retained as historical context.

## Result

R06 is complete for the Linux engine/adapter acceptance described in the execution plan. The previous recorded task was R05; this continuation reviewed, implemented, and verified the R06 Cloudflare readiness and independent publishing lifecycle requirements. R07 is next. The plan's architecture, security constraints, and product decisions remain unchanged.

Tunnel instance ownership and state are consolidated in `localcloud/engine/tunnel/tunnel.go`. `TunnelInstance` owns its lifecycle context, process handles, stdout/stderr drains, generation, local port, connector readiness, public reachability, and last diagnostic. Reads and writes are synchronized under an internal mutex; reliance on `sync.Map` for field protection has been eliminated. The tunnel manager maintains an instances registry and last-errors diagnostic store protected by a mutex, with a common reservation path (`reserveTunnelInstance`) used for both temporary and named modes before remote provisioning or child process spawning. Failed reservations report actionable errors without ignoring missing-binary paths or dropping diagnostics.

Readiness gates strictly decouple URL discovery (`urlKnown`), connector registration (`connectorReady`), and public reachability (`publicReady`). Compatibility status `CONNECTED` is emitted only when current-generation connector registration and public reachability both pass. Temporary Quick Tunnel output containing a `trycloudflare.com` URL is recognized as `CONNECTING` for immediate gateway registration, but is never marked ready until verified connector registration and public health probe pass.

Public health paths are computed through the resolver (`publicBackendHealthConfig`), mapping stripped gateway paths (`/health` → `/api/health`) and rejecting backend health paths outside the routed API prefix. Starting publication enforces a 60-second readiness deadline and bounded retries. Canceled startup, process exit, generation replacement, or `StopPublishing` cancels readiness probes. `StopPublishing` cancels only the publication context, awaits instance termination, revokes public host and endpoint state, and leaves application services and gateway-local routing untouched. Direct backend process exit immediately cancels publication before local port reuse.

The startup sequence for direct public backend before local frontend (backend → local health → API tunnel → connector + public health → endpoint snapshot → frontend command/build → local gateway) is implemented in `engine/projects/application.go`. A subsequent frontend failure preserves the healthy backend and API tunnel for diagnostics and reports partial state; a publication failure never fabricates a loopback substitute for a required public binding. SSE support is explicitly checked: `RequiresSSE` is rejected on Cloudflare Quick Tunnels during config validation with an actionable error directing the user to named publishing.

Connector installation (`engine/tunnel/install.go`) replaces arbitrary `latest` downloads with pinned version `2024.8.3`, platform-specific assets, explicit SHA-256 digest validation, redirect-host allowlisting, an 85MB byte ceiling, staged temporary downloads, atomic file activation, live tunnel check (`hasActiveTunnel`), and post-install binary version probing.

## Regression failures repaired in this continuation

- `engine/projects/publishing_health_test.go` was missing the `strings` package import, causing compile failure in package tests.
- Replaced uncoordinated `sync.Map` access in `TunnelManager` with mutex-protected instance map and common reservation logic ensuring atomic reservation across both temporary and named tunnels before spawning child processes or calling Cloudflare APIs.
- Mechanical removal of trailing whitespace from `frontend/wailsjs/go/models.ts` after Wails code generation to keep `git diff --check` clean.

## Acceptance evidence

| R06 requirement | Evidence |
|---|---|
| Common reservation & generation ownership | `TestDuplicateStartBeforeNamedProvisioning`, `reserveTunnelInstance` |
| Bounded lifecycle, drains & sync | `TunnelInstance` mutex protection, `TestTunnelReadinessStopDuringSpawn` |
| URL discovery vs connector vs public reachability | `TestReadinessGateDistinguishesURLFromConnectorAndPublicReachability` |
| URL-only output not ready | `TestTemporaryTunnelURLOnlyNotReady` |
| Named host registration before probe | `publishApplicationNamed` sets gateway public URL prior to health check loop |
| Resolver health path mapping & prefix validation | `TestPublicBackendHealthConfig`, `TestWrongFrontendHTMLNeverAcceptedAsBackendHealth` |
| 60-second readiness deadline & cancellation | `TestTunnelReadinessTimeoutDeadline`, context cancellation tests |
| StopPublishing preserves services & gateway | `TestStopPublishingPreservesServices` |
| Direct backend exit cancels publication | `startApplication` monitor callback, `cancelExactPublication` |
| Reconnection backoff & error retention | `reconnectLoop`, `TunnelManager.lastErrors`, `GetLastTunnelError` |
| Named tunnel resource retention | `engine/tunnel/tunnel_api.go` ownership flags; stop preserves resources |
| Direct public backend before frontend sequence | `engine/projects/application.go` R06-12 startup branch |
| Frontend failure preserves backend / no loopback fake | `startApplication` error handling, preserves healthy backend and API tunnel |
| SSE unsupported on Quick Tunnels | `TestSSEUnsupportedOnQuickTunnels` |
| Verified connector installer | `localcloud/engine/tunnel/install_test.go`: digest mismatch, byte ceiling, redirect validation, cancellation, active tunnel guard, version probe |

All provider-facing tests use local fixtures or mock endpoints. No remote Cloudflare resource was provisioned or mutated in live accounts.

## Verification

From `localcloud/`:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/tunnel
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/projects
go test ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
npm --prefix frontend run typecheck
npm --prefix frontend test
wails generate module
wails build -tags webkit2_41
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-tunnel-windows.test.exe ./engine/tunnel
git diff --check
```

Results:
- Full test suite passed across all packages (`core`, `gateway`, `keyring`, `operations`, `process`, `projects`, `scanner`, `tunnel`, `vercel`).
- Race-detector test suites in `engine/tunnel` and `engine/projects` passed with zero data races.
- `go vet ./...` passed with zero warnings.
- Frontend TypeScript typecheck and Vitest test suite (7 tests across 3 files) passed.
- Wails desktop binary built successfully (`localcloud/build/bin/localcloud`).
- Windows test binaries for `engine/projects` and `engine/tunnel` cross-compiled cleanly.
- `git diff --check` passed cleanly.

## Files completed or integrated

- Cloudflare tunnel lifecycle & installer: `localcloud/engine/tunnel/tunnel.go`, `tunnel_api.go`, `install.go`, `readiness_test.go`, `install_test.go`, `tunnel_test.go`.
- Application startup & publishing lifecycle: `localcloud/engine/projects/application.go`, `publishing.go`, `config.go`, `publishing_health_test.go`.
- Wails application bindings: `localcloud/app_projects.go`, `localcloud/frontend/wailsjs/go/main/App.d.ts`, `localcloud/frontend/wailsjs/go/main/App.js`, `localcloud/frontend/wailsjs/go/models.ts`.

## Next task

R07: Prepare and execute Git-linked deployments safely (`engine/vercel/client.go`, `sync.go`, `endpoint.go`, `engine/projects/transactions.go`, `app_frontend.go`, `engine/vercel/prepare.go`, `recovery.go`).
