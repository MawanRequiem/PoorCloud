# Flexible hosting R06 frontend/publication integration — 2026-09-15

**Historical checkpoint:** the remaining implementation below was subsequently addressed by the [R06 completion continuation](flexible-hosting-progress-2026-09-15-r06-complete.md). Use that report and the execution plan for the current status.

## Result

The process-frontend/public-backend startup sequence now has real child-process and HTTP integration coverage. Cancellation no longer leaves that sequence waiting for publication readiness after publication has stopped. Reconnection invalidates an actual immutable frontend artifact. Explicit named-resource removal now checks remote identity before deleting anything. R06 remains in progress; this report does not mark the desktop journey, R10 or live provider acceptance complete.

## Implementation

1. `engine/projects/publication_integration_test.go` starts a real backend child, gates public HTTPS health, and proves that the frontend and local gateway start only after the required public endpoint is verified. The frontend receives `https://api.example.com`, not a loopback substitute. Provider HTTP and public-health I/O use private fixture boundaries; no test-only Wails option was added.
2. The same sequence covers frontend failure, missing connector, StopPublishing and StopApplication. Frontend failure preserves the healthy backend/API publication and reports partial. Publication failure never starts the frontend. Stopping publication during the public probe now interrupts startup promptly: `application.go` checks the captured publication generation, cancellation owner and stopped state while waiting and before resolving frontend bindings. It resolves the actual endpoint snapshot instead of fabricating verified health.
3. The reconnect test builds a real immutable static artifact, replaces the published endpoint, verifies the replacement through the HTTPS fixture, and rejects Vercel deployment preparation with the old artifact. Configuration revision and build record stay unchanged; endpoint generation changes. This verifies staleness admission before provider access, not a real Vercel upload.
4. `engine/tunnel/remove_owned.go` verifies tunnel ID/account and, for owned DNS, zone ID/account and record ID/hostname/CNAME target. All identity reads precede deletion. Redirects, oversized responses and provider rejection fail closed. Missing resources allow idempotent cleanup. A failed DNS deletion prevents the subsequent tunnel deletion. Only persisted owned resources are eligible.
5. `app_projects.go` holds project admission during explicit removal and requires a stopped/idle application, including rejection of partial runs. It clears local resource references only after the verified provider operation succeeds. StopPublishing continues to preserve remote resources.
6. Named creation and deletion now use `/accounts/{account_id}/cfd_tunnel`; creation explicitly selects `config_src: "local"`, matching the existing local ingress configuration. The fixture validates this request contract.

## Provider contract references

Checked against official documentation on 2026-09-15:

- [Create a Cloudflare Tunnel](https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/create/): `cfd_tunnel` resource and local configuration source.
- [Get a Cloudflare Tunnel](https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/get/): tunnel ID and `account_tag` identity.
- [Cloudflare Tunnel API](https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/): deletion resource path.
- [DNS record details](https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/get/): record ID, name, type and target.

During initial fixture development, settings correctly stripped supplied server-owned provider IDs; a dummy-token request consequently reached Cloudflare and returned 404. Final fixtures explicitly seed prior provisioning state through the internal transaction and inject a loopback provider client. No live resources were created or deleted. This is not authenticated provider acceptance.

## Verification

Passed from `localcloud/`, with escalation for local fixture sockets:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=5 -timeout=90s ./engine/projects ./engine/tunnel -run 'TestPublicBackendFrontendStartupSequence|TestPublicationReconnectRejectsPreviouslyBuiltStaticFrontend|TestOwnedResourceRemovalVerifiesRemoteIdentityBeforeDeletion'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-integration-projects.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r06-integration-tunnel.exe ./engine/tunnel
git diff --check
```

The full Go race suite and vet passed. The three new integration groups passed five consecutive runs. Windows checks compile only; POSIX child fixtures do not prove Windows execution. No React changes or Wails signatures changed in this continuation, so bindings were not regenerated. Frontend tests, a desktop build and interactive desktop acceptance were not run in this continuation. Connector registration uses a controlled child fixture rather than the selected real cloudflared executable.

## Exact continuation order

1. Finish the R06 explicit publication adapter/operation boundary before claiming the frontend journey works. `StartApplication` and `StartApplicationOperation` must remain local-only. The combined engine helper currently exists as `LegacyStartApplicationAndPublish`; the desktop does not expose an equivalent explicit Publish API action. `RetryPublishing` requires a running, healthy application and cannot substitute for starting a stopped public-backend/frontend pair. Inspect operation ownership and revision checks before adding a boundary; success must mean current-generation public readiness, not merely launching an asynchronous connector. Cancellation and stale completion must affect only the admitted owner. Cover stopped startup, running publication without replacing the application run, partial-state recovery, duplicate requests and cancellation with adapter/engine tests. Regenerate bindings after any exported method change.
2. Add the separate static-frontend prerequisite acceptance required by R06 item 12. The new success sequence uses a process frontend. The reconnect artifact test does not prove backend → publication → endpoint capture → static build → gateway startup. Inspect the existing build owner and artifact leases before implementing that sequence; do not bypass build admission or persist runtime URLs as configuration.
3. Verify actual selected-version cloudflared registration output and installer acceptance with the reviewed pinned binary. Preserve digest-before-execution, bounded downloads, redirects, cancellation and live-version protection. Shell fixtures do not establish binary compatibility. Keep unsupported platform cases explicit.
4. Reassess the complete R06 gate and its earlier reports before changing its checkbox. Re-run relevant focused checks after implementation, then the full integration checks once. Preserve the owned/unowned removal tests and avoid live deletion without explicit authorization.
5. Continue R10 in dependency order after the R06 gate: first verify the R09 FrankenPHP catalog asset provenance, layout and supported directives, then implement the existing R10 instructions. R12 owns the complete import/editor/settings/publication UI journey; no UI control should advertise a capability whose engine gate is missing. R14 retains live provider and actual platform acceptance.
