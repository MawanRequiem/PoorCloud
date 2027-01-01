# Flexible hosting R00 progress — 2026-09-13

## Result

R00 is complete. The interrupted rooted staging implementation now has its missing unexported ownership boundary and static artifact store. The store activates only staged origins whose actual storage root matches the store, clones owned metadata, serves through rooted opens, supports staged discard and close, and keeps the generated artifact directory as the immutable snapshot.

No public static integration was enabled by this task, and no Windows filesystem behavior was executed.

## Changes

- `localcloud/engine/process/artifact.go`
- `localcloud/engine/process/artifact_fs.go`
- `localcloud/engine/process/artifact_flags_unix.go`
- `localcloud/engine/process/artifact_flags_other.go`
- `localcloud/engine/process/artifact_store.go` (new)
- `localcloud/engine/process/artifact_test.go`

## Verification

From `localcloud/`:

```sh
GOCACHE=/tmp/poorcloud-gocache go test -run '^$' ./engine/process
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 ./engine/process
GOCACHE=/tmp/poorcloud-gocache go test -run '^$' ./engine/process ./engine/gateway ./engine/projects .
```

Results: all commands passed. The focused process suite retained the existing staging and SPA tests and added rejection of forged metadata, activation from another storage root, post-staging metadata tampering, and staged discard cleanup.

## Remaining restriction

R01 still must prove artifact leases, precise lifetime transitions, rooted traversal races, cancellation, all HTTP edge cases, and Windows-specific reparse/open/cleanup behavior.
