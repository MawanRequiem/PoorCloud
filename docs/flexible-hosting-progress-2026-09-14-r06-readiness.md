# Flexible hosting R06 readiness continuation — 2026-09-14

## Result

Implemented the shared readiness deadline, attempt-specific public-probe ownership, bounded health retries, provisioning cancellation, output-drain joining and named-exit diagnostic retention. R06 remains in progress; named automatic restart/backoff and the remaining integration acceptance cases are not complete. This report advances the continuation point in the earlier [R06 review](flexible-hosting-progress-2026-09-14-r06-review.md).

## Implementation

- `engine/tunnel/public_readiness.go` owns a 60-second readiness deadline established at reservation. Failed temporary attempts retain that deadline across backoff and registration; a previously healthy publication receives a new recovery budget. Registration alone does not extend readiness or permit an indefinitely unverified connector.
- An engine-only `PublicReadinessProbe` captures one connector attempt's context and URL. Completion checks that exact context and current state, so an old probe cannot promote a newer attempt even when the public hostname is unchanged. Connector exit and replacement cancel the probe context.
- `promotePublicationAfterHealth` captures this capability before starting its worker. Public health retries start at 250 ms and increase to a maximum two-second delay within the shared deadline. Each attempt still uses the existing DNS-pinned HTTPS probe and its request/body limits. The health worker no longer stops a publication by project ID or generation after a failed request; the connector owner handles timeout/exit.
- Both connector paths now enforce public-health readiness after registration. Once the probe completes, a healthy process may continue beyond the startup deadline. Temporary retries stop spawning after the shared deadline and bound backoff to its remaining time.
- Named tunnel creation, zone lookup and DNS creation now use the publication readiness context. Previously those calls used the caller's parent context, allowing a request to survive cancellation of the reserved publication. Expired readiness is checked before spawning the named connector.
- Connector workers join stdout/stderr readers before finishing cleanup. Named process-exit cleanup cancels and joins the registration worker before releasing the instance, preventing registration callbacks after cleanup completes.
- Named unexpected exit retains a terminal diagnostic in the manager instead of merely printing the error and dropping it when removing the instance. Explicit cancellation does not fabricate an unexpected-exit failure.

No public Wails method signature or configuration schema changed. The plan's architecture and scope are unchanged.

## Acceptance tests added

| Test | Boundary exercised |
|---|---|
| `TestReadinessAttemptsShareDeadlineAndRejectOldProbe` | Failed retry does not renew the deadline; old probe cannot promote a replacement at the same URL; healthy publication gets a recovery budget |
| `TestReadinessUsesReservationDeadline` | An expired reservation cannot obtain another startup budget |
| `TestConnectorRegistrationDoesNotExtendPublicReadinessDeadline` | Real fixture child emits URL and registration but never becomes publicly healthy; it is killed/reaped at the existing deadline |
| `TestStopNamedPublicationCancelsProvisioningRequest` | Stop cancels an in-flight fixture HTTP provisioning request |
| `TestNamedConnectorExitPreservesDiagnostic` | Unexpected named child exit retains an actionable error after cleanup |
| `TestPublicHealthRetriesTransientFailure` | Initial public-health failure can recover within the deadline |
| `TestPublicHealthCancellationStopsRetries` | Cancellation discards even a concurrent successful result and prevents further checks |

## Verification

From `localcloud/`, using escalation for local fixture listeners:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/tunnel ./engine/projects ./engine/runtimes
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=90s ./engine/tunnel -run 'TestReadiness|TestConnectorRegistrationDoesNotExtend|TestStopNamedPublicationCancels|TestNamedConnectorExitPreserves'
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-readiness-tunnel.exe ./engine/tunnel
git diff --check
```

All listed commands passed, including the final full race suite after the named-exit diagnostic change and 20 repetitions of the focused tunnel tests. Windows remains compile-only; POSIX child fixtures do not establish Windows process acceptance. No live provider resources or real connector download were used. Docker still reports no test files and is not accepted as implemented.

## Exact next work

1. Finish named connector automatic restart/backoff without repeating remote provisioning. Retain the reserved publication and owned configuration/credentials across attempts, cancel the previous attempt's probes, and use the shared recovery budget. Add success-after-restart, exhausted-retries and stop-during-backoff fixtures. Do not claim `cloudflared`'s internal network reconnection alone proves recovery from child-process exit.
2. Prove temporary host replacement and stale-artifact rejection through the project/gateway owner. Include gateway access during reconnect and reject old hosts as required by R06. The new capability tests prove probe ownership, not the entire routing lifecycle.
3. Complete the explicit API-publication-before-frontend success and rollback fixtures, including frontend failure preserving the healthy backend/tunnel.
4. Audit and test named-resource removal against exact ownership/account/hostname requirements; retain unrelated resources.
5. Validate registration fixtures against the corrected selected binary and complete the remaining installer acceptance cases. Then repeat the relevant full checks and update R06 only when its gate passes.
6. Before beginning R10, verify R09's actual FrankenPHP catalog provenance, layout and supported configuration directives. Follow the existing R10 instructions and real PHP/Laravel platform gate.
