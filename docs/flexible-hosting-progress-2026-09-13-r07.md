# Flexible hosting R07 progress — 2026-09-13

## Result

R07 is complete for the Linux engine/adapter acceptance described in the execution plan. The previous recorded task was R06; this continuation implemented and verified the R07 read-only deployment preparation contract, multi-provider Git source variants, pre-mutation verification, journal persistence, correlation metadata, bounded recovery reconciliation, and explicit new deployment semantics. R08 is next. The plan's architecture, security constraints, and product decisions remain unchanged.

### Key Implementations

1. **Paginated Project & Deployment Listing (`engine/vercel/client.go`):**
   - Added `ListProjects(ctx, token, teamID, limit, until, since)` with 2MB response ceiling, pagination parameters, and explicit error mapping.
   - Added `ListDeployments(ctx, token, projectID, teamID, limit, until, since)` with bounded reads and team scoping.
   - Extended `VercelProjectLink` with lossless numeric parsing (`ProjectID json.RawMessage`), typed GitLab fields (`ProjectNamespace`, `ProjectNameWithNamespace`, `ProjectURL`), and Bitbucket fields (`UUID`, `WorkspaceUUID`, `Owner`, `Slug`).
   - Added `CreateGitDeploymentWithMeta` to pass correlation metadata (`localcloud_op_id`, `localcloud_app_id`) in deployment creations, wrapping creation errors in `&DeploymentCreationError{Err: err}`.

2. **Multi-Provider Git Source Variants (`engine/vercel/sync.go`):**
   - Decoupled `GitSource` fields strictly per provider: GitHub uses `repoId`, GitLab uses `projectId`, Bitbucket uses `repoUuid` or `owner`/`slug`.
   - Exported `GitSourceFromLink(link *VercelProjectLink, branch string) (GitSource, error)`: validates branch/ref (rejects empty preview branch), enforces lossless numeric IDs, and returns descriptive error for unsupported Git link types before any mutation.

3. **Read-Only Preparation Contract (`engine/vercel/prepare.go`):**
   - Implemented `PrepareVercelGitDeployment(ctx, client, opts)`: validates public backend address (rejects loopback/private/internal addresses before any provider network calls), fetches remote project and envs via bounded read-only calls (2 calls max), and computes exact environment variable changes.
   - Implemented `CalculateEnvChanges(envs, key, value, target, branch)`: rejects duplicate/ambiguous env definitions and shared-target definitions that alter unrelated environments.
   - Generates redacted `DeploymentPreparation` containing opaque preparation ID, project revision, target, branch, public endpoint, and intended env changes, with 5-minute expiry. Secrets and tokens are completely stripped from IPC payloads.
   - Retains in-memory `TrustedPreparationSnapshot` (single-use consumption via `ConsumePreparation`) engine-side, keyed by local application ID.

4. **Remote Reconciliation & Recovery (`engine/vercel/recovery.go`):**
   - Implemented `ReconcileRemoteDeployment(ctx, client, opts)`: verifies retained journal ownership, lists remote deployments scoped to project/team with 30-second deadline or 10-page / 1,000-record bound.
   - Matches exact correlation metadata (`localcloud_op_id`, `localcloud_app_id`), verifying target and source branch.
   - Returns recovered deployment on 1 exact match, `ErrRecoveryAmbiguous` on multiple matches, and `ErrRecoveryInconclusive` on 0 matches.

5. **Durable Journal & Pre-Mutation Safeguards (`engine/projects/deployment_prepare.go` & `transactions.go`):**
   - `PrepareVercelDeployment`: checks project ownership and revision, verifies public endpoint readiness, and generates preparation.
   - `DeployFrontend`: consumes preparation once under admission; re-reads remote project link and affected env definitions immediately before mutation and fails with `ErrPreparationStale` if anything changed; updates authorized env scopes only; verifies envs after write; persists `creating` before sending creation once; converts transport timeout / 504 to `unknown`.
   - Added `BeginFrontendDeploymentExplicit(id, forceNew)`: when prior deployment outcome is `unknown`, ordinary deploy blocks automatic retry; user deliberate new action (`forceNew=true`) preserves prior operation ID in `PriorUnresolvedOpID`, issues a fresh operation ID, and notes possible duplicate remote existence.
   - `RecoverFrontendDeployment`: verifies current application journal ownership, verifies provider account/team/project match before attaching recovered state, and resumes status reads.
   - Startup recovery (`engine/projects/persist.go`): durable `creating` records without deployment ID are converted to `unknown` on application startup.

