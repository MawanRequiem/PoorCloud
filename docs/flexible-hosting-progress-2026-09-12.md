# Track H implementation review and continuation — 2026-09-12

> **Historical checkpoint:** the green checks below predate an interrupted H06 artifact rewrite. The later working tree does not compile because the replacement artifact origin/store is incomplete. Use [the remaining-work execution plan](flexible-hosting-execution-plan.md), starting at R00, for the current repair instructions and all remaining Track H work. Do not treat this report or an older built binary as verification of the current source.

## Status

Track H is **partially implemented**. The engine can now run an existing single-service configuration or a frontend/backend pair locally, route browser traffic through a loopback gateway, and recover an individual service. This does not yet provide the complete application creation, build, static preview, and public deployment journey described in the implementation plan.

The phase checklist now distinguishes tested engine components from completed user-facing acceptance. In particular, the previous completed entries for H04–H06 were too broad.

## Implemented and verified in this continuation

### Lifecycle and local routing

- `StartApplication` reserves a run while holding short registry/persistence locks. Process creation and health waits execute outside those locks.
- Startup has a cancellation context separate from the serving processes. Explicit stop cancels startup waits, waits for in-flight startup cleanup, stops publishing, drains the gateway, and then stops frontend/backend processes and telemetry workers.
- Each service gets its own run identity. Exit, health, and resource updates check the current service owner. A dead service cannot become healthy because an old probe completes later.
- Startup probes use the configured listener address, bounded response reads, no HTTP proxy, no redirects, and a timeout. Child exit cancels readiness waits early.
- Existing live/partial runs cannot be replaced by another application start. A failed frontend leaves the backend running; recovery uses `StartService` for the selected service.
- `StartService` validates the service ID, requires a healthy managed backend before starting its paired frontend, and creates the missing gateway when recovering a backend that originally failed before gateway creation.
- `StopService` preserves its sibling. Gateway availability predicates reject requests to a stopped/crashed service even if a different process reuses its port.
- Direct publishing is canceled when its owned service exits or is explicitly stopped. Full application cleanup is also registered on root-context cancellation.
- A managed frontend/backend pair receives the relative API prefix, default `/api`, through its configured environment key. Browsers open `GatewayURL`; this avoids embedding a loopback backend URL in a published frontend.
- Standalone frontend services can run without inventing an external backend requirement.
- A managed frontend plus a direct backend tunnel is currently rejected with an actionable error. Select gateway mode for that pair. The direct-tunnel/public-endpoint-before-FE-start flow still belongs to H08.

### Gateway

- Listener and upstream addresses are validated; gateway listeners are restricted to loopback.
- Local listener hosts remain allowed independently of the current public hostname. `SetPublicURL` replaces/revokes the public hostname and supplies the trusted public scheme for origin comparison behind TLS termination.
- Both frontend and backend proxy routes enforce origin checks, body limits, and upstream availability. Upstream unavailability produces HTTP 503.
- Forwarding headers are scrubbed and gateway CORS policy controls upstream CORS output.
- Connection limits cover idle and upgraded connections. Shutdown closes tracked connections without holding the gateway mutex and closes idle upstream connections.
- Tests exercise API path boundaries, prefix preservation/stripping, CORS, public hostname replacement, reused upstream ports, streaming SSE, real WebSocket upgrades, body limits, idle admission, and shutdown deadlines.

### Configuration, migration, and settings

- Config cloning includes service command argument slices, environment and secret-reference maps, backend origins, Vercel delivery config, scan metadata maps, and timestamp pointers. Revision-safe persistence no longer shares mutable candidate input with committed configuration.
- Legacy migration uses `npm run` for Node projects rather than the invalid `node run` command. Scanned/migrated Vite and Next commands retain configurable port/host placeholders; build scripts do not receive development-server flags.
- Composer script arrays are accepted. A Next frontend is no longer classified as static merely because its folder is called `frontend`.
- Registration normalizes application candidates before provider preparation and populates compatibility fields for frontend-only configurations too.
- Saving the existing settings form preserves `services`, `backendEndpoint`, and `vercelDelivery`. Older settings requests cannot silently erase a service pair.
- Single-service legacy changes to port, resource limits, health, and supported package scripts are mapped to the authoritative service config.
- Active partial applications reject configuration edits. The UI provides Stop and Edit for these runs. Per-service configuration editing is still pending; the old shared run fields are disabled for service pairs.
- Service secret references are explicitly rejected by startup until a resolver exists; unresolved secrets are not silently ignored.

### Wails and frontend

- Application start/stop and service start/stop/log APIs are bound in regenerated Wails files.
- Existing service configurations use the generic application lifecycle, including a single native service.
- Command events are adapted to existing process event names. Legacy resource charts receive aggregated application totals; per-service metrics have a separate event.
- Project detail shows service status, health, port, errors, and individual start/stop controls. A partial application retains a whole-application Stop action.
- Local-site links open the gateway when one exists.
- Vercel preview requires a branch. The form accepts an explicitly configured external backend and does not treat a local-only endpoint as deployable.

