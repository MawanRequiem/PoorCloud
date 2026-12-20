# Flexible hosting R05 progress — 2026-09-13

## Result

R05 is complete for the Linux engine/adapter acceptance described in the execution plan. The last recorded task was R04; this continuation reviewed and completed the interrupted R05 implementation already present in the working tree. R06 is next. The plan's architecture and product decisions remain unchanged.

Endpoint decisions now share `engine/projects/endpoints.go`: browser bindings, local server bindings, public backend base, mount/strip policy, selected service identity, publication target, config revision and endpoint/publication generations. Local and Vercel environment-key destinations stay separate. Compatibility wrappers use the same topology validation. Public-bound builds require verified public health; local startup performs no publication even when named publishing preferences are saved.

Public health checks validate every resolved address before connecting, dial the vetted numeric addresses, preserve TLS verification/SNI/Host, disable redirects and ambient proxies, bound response bodies and deadlines, and commit only against the captured application/service/config/endpoint ownership. External health does not create or mark a local process healthy. Gateway health paths apply strip/preserve rules before probing; an unrelated frontend HTML response cannot stand in for a backend route outside the API mount.

Gateway publication policy separates site/API scope and keeps local routes available when public admission is revoked. Request admission captures host, scope, trusted scheme and runtime origins consistently. Temporary Vercel origins require explicit approval, a matching provider identity, durable journal state and current publication ownership. Candidate failure preserves the previous successful origin; replacement retires it. Changing or unlinking the provider link now revokes its journal-owned origins while preserving configured CORS, local access and publication.

Publication callbacks compare the captured generation and update endpoint state under one registry lock. A late callback from an old publication cannot replace or revoke the new endpoint in the same application run. Stop also prevents a late callback from reviving that publication. The complete connector reservation/readiness/retry flow remains R06.

## Regression failures repaired in this continuation

The existing focused gateway/projects/Vercel suite initially passed. Added tests then reproduced two missing boundaries before their fixes:

- Changing or unlinking a Vercel link left both its previous successful origin and current candidate origin admitted by the gateway.
- `FrontendBackendURL` accepted an external backend alongside a managed backend because its compatibility branch bypassed common topology validation.

Both tests now pass. Additional checks cover same-application publication replacement/stop, local startup with saved publishing settings, mapped health routes, and invalidation of a previously built Vercel artifact after public health changes. Interrupted Go formatting was completed and Wails models regenerated.

## Acceptance evidence

| R05 requirement | Evidence |
|---|---|
| Common resolver and topology matrix | `TestR05EndpointMatrix`, consumer/destination tests, compatibility validation regression |
| Loopback validation before pair startup | `TestR05RejectsPublicBindBeforePairStartup` |
| No provider work during local startup | Real frontend-only, backend-only and paired process fixtures with saved named publishing settings; no publication owner, generation, URL or event |
| SSR/browser distinction | Existing real SSR fixture and R05 server-only binding tests |
| Public address and transport safety | Local TLS fixtures for mixed private/reserved DNS, address pinning, fallback only to vetted addresses, SNI/Host, certificate rejection, redirects, body bounds and cancellation |
| Independent health and stale-result rejection | External health leaves local process state unchanged; failed public health revokes eligibility; canceled or replaced-service probes cannot attach |
| Health route mapping | Strip/preserve fixtures; paths outside `/api` or at `/api-other` are rejected before any HTTP request |
| Public API scope preserves local site | Gateway HTTP/preflight tests, exact prefix matching, local access after revocation, concurrent publication replacement tests |
| Exact CORS/WebSocket admission | Configured and temporary origin tests on both proxy routes; actual WebSocket handshake tests |
| Deployment origin ownership | Approval/persistence failures, mismatched identity, canceled/stale capability, restart revalidation, candidate failure, replacement, link-change/unlink revocation |
| Endpoint generation and artifact eligibility | Real static build with public destination binding; after public health invalidation/revalidation, the unchanged saved config cannot reuse the older artifact |
| Late publication callbacks | Old generation cannot attach CONNECTED/FAILED/DISCONNECTED to its replacement; stopped generation cannot revive |
| Lifecycle regression protection | Existing reused-port and sibling-recovery tests; 20 repetitions of stop-during-startup and publication ownership tests |

All provider-facing tests use local fixtures or trusted engine test records. No Cloudflare/Vercel resource was created, uploaded, published or deleted.

## Verification

From `localcloud/`:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/gateway ./engine/projects ./engine/vercel
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=120s ./engine/projects -run 'TestPublicationEndpoint|TestDeploymentOrigin|TestR05|TestCheckPublicBackend'
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=180s ./engine/projects -run '^TestApplicationStopDuringHealthCheckDoesNotResurrect$|^TestPublicationEndpointIgnoresSupersededGeneration$'
wails generate module
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r05-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r05-gateway-windows.test.exe ./engine/gateway
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r05-app-windows.test.exe .
wails build -tags webkit2_41
```

From `localcloud/frontend/`: `npm run typecheck` and `npm test` passed; all seven tests across three files passed. The Wails production build also compiled the frontend and generated `localcloud/build/bin/localcloud` successfully. Generated-model trailing whitespace was mechanically removed after generation; no DTO semantics were hand-edited. `git diff --check` passed.

The first sandboxed test attempt could not open local sockets (`operation not permitted`). The required checks were rerun with approved test permissions and passed. Wails emitted its existing nonfatal `Not found: time.Time` generation diagnostics; generation, TypeScript checks and the desktop build succeeded.

Windows checks are compilation only. No actual Windows filesystem/process/WebView execution or interactive Linux desktop session was performed in this continuation. Live provider and platform acceptance remain R14; previous missing-runtime restrictions remain as recorded in R01–R04.

## Files completed or integrated

- Resolver/config/snapshots: `engine/projects/endpoints.go`, `config.go`, `service_command.go`, `application.go`, `project.go`, `build.go`, `transactions.go`.
- Public health/publication/origins: `engine/projects/endpoint_probe.go`, `publishing.go`, `deployment_origins.go`.
- Gateway routing/admission: `engine/gateway/gateway.go`, `publication.go` and their tests.
- Shared public address validation: `engine/vercel/endpoint.go` and its tests.
- Adapter/generated DTO integration: `app_frontend.go`, `frontend/wailsjs/go/models.ts`.
- New/extended R05 tests: `engine/projects/endpoints_test.go`, `endpoint_probe_test.go`, `publishing_health_test.go`, `deployment_origins_test.go`, `r05_integration_test.go`.

The working tree already contained substantial tracked and untracked implementation work. It was preserved; this report identifies the integrated R05 surface rather than claiming every listed line was authored in this continuation.

## Next task

R06: common Cloudflare instance reservation, connector discovery/registration/public-health readiness, bounded independent publication start/stop/retry, verified connector installation and the direct-public-backend-before-frontend startup sequence. Preserve R05's endpoint generation, public scope, exact-origin ownership and test gates when wiring those lifecycle paths. R07 then connects the approved-origin helpers to read-only Vercel preparation and durable deployment recovery.