6. **Wails Bindings & Polling (`localcloud/app_frontend.go`):**
   - Bound `ListVercelProjects`, `PrepareVercelDeployment`, `DeployFrontend`, `RecoverFrontendDeployment`, and `CancelFrontendOperation`.
   - `CancelFrontendOperation` cancels local polling and marks status `syncing` with diagnostic: *"Stopped checking; deployment may continue on Vercel"* without claiming provider cancellation.
   - `pollDeploymentStatus` polls deployment status for up to 10 minutes, stopping cleanly without failing the remote build if the window expires.

## Acceptance evidence

| R07 requirement | Evidence |
|---|---|
| Paginated project listing | `TestListProjectsPaginated` in `engine/vercel/r07_test.go` |
| Read-only preparation contract & token redaction | `TestPrepareVercelGitDeploymentContract` in `engine/vercel/r07_test.go` |
| Loopback rejection before provider calls | `TestPrepareVercelGitDeploymentContract` (0 provider calls on loopback) |
| Multi-provider Git source variants (lossless IDs) | `TestGitSourceVariantsLosslessAndStrictSeparation` in `engine/vercel/r07_test.go` |
| Exact env change calculation & shared-target rejection | `TestSyncFrontendEnvironmentSafety` in `engine/vercel/sync_test.go` |
| Single-use preparation consumption | `TestPrepareVercelGitDeploymentContract` (`ConsumePreparation`) |
| Pre-mutation journal reservation | `TestR07FirstDeploymentWorkflow` in `engine/projects/r07_deployment_test.go` |
| Pre-mutation re-read conflict detection | `TestR07ReReadConflictFailsWithPreparationStale` |
| Zero provider calls on persistence failure | `TestR07PersistenceFailureBlocksProviderCalls` |
| Lost creation response yields `unknown` status | `TestR07DeploymentCreationLostResponseYieldsUnknown` |
| Reconciliation recovery (0/1/2 matches) | `TestReconcileRemoteDeployment`, `TestReconcileRemoteDeploymentAmbiguousAndInconclusive`, `TestR07RecoveryWorkflow` |
| Recovery ownership & team verification | `TestR07RecoveryWorkflow` (team mismatch rejected) |
| Deliberate new deployment preserves unresolved record | `TestR07UserExplicitNewDeploymentAfterUnknown` (`PriorUnresolvedOpID`) |
| Startup conversion of unconfirmed `creating` to `unknown` | `TestR07StartupConvertsCreatingWithoutIDToUnknown` |
| Stale operation completion rejected | `TestR07FinishStaleOperationCompletionRejected` |
| Cancellation stops checking without provider cancellation | `CancelFrontendOperation` in `app_frontend.go` |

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
wails generate module
GOOS=windows GOARCH=amd64 go test -c ./engine/projects -o projects.test.exe
GOOS=windows GOARCH=amd64 go test -c ./engine/tunnel -o tunnel.test.exe
GOOS=windows GOARCH=amd64 go test -c ./engine/vercel -o vercel.test.exe
wails build -tags webkit2_41
git diff --check
```

Results:
- Full test suite passed across all packages (`core`, `gateway`, `keyring`, `operations`, `process`, `projects`, `scanner`, `tunnel`, `vercel`).
- Race detector passed on `engine/vercel` and `engine/projects` (33.295s) with zero data races.
- `go vet ./...` passed with zero warnings.
- TypeScript typecheck and Vitest suite (7 tests across 3 files) passed.
- Windows test binaries for `engine/projects`, `engine/tunnel`, and `engine/vercel` cross-compiled cleanly.
- Wails desktop binary built successfully (`localcloud/build/bin/localcloud` in 5.622s).
- `git diff --check` passed cleanly.

## Files completed or integrated

- Vercel client, preparation, recovery: `localcloud/engine/vercel/client.go`, `sync.go`, `prepare.go`, `recovery.go`, `r07_test.go`.
- Deployment orchestration & journal persistence: `localcloud/engine/projects/deployment_prepare.go`, `transactions.go`, `persist.go`, `r07_deployment_test.go`.
- Wails desktop bindings: `localcloud/app_frontend.go`, `localcloud/frontend/wailsjs/go/main/App.d.ts`, `localcloud/frontend/wailsjs/go/main/App.js`, `localcloud/frontend/wailsjs/go/models.ts`.

## Next task

R08: Connect direct static delivery to owned artifacts (`engine/vercel/static.go`, `static_test.go`, artifact lease API, project build/deployment orchestration, `app_frontend.go`).
