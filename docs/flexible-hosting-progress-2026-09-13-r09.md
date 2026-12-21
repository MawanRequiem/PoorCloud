# Flexible hosting R09 progress — 2026-09-13

## Result

R09 is complete for the Linux engine/adapter acceptance described in the execution plan. The previous recorded task was R08; this continuation implemented and verified the R09 checked-in runtime catalog, system candidate discovery, streaming verified download, safe archive extraction with traversal and symlink guards, atomic receipt activation, runtime leases, lifecycle removal guards, command compilation integration, and Wails desktop bindings. R10 is next. The plan's architecture, security constraints, and product decisions remain unchanged.

### Key Implementations

1. **Checked-In Immutable Catalog (`engine/runtimes/catalog.go`):**
   - Implemented immutable `StaticCatalog` declaring verified runtime distributions for Node.js (v20.18.0 LTS), Bun (v1.1.29), Go (1.23.1), FrankenPHP (v1.2.5), and Astral Python Standalone (3.12.7 `install_only_stripped`) across Linux amd64, Linux arm64, and Windows amd64.
   - Every entry defines exact HTTPS URL, allowed redirect hosts, compressed/extracted byte ceilings, max entry count, publisher-verified SHA-256 digest, relative executable paths, probe argv, and expected version regex. Missing platform assets (e.g. FrankenPHP on Windows) are marked unavailable.
   - `LookupCatalog(id)` and `entry.IsSupportedOnHost()` validate runtime identity and platform match.

2. **System Candidate Discovery (`engine/runtimes/discovery.go`):**
   - Implemented `ListRuntimeCandidates(ctx)`: probes system PATH for `node`, `bun`, `go`, `python`, `php`, and `frankenphp`.
   - Executes bounded version probes (`--version`, `-v`) with 2-second timeouts and scrubbed environment (no tokens or repository scripts). Discovery never installs, modifies PATH, or writes shell profiles.

3. **Bounded Streaming Download & Verification (`engine/runtimes/download.go`):**
   - Implemented `DownloadAndVerifyArchive`: enforces HTTPS, allowlisted redirect hosts, max 3 redirects, and credential scrubbing across redirects.
   - Streams directly into private staging file while hashing SHA-256 via 32KB buffers; enforces `entry.MaxCompressedBytes` ceiling and handles truncated downloads.
   - Up to 3 retries on transport failure with backoff.

4. **Hardened Archive Extraction (`engine/runtimes/extract.go`):**
   - Implemented `ExtractArchive`: extracts `tar.gz`, `zip`, and raw `binary` into isolated staging directories.
   - Enforces limits: total extracted bytes ≤ `entry.MaxExtractedBytes`, file count ≤ `entry.MaxFileCount`, per-entry limit, path depth ≤ 32, total time ≤ 60s.
   - Rejects: absolute paths, path traversal (`..`), Windows ADS/drive letters (`:`), device files, FIFOs, sockets, setuid/setgid bits.
   - Strips top-level directory components cleanly (`entry.StripComponents`).
   - Symlink safety: collects symlinks during first pass, validates internal relative link containment within the extraction directory, and creates symlinks last.

5. **Manager, Activation & Leases (`engine/runtimes/manager.go`):**
   - Implemented `Manager`: coordinates installation rooted under `<appDataDir>/runtimes`.
   - Single-flight lock per catalog ID prevents race conditions on concurrent install requests.
   - `InstallRuntime`: downloads to `.stage-*`, extracts, validates executables, executes scrubbed version probe against `entry.ExpectedVersionPattern`, writes `localcloud-runtime.json` receipt, and atomically activates the directory.
   - Second calls return existing validated receipts immediately without re-downloading.
   - `AcquireRuntimeLease(catalogID)`: tracks active leases for running processes/commands.
   - `RemoveManagedRuntime(catalogID)`: rejects removal if active leases exist (`in use (... active leases)`).
   - `CleanIncompleteStages()` cleans orphaned `.stage-*` directories left by crashes or cancellations on startup.
   - Exposed `GetDefaultManager()` and `SetDefaultManagerForTesting()`.

6. **Service Command Integration (`engine/projects/service_command.go`):**
   - Updated `ResolveServiceRuntime`: when `RuntimeSelection.Source == RuntimeSourceManaged`, acquires a lease on the selected catalog ID via `GetDefaultManager()`.
   - Fails with `runtime_missing: managed runtime <catalogID> is not installed; install it or select the system runtime` without silently falling back to system PATH.
   - Resolves managed executable and package manager (e.g. `npm-cli.js` on Windows with `node.exe`).

