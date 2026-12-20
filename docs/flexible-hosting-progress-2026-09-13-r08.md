# Flexible hosting R08 progress — 2026-09-13

## Result

R08 is complete for the Linux engine/adapter acceptance described in the execution plan. The previous recorded task was R07; this continuation implemented and verified the R08 direct static delivery to owned artifacts, leased storage streaming, SHA-1 deduplication, unlinked static project inspection and creation, engine-generated SPA routing rules, durable journal and tombstone preservation, and end-to-end integration tests. R09 is next. The plan's architecture, security constraints, and product decisions remain unchanged.

### Key Implementations

1. **Distinct Delivery Boundary & Manifest Path Validation (`engine/vercel/static.go`):**
   - Exported `ValidateStaticUploadPath(value string) (string, error)`: strictly validates portable relative paths, enforces path containment, and rejects traversal (`..`), hidden files (except `.well-known`), Next.js/SSR build outputs (`.next`), server source (`.php`), environment files (`.env*`), configuration files (`vercel.json`, `package.json`, `tsconfig.json`, `composer.json`), private keys (`id_rsa`, `*.pem`, `*.key`), and certificates.
   - Defined `StaticFileEntry` interface (`Path() string`, `Size() int64`, `Open() (io.ReadCloser, error)`) backed directly by isolated `*os.File` handles from the immutable artifact store.

2. **Streamed Lease-Backed Uploader & Content Addressing (`engine/vercel/static.go`):**
   - Implemented `DeployStaticStreamed(ctx, opts)`: operates without whole-artifact in-memory materialization (`[]StaticUploadFile{Data: []byte}` eliminated from upload path).
   - Validates file count (1 to 10,000 files), maximum file size (≤25MB), and total size (≤100MB).
   - Computes Vercel SHA-1 by streaming bytes through 32KB buffers, holding no registry or mutex locks.
   - Content-address deduplication: deduplicates upload requests by SHA-1 + size.
   - Resilient sequential upload: uploads raw file bytes with `x-vercel-digest`, `Content-Length`, and `teamId` query scope to `POST /v2/files`. Retries up to 3 times with cancellable backoff; each retry cleanly reopens the leased entry stream (never re-reading mutable project source).
   - Re-checks remote project compatibility immediately before deployment creation to prevent race conditions from concurrent remote changes.
   - Wraps deployment creation transport/timeout errors in `&DeploymentCreationError{Err: err}` to allow caller to map to `unknown`.

3. **Static Project Creation & Naming Validation (`engine/vercel/client.go`):**
   - Implemented `ValidateProjectName(name string)`: enforces 1–100 character lowercase alphanumeric, hyphens, and underscores.
   - Implemented `CreateProject(ctx, token, teamID, name)`: creates unlinked project explicitly configured with static-compatible defaults (`framework: nil`, `buildCommand: nil`, `installCommand: nil`, `outputDirectory: nil`, `rootDirectory: nil`). Wraps transport errors in `&ProjectCreationError{Err: err}`.

4. **Engine-Generated SPA Routing Schema (`engine/vercel/static.go`):**
   - Injects engine-generated SPA routing rules under `routes` when `SPARouting: true`:
     1. `{"handle": "filesystem"}` — serves exact matched static files first.
     2. `{"src": "^/api(/.*)?$", "status": 404}` — rejects HTML fallback for missing backend API routes.
     3. `{"src": "^/.*\\.(?:js|css|png|jpg|jpeg|gif|svg|ico|webp|woff|woff2|ttf|eot|json|map)$", "status": 404}` — rejects HTML fallback for missing chunks/assets.
     4. `{"src": "^/.*$", "dest": "/index.html"}` — rewrites client-side navigation routes to `index.html`.
   - Injects correlation metadata (`localcloud_op_id`, `localcloud_app_id`).
   - Explicit target handling: sets `target: "production"` for production; omits target attribute for preview deployments per Vercel API specification.

5. **Static Preparation Contract (`engine/vercel/prepare.go`):**
   - Implemented `PrepareVercelStaticDeployment(ctx, client, opts)`: validates project name locally for new project flow (zero provider calls during prep); inspects unlinked/static settings for existing project; enforces public backend URL check; returns redacted `DeploymentPreparation` with 5-minute expiry token.
   - Stores `TrustedPreparationSnapshot` in memory for single-use consumption.

6. **Deployment Orchestration & Lease Retention (`engine/projects/deployment_prepare.go`):**
   - `PrepareVercelStaticDeployment`: validates static preview kind, verifies build record matches revision & endpoint generation, rejects local `/api` relative builds, acquires lease to validate file manifest paths and limits.
   - `deployStaticFrontend`: acquires exact owned artifact lease and retains it (`defer lease.Release()`), begins deployment journal (`BeginFrontendDeploymentExplicit`), handles new project creation (persisting `creating_project` before API call, persisting returned ID before upload), creates streaming file entries, invokes `DeployStaticStreamed`, and records `ArtifactID` in deployment journal on completion.
   - `RecoverFrontendDeployment`: handles static recovery without Git source matching on `localcloud_op_id`, `localcloud_app_id`, and `Target`.

