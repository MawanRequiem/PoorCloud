# Flexible hosting R06 connector recovery — 2026-09-14

## Result

Named connector process restart/backoff and gateway suspension during recovery are implemented and tested. This advances the [readiness continuation](flexible-hosting-progress-2026-09-14-r06-readiness.md). R06 remains in progress because the complete frontend/publication sequence, resource-removal checks and selected-binary acceptance have not yet passed their gates. R10 has not started.

## Changes

1. Extracted the existing reserved connector retry loop and process-attempt runner in `engine/tunnel/tunnel.go` so temporary and named publications share cancellation, bounded attempts, jittered exponential backoff, readiness budgets, output readers and terminal diagnostics. This removes the separate named registration/exit workers rather than adding another lifecycle owner.
2. Named provisioning runs once. Child retries retain the same `TunnelInstance`, publication generation, ingress config, credential file and provider IDs. They do not invoke Cloudflare resource creation or lookups again. Connector process startup failures are reported through the asynchronous lifecycle events and retried within the same reservation.
3. Retry exhaustion stops after five attempts; delay grows to at most sixteen seconds plus less than 500 ms jitter and is capped by the remaining readiness budget. Cancellation interrupts backoff and prevents another attempt. An internal wait function is the clock boundary for deterministic exhaustion/cancellation tests; it is not exposed through Wails.
4. The reserved owner releases credential/config files only after the attempt loop and process/output cleanup finish. Each named publication now gets a private temporary config filename. A tunnel-ID-derived shared config filename could otherwise be overwritten or deleted by a different publication.
5. Added generation-checked gateway suspension for reconnects. The old public host and deployment origins are removed immediately, while local routes remain available. The project clears its verified public endpoint and increments endpoint generation. A new discovery can attach the replacement host under the same live publication generation; stopping publication still permanently revokes that generation.

## Verification

Executed from `localcloud/`, with escalation for local fixture sockets:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/tunnel ./engine/projects ./engine/runtimes
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=5 -timeout=90s ./engine/tunnel -run 'TestNamedConnectorRecovers|TestConnectorRetryExhaustion|TestNamedPublicationsOwnDistinct'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-recovery-tunnel.exe ./engine/tunnel
git diff --check
```

The full race suite, vet, repeated recovery/cleanup tests, Windows compilation and diff check passed. The full suite preceded addition of the final config-isolation test; that new test subsequently passed in the five-run focused suite. An initial gateway assertion expected HTTP 403; it was corrected to the gateway's established HTTP 421 host-rejection contract, without changing that behavior.

| Test | Evidence |
|---|---|
| `TestNamedConnectorRecoversWithoutProvisioningAgain` | Real fixture child fails once, second child registers; reservation and provider IDs remain the same; fixture HTTP client receives zero provisioning calls; owned files survive retry and disappear on stop |
| `TestConnectorRetryExhaustionAndStopDuringBackoff` | Five failed attempts and four bounded waits; retained terminal error; cancellation during first wait admits no second attempt and completes cleanup |
| `TestNamedPublicationsOwnDistinctConfigFiles` | Two publication owners referencing one fixture tunnel ID receive distinct configs; stopping one preserves the other's file |
| `TestReconnectSuspendsPublicHostAndPreservesLocalGateway` | Real gateway rejects old host during backoff and after replacement, serves local requests, admits replacement host, increments endpoint generation and rejects a stopped generation's callback |

The recovery fixture completes the engine readiness capability directly; it proves connector ownership and retries, not live Cloudflare public health. Public-health HTTP retry tests from the preceding report remain in the full suite. Windows is compile-only; POSIX fixtures are not Windows runtime acceptance. No live provider resources were created or deleted. Docker still has no tests and is not accepted as complete.

## Exact next work

1. Add the full explicit API-publication-before-frontend success and failure fixtures, including frontend failure preserving a healthy backend/tunnel and publication failure never supplying a loopback substitute. Check startup cancellation and partial-state cleanup.
2. Complete reconnect artifact-staleness acceptance through an actual public-bound build/preview or deployment preparation, beyond the endpoint-generation and host-routing assertions now covered.
3. Audit/test named resource removal with exact account, hostname, IDs and persisted ownership; retain unrelated resources. Inspect both `app_projects.go` and the Cloudflare client boundary before enabling destructive operations.
4. Verify actual selected-version registration fixtures and the remaining real connector installer cases using the corrected release checksums. Existing shell fixtures do not establish actual connector-version compatibility.
5. Re-run the relevant gates before marking R06 complete. Before R10, verify the R09 FrankenPHP catalog entry's real asset provenance, layout and supported configuration directives, then execute the existing R10 plan without enabling unsupported capabilities.
