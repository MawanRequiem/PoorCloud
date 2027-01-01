# Flexible hosting R01 progress — 2026-09-13

## Result

R01 is complete on Linux. Artifact staging and serving now use pinned rooted handles, bounded traversal/copy quotas, deterministic inspect/open barriers, idempotent artifact leases, retirement-safe replacement/close, content-ID deduplication, rooted startup cleanup guarded by ownership receipts, and the specified static HTTP behavior.

The ART-01 through ART-12 acceptance cases are implemented in the artifact test files. Linux symlink, FIFO, cancellation, lease, HTTP, quota, and portable-path cases pass under the race detector. Windows static capability remains explicitly unavailable until actual Windows reparse-point, open, and cleanup tests run on a Windows host.

## Changes

- `localcloud/engine/process/artifact.go`
- `localcloud/engine/process/artifact_fs.go`
- `localcloud/engine/process/artifact_store.go`
- `localcloud/engine/process/artifact_security_test.go` (new)
- `localcloud/engine/process/artifact_security_unix_test.go` (new)
- `localcloud/engine/process/artifact_lifetime_test.go` (new)
- `localcloud/engine/process/artifact_test.go`

## Verification

From `localcloud/`:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/process
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/...
GOCACHE=/tmp/poorcloud-gocache go vet ./engine/...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=180s ./engine/projects -run '^TestApplicationStopDuringHealthCheckDoesNotResurrect$'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
```

From the repository root:

```sh
git diff --check
```

Results: every listed command passed. Windows checks were compilation only; no Windows filesystem or desktop execution was performed. No provider or public static deployment was performed.

## Next task

R02: close the schema v3, operation, ownership, and service-secret model gaps.