7. **Tombstone Lifecycle Preservation (`engine/projects/persist.go` & `project.go`):**
   - Implemented `recordDeploymentTombstone`, `ListDeploymentTombstones`, and `DismissDeploymentTombstone` under `<storageDir>/tombstones/<projectID>.json`.
   - `UnregisterProject` automatically preserves tombstone if deployment status is `creating`, `creating_project`, or `unknown` before deleting project, without calling remote Vercel delete APIs.

8. **Wails Desktop Bindings (`localcloud/app_frontend.go`):**
   - Bound `PrepareVercelStaticDeployment`, `ListDeploymentTombstones`, and `DismissDeploymentTombstone`.

## Acceptance evidence

| R08 requirement | Evidence |
|---|---|
| Distinct delivery boundary & source/secret file rejection | `TestR08NoSourceSecretOutsideRootFiles` in `engine/projects/r08_static_deployment_test.go` |
| Stale endpoint / revision / artifact rejection | `TestR08StaleEndpointRevisionArtifactRejection` in `r08_static_deployment_test.go` |
| Same bytes after mutable source directory modifications | `TestR08SameBytesAfterMutableSourceChanges` in `r08_static_deployment_test.go` |
| Rebuild while upload holds old lease | `TestR08RebuildWhileUploadHoldsOldLease` in `r08_static_deployment_test.go` |
| Tombstone recorded on project removal during in-flight creation | `TestR08ProjectRemovalDuringUploadTombstone` in `r08_static_deployment_test.go` |
| Identical content deduplication & team query scope | `TestR08IdenticalContentDeduplicationAndTeamQuery` in `r08_static_deployment_test.go` |
| Explicit new project preparation and creation sequence | `TestR08NewProjectCreationWorkflow` in `r08_static_deployment_test.go` |
| Lost project creation response yields `unknown` status | `TestR08NewProjectCreationLostResponseYieldsUnknown` in `r08_static_deployment_test.go` |
| Local `/api` relative artifact rejected for Vercel deployment | `TestR08LocalAPIRelativeArtifactRejection` in `r08_static_deployment_test.go` |
| Direct static deployment remote recovery without Git source | `TestR08DirectStaticRecoveryWorkflow` in `r08_static_deployment_test.go` |
| Engine-generated SPA routing rules & metadata | `TestDeployStaticStreamedSPARoutesAndMetadata` in `engine/vercel/static_test.go` |
| Pre-creation recheck catches concurrent remote modifications | `TestDeployStaticStreamedRecheckIncompatibleSettings` in `engine/vercel/static_test.go` |
| Upload retry and context cancellation release | `TestDeployStaticStreamedRetryAndCancel` in `engine/vercel/static_test.go` |
| Project name validation | `TestValidateProjectName` in `engine/vercel/static_test.go` |
| Static project creation request shape | `TestCreateProject` in `engine/vercel/static_test.go` |
| Static deployment preparation contract | `TestPrepareVercelStaticDeploymentContract` in `engine/vercel/static_test.go` |

All provider-facing tests execute against local mock HTTP fixture servers. No remote Vercel resources were mutated or provisioned in live accounts.

## Verification

From `localcloud/`:

```sh
go test -race ./engine/vercel/...
go test -race ./engine/projects/...
go test ./...
go vet ./...
npm --prefix frontend run typecheck
npm --prefix frontend test
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-vercel-windows.test.exe ./engine/vercel
go build -v .
git diff --check
```

Results:
- Full test suite passed across all packages (`core`, `gateway`, `keyring`, `operations`, `process`, `projects`, `scanner`, `tunnel`, `vercel`).
- Race detector passed on `engine/vercel` (1.409s) and `engine/projects` (33.375s) with zero data races.
- `go vet ./...` passed with zero warnings.
- TypeScript typecheck and Vitest suite (7 tests across 3 files) passed.
- Windows test binaries for `engine/process`, `engine/projects`, and `engine/vercel` cross-compiled cleanly.
- Linux application binary built cleanly (`go build -v .`).
- `git diff --check` passed cleanly.

## Files completed or integrated

- Vercel static upload, streaming, routes, preparation: `localcloud/engine/vercel/static.go`, `client.go`, `prepare.go`, `static_test.go`.
- Deployment orchestration, lease retention, tombstones: `localcloud/engine/projects/deployment_prepare.go`, `persist.go`, `project.go`, `transactions.go`, `r08_static_deployment_test.go`.
- Wails desktop bindings: `localcloud/app_frontend.go`.

## Next task

R09: Managed runtime catalog/install/remove/use (`engine/process/catalog.go`, runtime installer, sha256 checksum verification, per-runtime isolated storage, activation and version validation).