7. **Wails Desktop Bindings (`localcloud/app_runtimes.go`):**
   - Bound `ListRuntimeCatalog`, `ListRuntimeCandidates`, `InstallRuntime`, and `RemoveManagedRuntime`.
   - `InstallRuntime` executes asynchronously under global operation state, emitting `runtime-operation` events to the UI.

## Acceptance evidence

| R09 requirement | Evidence |
|---|---|
| Checked-in catalog integrity & host matching | `TestCatalogLookupAndHostSupport` in `engine/runtimes/runtimes_test.go` |
| Version probe output regex validation | `TestCatalogValidateProbeOutput` in `runtimes_test.go` |
| System candidate discovery without PATH changes | `TestSystemCandidateDiscovery` in `runtimes_test.go` |
| Checksum mismatch rejection | `TestDownloadChecksumMismatch` in `runtimes_test.go` |
| Truncated download rejection | `TestDownloadTruncation` in `runtimes_test.go` |
| Compressed byte ceiling enforcement | `TestDownloadByteCeilingExceeded` in `runtimes_test.go` |
| Redirect host allowlist & hop limit | `TestDownloadRedirectAllowlist` in `runtimes_test.go` |
| Context cancellation cleanup | `TestDownloadContextCancellation` in `runtimes_test.go` |
| Archive path traversal rejection | `TestArchiveExtractionTraversalGuard` in `runtimes_test.go` |
| Archive symlink escape rejection | `TestArchiveExtractionSymlinkEscapeGuard` in `runtimes_test.go` |
| Decompression bomb / budget rejection | `TestArchiveDecompressionBombGuard` in `runtimes_test.go` |
| Install lifecycle, probe verification & atomic activation | `TestManagerInstallLifecycleAndActivation` in `runtimes_test.go` |
| Probe failure aborts install without leaving active dir | `TestManagerProbeFailureAbortsInstallation` in `runtimes_test.go` |
| Concurrent same-ID single-flight installs | `TestConcurrentSameIDInstalls` in `runtimes_test.go` |
| Lease acquisition & in-use removal rejection | `TestManagerInstallLifecycleAndActivation`, `TestR09ManagedRuntimeResolutionAndLease` |
| Missing managed runtime returns `runtime_missing` error | `TestR09ManagedRuntimeResolutionAndLease` in `engine/projects/r09_runtime_test.go` |
| Desktop Wails bindings integration | `TestAppRuntimeCatalogAndCandidates`, `TestAppInstallRuntimeAndRemove` in `app_runtimes_test.go` |

All network downloads in tests execute against local mock HTTP fixture servers. No external downloads are made during unit/integration test runs.

## Verification

From `localcloud/`:

```sh
go test -race ./engine/runtimes/...
go test -race ./engine/projects/...
go test -race ./...
go vet ./...
npm --prefix frontend run typecheck
npm --prefix frontend test
wails generate module
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-runtimes-windows.test.exe ./engine/runtimes
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-vercel-windows.test.exe ./engine/vercel
go build -v .
git diff --check
```

Results:
- Full test suite passed across all packages (`core`, `gateway`, `keyring`, `operations`, `process`, `projects`, `runtimes`, `scanner`, `tunnel`, `vercel`).
- Race detector passed across all packages with zero data races.
- `go vet ./...` passed with zero warnings.
- TypeScript typecheck and Vitest suite (7 tests across 3 files) passed.
- Windows test binaries for `engine/process`, `engine/projects`, `engine/runtimes`, and `engine/vercel` cross-compiled cleanly.
- Linux application binary built cleanly (`go build -v .`).
- `git diff --check` passed cleanly.

## Files completed or integrated

- Runtimes catalog, discovery, download, extract, manager: `localcloud/engine/runtimes/catalog.go`, `discovery.go`, `download.go`, `extract.go`, `manager.go`, `runtimes_test.go`.
- Service command resolution: `localcloud/engine/projects/service_command.go`, `r09_runtime_test.go`.
- Desktop bindings: `localcloud/app_runtimes.go`, `app_runtimes_test.go`, `frontend/wailsjs/go/models.ts`.

## Next task

R10: FrankenPHP classic PHP/Laravel hosting (`engine/process/frankenphp.go`, Caddyfile generation, port/worker configuration, process supervision, health probes, Laravel public root enforcement).