### Vercel

- Git deployment reads current project Git metadata, requires an explicit preview branch, and never copies a historical deployment SHA.
- GitHub repository IDs preserve integer precision. Other Git providers currently return an explicit unsupported-provider error.
- Public endpoint validation rejects local/private literal addresses and hostnames resolving to private addresses before provider mutation.
- Environment synchronization checks the exact target/branch scope, refuses shared or duplicate scopes, and re-reads the value after writing before creating a deployment.
- Application-level deployment rejects stale/disconnected tunnels and local endpoint mode. A published frontend/backend gateway supplies the API mount in the Vercel backend URL.
- Static upload validates the complete manifest before making a provider call, rejects private/configuration paths, deduplicates content, applies team scope to uploads, verifies that the target is an unlinked static project, and disables remote build/install settings.
- Static deployment creation errors preserve uncertainty instead of being reported as definite failure.
- **Static upload remains an engine API, not an end-to-end artifact-backed UI action.** No live Vercel or Cloudflare deployment was performed.

## Verification

From `localcloud/`:

```sh
go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
npm --prefix frontend run typecheck
npm --prefix frontend test
GOCACHE=/tmp/poorcloud-gocache wails generate module
GOCACHE=/tmp/poorcloud-gocache wails build -tags webkit2_41 -skipbindings -m -nosyncgomod
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-track-h-projects.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-track-h-process.exe ./engine/process
```

Final result: all Go packages passed with the race detector, `go vet ./...` passed, frontend typecheck and all 7 frontend tests passed, the Linux Wails build succeeded, and the process/projects Windows test binaries cross-compiled. The stop-during-startup regression also passed 20 consecutive runs after fixing a late cancellation callback that could re-enter a completed stop. `git diff --check` is clean.

Loopback HTTP/process integration tests require execution outside the restricted sandbox. Test project storage is temporary; provider APIs use HTTP fixtures. Windows checks are cross-compilation only. Linux desktop compilation is not a manual GUI acceptance test.

The frontend suite contains 7 tests across 3 files. New coverage includes preserving service topology during settings save, locking partial application settings, and retrying only the failed frontend. Go integration tests launch actual HTTP child processes to test ordered startup, API/frontend routing, early exit, stop during readiness, partial failure, port reuse, and selective recovery.

Built Linux binary: `localcloud/build/bin/localcloud`.

## Remaining work, in execution order

1. **Finish H04/H05 configuration-to-runtime integration.** Keep one owner of shared Wails models. Add an application scan/import editor that exposes the bounded standalone/pair choices and structured commands. Validate native recipes with real Node/Bun/PHP/Python/Go fixtures on each supported platform. Add a documented service-secret reference resolver before accepting populated `secretRefs`. Keep native commands explicitly trusted; argv separation and credential scrubbing are not a process sandbox.
2. **Complete the H06 artifact security gate before public static hosting.** Eliminate check/open races for confined file access, handle repeated activation of an identical artifact, and retain prior artifact storage while requests still reference it. Then wire build/cancel/preview to the current service run and immutable artifact identity. A failed/canceled build must leave the old preview active. Do not expose arbitrary filesystem paths to a public handler.
3. **Complete H08 publication acceptance.** A temporary tunnel URL appearing in output is insufficient evidence of a ready public backend. Require connector registration plus public application readiness, with bounded cancellation/retry and stale-run guards. Test named hostname registration before readiness, route-aware health paths, reconnect URL replacement, and direct-vs-gateway routing. Then implement the currently rejected direct-backend-tunnel plus managed-frontend ordering.
4. **Finish H09 provider/UI acceptance.** Add fixtures and the correct identity shapes before supporting GitLab/Bitbucket. Exercise browser CORS with the selected frontend origin. Test real GitHub-linked Vercel preview/production flows against a designated fixture, including a project with no deployment history and deployment recovery after ambiguous creation.
5. **Integrate H10 with H06.** Accept an immutable artifact ID owned by the selected project/service/run, not WebView-provided file bytes or paths. Record operation identity before mutation, persist deployment identity as soon as available, support cancellation/recovery, and test SPA routes and upload failure. Add Wails/UI only after this boundary works.
6. **Continue H11–H14 in the original dependency order.** Managed runtimes, FrankenPHP, optional Docker, tray lifetime, and the complete service configuration journey remain unfinished. Do not substitute PHP's development server for the promised production FrankenPHP path.
7. **Run H15 acceptance.** Record Linux/Windows runtime behavior and real provider results separately from compilation and mock tests. Use a designated deployment fixture; retain evidence without credentials.

The detailed original phase specifications remain in [flexible-hosting-implementation-plan.md](flexible-hosting-implementation-plan.md). This review records the current implementation boundary and the concrete gaps that must be closed before marking those phases complete.
