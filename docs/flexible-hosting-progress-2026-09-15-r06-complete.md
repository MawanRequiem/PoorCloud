# Flexible hosting R06 completion — 2026-09-15

## Scope and result

R06's Linux implementation gate is complete. This continuation finishes the explicit publication operation and desktop controls, the static frontend/public backend sequence, and local acceptance with the pinned Linux cloudflared binary. Earlier R06 reports retain recovery, endpoint ownership, stale-artifact and verified-resource-removal evidence. This is not completion of R10–R14, the entire frontend/settings redesign, or live provider acceptance.

## Engine and adapter changes

1. Added `PublishApplicationOperation(projectID, expectedRevision)` through the project engine and Wails adapter. It reserves project admission synchronously, rejects stale configuration, disabled/active publishing and stopping applications, and returns a pollable/cancellable operation. Completion waits for the current publication's verified connected state. Publishing an already running or partial application preserves its application/service run IDs; missing backend health fails explicitly. The compatibility retry path also takes publication admission.
2. Kept `StartApplication` and its operation API local-only. Application lifetime now derives from the app root context. Startup operation cancellation temporarily cancels its new run; terminal operation cleanup no longer stops a successfully started application. Snapshot reads in application/service operation admission no longer read a registry pointer after unlocking.
3. Fixed a stop/admission race exposed by the new operation boundary. Stop cancels the startup/publication owner, waits for that owner's admission to drain, and then cleans up. It no longer returns a conflict after setting `stopDone`, which previously stranded subsequent stop/removal calls. Publication cancellation uses captured run/generation identity, so an old owner cannot stop its replacement.
4. Extended public-backend startup to static frontends. The build uses the existing build admission, command compiler, endpoint snapshot and immutable artifact store. It starts only after public readiness. It cancels when the application/publication stops or changes. Preview activation validates artifact/configuration/endpoint identity again. Build failure preserves the backend/publication and reports partial. A gateway-scoped API creates the backend gateway route before public health; frontend startup/activation follows verification. Direct mode creates the local frontend gateway afterward.
5. Corrected standalone website readiness to use the owned web/frontend service's health, instead of permanently reporting unknown backend health. Static website publication uses the actual gateway listener. Standalone static websites use the existing Build and preview action before Publish website; the UI states and enforces that prerequisite.
6. Added `InstallConnectorOperation()` using the existing operation manager and one global connector-install admission. Settings can cancel it and recover its operation ID after remount. Installation still uses the bounded, digest-verified installer and active-version protection. The legacy synchronous adapter remains for compatibility.

## Desktop changes

- Project detail separates **Start locally**, **Publish API / Publish website**, **Cancel publication**, and **Stop publishing**. It explains startup work and the distinction between canceling initial startup and stopping public ingress while retaining local services.
- Publication progress/error state comes from the engine operation. The current operation ID is retained in session storage and polled after remount. Failed/stale operations are shown as errors rather than successful deployment messages.
- Settings exposes cancellable connector installation, retained across remount. Existing styles are reused; no new design system or dependencies were added.
- Wails regenerated the JavaScript bridge, TypeScript signatures and models from the Go adapters. Generated trailing whitespace was normalized afterward. Existing generator `time.Time` notices did not prevent compilation/typechecking.

## Selected connector acceptance

The official Linux amd64 asset was downloaded separately to `/tmp/poorcloud-cloudflared-2024.8.3`. Its SHA-256 matched the existing catalog:

```text
a0a4c5ea9df1aab96e3dfc41e63d9ee93afff03cc1690cde89f228aa8891f4ea
cloudflared version 2024.8.3 (built 2024-08-22-1348 UTC)
```

`TestSelectedCloudflaredBinaryInstallation` served those bytes through a local HTTP fixture, then exercised the production staged download/digest/version/activation path in temporary storage. It ran the installed binary's `tunnel --config … ingress validate` against a named-host/loopback-origin/catch-all configuration. It made no live tunnel or provider-resource request. The test is opt-in through `POORCLOUD_ACCEPT_CLOUDFLARED`; without that variable it is explicitly skipped, not counted as real-binary acceptance.

The registration message and structured fields were checked against [connection/observer.go at tag 2024.8.3](https://github.com/cloudflare/cloudflared/blob/2024.8.3/connection/observer.go). Text and JSON format fixtures are constructed from that contract; they are not a captured live edge session. Startup probes the selected executable and rejects versions outside the reviewed pinned contract. Connector execution and version probes use a minimal environment instead of inheriting provider credentials. Download provenance remains the [official 2024.8.3 release](https://github.com/cloudflare/cloudflared/releases/tag/2024.8.3).

## Verification

Final checks passed from `localcloud/`:

```sh
POORCLOUD_ACCEPT_CLOUDFLARED=/tmp/poorcloud-cloudflared-2024.8.3 GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-complete-projects.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-complete-tunnel.exe ./engine/tunnel
GOCACHE=/tmp/poorcloud-gocache wails build -tags webkit2_41
npm --prefix frontend run typecheck
npm --prefix frontend test
git diff --check
```

The Wails build compiled the frontend and produced `localcloud/build/bin/localcloud`. The final full Go race suite passed, including the opt-in real connector test. Twelve React tests passed. Windows checks are compilation only. The stop/cancel tests were also repeated three times after the admission fix. One overlapping intermediate test run encountered a port collision; the final full suite ran without another Go test suite competing for fixture ports.

| Boundary | Evidence |
|---|---|
| Explicit publication | `TestPublicBackendFrontendStartupSequence`: process/static FE, direct/gateway API, frontend/build failure, publication failure, stop and operation cancellation, duplicate admission |
| Independent lifetime | Same fixture verifies completed-operation cancellation and StopPublishing leave local services available; republishing preserves app/frontend run IDs; old generation cleanup cannot stop replacement |
| Standalone website | `TestStandaloneWebsitePublication`: process FE and real immutable static preview both reach public readiness and retain local serving after StopPublishing |
| Adapter rejection | R04 Wails adapter fixture additionally checks stale revision and disabled publication before starting any public work |
| Connector compatibility | `TestSelectedCloudflaredBinaryInstallation`, `TestPinnedRegistrationFormat`, `TestSelectedConnectorRejectsUnknownVersion`; existing mismatch, truncation, redirect, cancel and active-version installer tests remain in the full suite |
| Desktop controls | Publication tests cover explicit revision forwarding, operation recovery, cancellation, stop, disabled publishing and errors; Settings test covers install-operation recovery/cancellation |

## Remaining work outside this gate

1. R14 still requires authenticated live Cloudflare and Vercel flows, actual edge registration, named SSE, Windows execution and interactive desktop acceptance. No live resources were created/deleted in this continuation, and no live website was published.
2. R12 still owns the complete import/service editor/settings journey. These publication controls do not make the entire frontend or all settings complete. Standalone static publishing currently requires Build and preview first.
3. Resume R10 with the execution plan's required FrankenPHP catalog provenance/configuration checks, then implement PHP/Laravel hosting. R11–R13 retain their existing open checkboxes. Do not treat compilation-only Windows checks or existing R09 reports as real FrankenPHP acceptance.
