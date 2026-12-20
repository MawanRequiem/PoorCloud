# Flexible hosting R06 review and repairs — 2026-09-14

## Result

R06 is reopened, with the repairs below verified. It does not yet satisfy every acceptance case in section 8 of the execution plan. The 2026-09-13 R06 report overstated readiness and installer coverage; its completion statement must not be used to skip the remaining work. R07–R09 source and reports already exist, but their completion claims were not comprehensively re-audited here. R10 remains unimplemented.

The execution plan's product decisions and task requirements are unchanged. Section 17 requires repairing incomplete prerequisites before continuing dependent adapters.

## Confirmed defects repaired

1. **Local startup could publish.** A frontend with a tunnel backend and API publication target entered the publishing sequence from `StartApplication`. Added a regression test that initially failed with `API tunnel publication failed`, proving that local startup had reached publishing. Local startup now returns the explicit `Publish API` prerequisite before creating the application run or starting services. The existing explicitly named `LegacyStartApplicationAndPublish` action retains access to the sequence and does not create a second publication when the sequence already owns one.
2. **Tunnel URL data race.** The initial race suite reproduced an unlocked URL read during reconnect versus `StopTunnelForProject`. Reconnect and terminal callback values now come from synchronized state; reconnect clears prior URL, registration and public-health readiness flags.
3. **Stale readiness could promote a replacement.** `MarkPublicReadyForProject` now requires an exact publication generation, current URL and registered/connected state. Generation zero no longer bypasses ownership. Added tests for old URL, wrong generation and reconnecting state.
4. **An old health callback could stop a newer publication.** Added `StopTunnelForGeneration` and used it from health-failure cleanup and `StopPublishing`. The stop path retains an unfinished connector reservation after its bounded wait, so timeout cannot admit a replacement while the old child is still being reaped.
5. **Real connector installations would fail checksum verification.** All three checked-in cloudflared digests differed from the publisher's values. Corrected Linux amd64/arm64 and Windows amd64 values against the [official 2024.8.3 release checksum table](https://github.com/cloudflare/cloudflared/releases/tag/2024.8.3). The pinned release version is unchanged; this comparison is provenance verification, not live binary acceptance.
6. **Failed version verification damaged the installed executable.** The installer now verifies the staged executable before activation, bounds retained probe output to 64 KiB, uses a minimal environment and bounds pipe waiting. A wrong-version fixture proves the previous active executable remains byte-for-byte intact. An empty checksum cannot bypass digest verification.
7. **Installation could race connector reservation.** Activation and reservation now share a short synchronization boundary; downloads and probes remain outside it. Unfinished reservations and registered connectors count as active. Failed replacement no longer deletes an installed executable as a Windows fallback.
8. **Download policy was too broad.** Replaced wildcard AWS/GitHubusercontent acceptance with explicit release hosts, including `release-assets.githubusercontent.com`. Initial and redirected destinations require HTTPS/default port and reject credentials/fragments. Redirect policy also applies when tests inject an HTTP transport. Loopback HTTP is confined to the private fixture option.
9. **Baseline verification found two additional failures.** Fixed an unused/missing import in the existing unfinished Docker `compose.go`. Fixed the runtime installer adapter mutating the same operation pointer it returned to the caller; completion events now own a separate value. Added an assertion that the returned admission snapshot remains unchanged after installation.

## Verification

Executed from `localcloud/`, using escalation for local fixture sockets because the sandbox denies listeners:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/tunnel ./engine/projects ./engine/runtimes
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=90s ./engine/tunnel -run 'TestTunnelReconnectionAttempts|TestPublicReadinessRejectsStaleURLAndReconnect|TestStopTunnelGenerationPreservesReplacement|TestInstallCloudflaredProbeFailurePreservesActiveBinary'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-review-tunnel.exe ./engine/tunnel
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-review-projects.exe ./engine/projects
git diff --check
```

Final results: all commands passed. The Docker package compiles but has no tests; that is not R11 acceptance. Windows was compile-only. No real connector download/execution, live provider mutation, Windows execution, desktop UI exercise or PHP/Laravel acceptance was performed. No Wails method signature changed, so these repairs do not require binding regeneration.

## Exact continuation point

Continue R06 before declaring its gate complete or moving to dependent work:

1. Consolidate the connector/public-health readiness budget. `startCloudflaredProcess` currently creates a fresh 60-second registration timeout per attempt; `promotePublicationAfterHealth` makes one separate public probe. Implement the plan's overall readiness deadline and bounded public-health retries, with fixtures for transient failure, timeout, cancellation and connector exit.
2. Finish named connector recovery and worker ownership in `tunnel_api.go`. The current named path has separate registration and exit goroutines and no owned restart/backoff loop. Prove cancellation/exit cannot produce late registration, await output drains, preserve terminal diagnostics and test stop during backoff. Temporary reconnect cancellation also needs explicit public-probe ownership for each attempt, not just the application publication generation.
3. Exercise reconnect endpoint revocation against the actual project/gateway owner: old-host rejection, endpoint generation changes and stale artifact rejection. Verify the explicit public-backend-before-frontend sequence and partial-failure behavior with controlled connector and pinned public-health I/O fixtures; the local-start regression test does not prove that sequence succeeds.
4. Audit named-resource removal end to end against R06's account/hostname/ownership requirements, including pre-existing unrelated resources. Do not infer this acceptance from syntax validation of resource IDs.
5. Add actual selected-version registration fixtures and verify installer success/cancel/truncation/active-version behavior with the corrected catalog. The existing mock executable tests do not establish support for a real selected cloudflared version.
6. Re-run relevant checks, then update R06's status only with evidence for those cases. Before R10, independently verify the R09 FrankenPHP entry's actual asset, checksum, layout and supported directives; its current mock installer tests are not actual PHP runtime acceptance. Follow R10's existing sequence and platform gate without enabling unsupported controls.

Do not claim R06, R10, R11 or the full hosting plan complete from this repair pass.
