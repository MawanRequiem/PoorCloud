# Flexible hosting: remaining-work execution plan

- **Status:** implementation instructions, not a completion report.
- **Baseline inspected:** 2026-09-12, dirty working tree in this repository.
- **Plan completed:** 2026-09-13; later updates must distinguish evidence from instructions.
- **Audience:** a developer or coding agent continuing Track H without the conversation.
- **Entry point:** start at [R00](#r00-restore-a-compilable-artifact-baseline); do not start at H11.

**Continuation checkpoint (2026-09-15):** R06's Linux implementation gate is complete; see the [completion report](flexible-hosting-progress-2026-09-15-r06-complete.md) for explicit publication operations/UI, process/static frontend sequencing, stop/retry ownership and actual pinned Linux connector installation/ingress validation. Live edge registration, named SSE and provider acceptance remain R14; Windows was compile-only. The [integration report](flexible-hosting-progress-2026-09-15-r06-integration.md), [recovery report](flexible-hosting-progress-2026-09-14-r06-recovery.md), [readiness report](flexible-hosting-progress-2026-09-14-r06-readiness.md) and [review report](flexible-hosting-progress-2026-09-14-r06-review.md) retain earlier evidence. Resume R10 by verifying the R09 FrankenPHP catalog provenance and supported directives, then follow section 11. R10–R14 are not complete; the publication controls do not complete R12's full user journey. Preserve the platform limitations in [section 20](#20-execution-checklist-and-completion-accounting). Section 2 describes the initial interrupted baseline; its compilation failure was repaired in R00.

Quick navigation: [product contracts](#3-product-decisions-that-must-not-be-reinterpreted), [task order](#5-ordered-work-packages-and-track-h-mapping), [Vercel](#9-r07r08-vercel-delivery-and-recovery), [UI/settings](#13-r12-complete-the-user-journey-and-useful-settings), [verification](#16-verification-commands-and-environment-rules), [agent handoff](#17-how-an-implementing-agent-must-execute-one-task), [checklist](#20-execution-checklist-and-completion-accounting).

## 1. Authority and how to execute this document

**Latest R10 checkpoint (2026-09-15):** [Verified FrankenPHP foundation](flexible-hosting-progress-2026-09-15-r10-foundation.md) now supersedes the earlier instruction to begin catalog verification. The selected Linux binary, generated configuration, loopback binding and generic PHP component tests pass. Resume with Composer/PHP preflight, service/runtime-lease integration and prepared Laravel acceptance. R10 remains incomplete; do not enable hosting or proceed to dependent UI work based on these component tests alone.

This is the source of truth for **the remaining implementation**. The [original plan](flexible-hosting-implementation-plan.md) explains the product intent. The [September 12 progress report](flexible-hosting-progress-2026-09-12.md) records a previously tested checkpoint. Where implementation details conflict, use the decisions in this document. User instructions and repository instructions still take precedence over all plans.

The user explicitly paused implementation and requested this plan. Do not interpret the existence of this document as permission to deploy to an external account, discard work, or install operating-system services.

Execution rules:

1. Read sections 1–7 before changing code. Then execute R00–R14 in order unless the dependency table explicitly permits otherwise.
2. Work from the current tree, including untracked files. Many implemented packages are untracked. `git show HEAD:<path>` is not a reliable representation of the current implementation.
3. Before each task, run `git status --short` and inspect the named files. Record the task's starting condition. Preserve unrelated changes.
4. Implement one task's acceptance gate before starting its dependent task. A stub, compiling package, generated binding, or unchecked happy path does not complete a task.
5. Add failing tests for the specific boundary being changed. Use actual child processes for lifecycle behavior, local HTTP fixtures for provider clients, and user-interaction tests for UI behavior. Do not replace integration coverage with mocks of the function being tested.
6. Keep changes within the named ownership boundaries. Split large files by responsibility when needed; do not introduce a plugin system, scheduler, dependency-injection framework, second project registry, database, or event bus.
7. Use structured argv and typed DTOs. Do not assemble shell commands from inputs. Do not accept arbitrary provider URLs, filesystem artifact paths, PIDs, container IDs, or keyring namespaces from the WebView.
8. After a task passes, record commands, results, remaining platform limitations, and the files changed in a progress report. Update the checklist in section 20. Mark Track H items complete only using the mapping there.
9. Keep implementation-only diagnostics out of ordinary product flows. User errors must explain an action: select a branch, stop the affected service, install a runtime, select a public backend, etc.
10. Never claim that a whole phase works because its helper package passes. In particular, distinguish a local component test, desktop build, actual Windows execution, and live provider deployment.

**Definitions:** `MUST` is an acceptance requirement. `NEW` identifies a proposed API/type/file, not something already present. Example DTOs below define contracts; implement their imports and validation rather than pasting incomplete snippets as production code.

## 2. Actual starting state — including the interrupted change

### 2.1 Current compilation is broken

An implementation turn was interrupted after the static artifact rewrite began. The following edits are already on disk:

- `localcloud/go.mod` now declares `go 1.26.8`.
- `.github/workflows/build.yml` reads `localcloud/go.mod` using `go-version-file`.
- `localcloud/README.md` mentions Go 1.26.8+.
- `engine/process/artifact.go` has a new rooted staging implementation.
- `engine/process/artifact_fs.go`, `artifact_flags_unix.go`, and `artifact_flags_other.go` were added.
- The replacement store/ownership implementation was **not written** before the interruption.

Observed command, executed from `localcloud/`:

```text
GOCACHE=/tmp/poorcloud-gocache go test -run '^$' ./engine/process

undefined: artifactOrigin
undefined: randomArtifactName
undefined: NewStaticArtifactStore
FAIL localcloud/engine/process [build failed]
```

The earlier green test/build report predates these edits. A previously built binary may exist, but it does not prove that the current source compiles. R00 completes the missing ownership/store boundary; it must not delete tests or restore the insecure check-then-open implementation merely to make the build green.

### 2.2 Existing pieces to preserve

| Area | Existing code | Current boundary |
|---|---|---|
| Config and persistence | `engine/projects/config.go`, `persist.go`, `transactions.go` | Schema v2, migration, nested config cloning, revision-safe settings |
| Command execution | `engine/process/command.go`, `runner.go`, platform limiter/process files | Structured commands, process lifecycle, credential scrubbing; retain regression tests |
| Application lifecycle | `engine/projects/application.go`, `project.go` | Local standalone/pair start; per-service stop/recovery; gateway ownership; stop cancellation guards |
| Discovery | `engine/scanner/scanner.go`, `engine/process/recipe.go` | Bounded manifest discovery and several native recipes; actual platform coverage incomplete |
| Gateway | `engine/gateway/gateway.go`, `security_test.go` | Local host ownership, proxies, availability gates, CORS, SSE, WebSockets, connection limits |
| Cloudflare | `engine/tunnel/tunnel.go`, `tunnel_api.go` | Publishing plumbing and named readiness implementation; temporary readiness and common ownership still incomplete |
| Vercel Git | `engine/vercel/client.go`, `sync.go`, `endpoint.go` | GitHub metadata source, exact env scope, read-back and public endpoint validation |
| Vercel static | `engine/vercel/static.go` | Bounded byte upload helper; no artifact-owned UI operation |
| Desktop adapters | `app_projects.go`, `app_frontend.go` | Existing synchronous methods and service controls; not the final asynchronous operation contract |
| UI | `frontend/src/screens/ProjectDetail.tsx`, `components/FrontendConnection.tsx` | Service status/recovery and settings preservation; full application import/editor absent |
| Later phases | runtime installation, FrankenPHP, Docker, tray | Not complete; runtime/CLI helpers alone do not fulfill them |

### 2.3 Repository map and test locations

Paths in task descriptions are relative to `localcloud/` unless they begin with `docs/` or `.github/`.

- Configuration tests: `engine/projects/config*_test.go`, `persist_test.go`, `transactions_test.go`.
- Real local lifecycle tests: `engine/projects/application_integration_test.go`, `application_settings_test.go`.
- Command tests: `engine/process/command_test.go`, `runner_integration_test.go`, `service_manager_test.go`.
- Static tests: `engine/process/artifact_test.go`; extend rather than replace.
- Gateway tests: `engine/gateway/gateway_test.go`, `security_test.go`.
- Provider fixtures: `engine/vercel/*_test.go`, `engine/tunnel/*_test.go`.
- Adapter endpoint tests: `app_frontend_test.go`.
- React tests: `frontend/src/screens/ProjectDetail.test.tsx`, `Settings.test.tsx`, `components/LogTerminal.test.tsx`.
- Generated bridge: `frontend/wailsjs/go/main/App.{js,d.ts}`, `frontend/wailsjs/go/models.ts`.

## 3. Product decisions that must not be reinterpreted

### 3.1 Supported service topology

One project is one persistent application identity. Permit:

- one `web` service;
- one `frontend` service, with no backend or an explicit external backend;
- one `backend` service;
- exactly one `frontend` plus one `backend`.

Reject duplicate roles, a `web` service mixed with another service, and more than two services. Databases, workers, queues and additional Compose dependencies do not become extra managed services in this release.

A private loopback process and a private API are different things. Publishing `/api` through a gateway makes those routes public even though the backend process listens on loopback. Explain this in Review and in the published route list. Authentication remains application-owned; CORS is not authentication.

A Vercel frontend always needs a publicly reachable HTTPS backend for this release, including Vercel server-side requests. Do not add Vercel private networking as an implicit exception. External backend proxies, VPN setup and remote backend provisioning are outside scope.

### 3.2 Network modes and exact endpoint behavior

Add an explicit publication **target**, `site` or `api`, while retaining `Publishing.Mode = off | temporary | named`. There is at most one Cloudflare connector per application. The target and endpoint mode are separate choices.

| User action / arrangement | Browser backend binding | Local server-side binding | Public listener and scope |
|---|---|---|---|
| Standalone FE, no BE | None | None | None unless Publish website selected |
| Local FE + managed BE | Relative API prefix, normally `/api` | Absolute loopback backend API base | None; open the local gateway |
| Local FE + external BE | Validated external HTTPS base | Same external base | None |
| Public managed FE + BE | Relative API prefix | Absolute loopback backend API base | One gateway tunnel; website and API routes public |
| Vercel FE + managed BE, direct | Verified public backend base | Same public base in Vercel | One tunnel to backend; backend owns CORS |
| Vercel FE + managed BE, gateway | Verified public gateway API base | Same public base in Vercel | One gateway tunnel; public API routes only |
| Local FE explicitly using tunneled BE | Verified public backend/API base | Loopback base locally unless explicitly configured otherwise | One API tunnel; local frontend is not automatically public |
| Standalone web | No invented split binding | No invented split binding | Optional site tunnel to its owned listener |

Rules that resolve otherwise ambiguous configurations:

1. `Start locally` never starts publishing or contacts a provider, even if publishing settings are saved. Preserve legacy auto-publish behavior only in a clearly named compatibility wrapper until the new UI uses explicit actions.
2. `Publish website` with a managed pair always targets the gateway. It never tunnels the frontend development port directly.
3. `Publish API` through a gateway must not expose the frontend. Public-host requests outside the API prefix return 404; local-host requests may still use the frontend. Direct API mode exposes the backend's own HTTP routes and states that fact in Review.
4. `Stop publishing` closes only ingress and revokes the public host. It preserves backend, frontend, gateway-local access and active static artifact.
5. `Stop application` stops all owned work, ingress and processes, and releases preview/artifact leases.
6. Backend failure leaves existing frontend content available. Its managed API route returns 503 and must not reach a different process that reused the port.
7. Changes to routes/hostnames require stopping/restarting publication. Do not silently mutate an active proxy or tunnel target.
8. A local-only endpoint is rejected for Vercel before creating an operation that mutates the provider.
9. External endpoints do not cause an external reverse proxy to be installed in LocalCloud.

### 3.3 Browser versus server environment bindings

The existing single `EndpointEnvKey` is insufficient for an SSR service that fetches server-side and also ships browser JavaScript.

In the schema change in R02, add at most two typed bindings:

```go
// NEW: persisted in BackendEndpointConfig.
type EndpointBinding struct {
    Consumer string `json:"consumer"` // browser | server
    EnvKey   string `json:"envKey"`
}
// BackendEndpointConfig.Bindings []EndpointBinding
```

Allow at most one binding per consumer; keys must be unique. Reject `HOST`, `PORT`, provider credential names and malformed environment keys. Migrate the old `EndpointEnvKey` to one browser binding. If both old and new forms are supplied with conflicting values, reject them; do not pick one silently.

These are bindings for the managed local frontend. Reuse the same typed shape in `FrontendConfig.Bindings` for Vercel build bindings, migrating its legacy `EnvKey`/`RequestMode` without changing the consumer. Keep the two destination lists distinct: a local Vite frontend and a Git-linked Vercel frontend may require different variable names. Each list allows at most one browser and one server binding; values always come from the common endpoint resolver. For direct static delivery, the local build uses the selected Vercel binding list and public endpoint because those bytes will run on Vercel. Do not merge incompatible destination keys or inject local-only server URLs into that build.

For a paired gateway with prefix `/api`:

- Browser binding is `/api` when consuming the same local/public site.
- With `StripPrefix=false`, server binding is `http://<owned-backend-address>:<port>/api`.
- With `StripPrefix=true`, server binding is `http://<owned-backend-address>:<port>`.
- Do not pass a relative URL to server-side fetch.
- Direct backend mode uses the backend's explicit base path; do not invent `/api` if the backend serves `/`.
- External mode preserves the validated explicit base path.
- Vercel bindings use the public resolution, regardless of browser/server consumer.

Framework env-key suggestions are suggestions, not detection guarantees. Never put application secrets in a browser binding. Vite/Next/etc. may embed public variables during build; an env update cannot rewrite an already built artifact.

## 4. Architecture and concurrency contracts

### 4.1 Package ownership

| Owner | Responsibility | Must not do |
|---|---|---|
| `engine/process` | Owned process execution, rooted artifacts, artifact leases | Provider calls or project registry access |
| `engine/projects` | Config revisions, service/application lifecycle, build/preview orchestration | UI rendering or arbitrary provider URL dispatch |
| `engine/gateway` | Bounded HTTP routing and origin/host policy | Process startup, filesystem path selection from requests, management APIs |
| `engine/tunnel` | Cloudflare connector ownership and provider client | Mark application healthy from URL text alone |
| `engine/vercel` | Scoped provider operations with typed request/response models | Discover project files itself or accept a WebView artifact path |
| `engine/runtimes` (NEW) | Catalog, downloads, receipts and runtime use leases | Edit PATH, install OS services, execute remote installer scripts |
| `engine/docker` (NEW) | Validated selected Compose service and owned container IDs | General Docker administration |
| `engine/operations` (NEW, small) | Bounded operation state/cancel handles | Persistent workflow engine, queue, second project registry |
| `app_*.go` | Wails DTO validation/adaptation, app context, event emission | Provider/lifecycle algorithms duplicated from engine packages |
| React screens/components | Draft forms, user actions, render returned state | Infer successful deployment from spawn or bypass engine validation |

Keep the current registry and persistence transaction mechanism. Do not wrap every type in an interface. Introduce test seams only for network clients, clocks when deadlines require deterministic tests, filesystem race barriers, and platform command execution.

### 4.2 Identity and lock order

Every asynchronous callback carries `{projectID, serviceID, applicationRunID, serviceRunID, operationID}` as applicable. `serviceID` is stable; each replacement run has a fresh serviceRunID. Publication additionally has a generation ID independent of applicationRunID, because publication can stop/restart while the application stays running.

The only allowed registry/persistence acquisition order is `persistMu` then `registry.mu`. Never call a function acquiring `persistMu` while holding `registry.mu`.

For any lifecycle/build/publication mutation:

1. Acquire the per-project operation admission guard while briefly holding registry state lock.
2. Validate current revision/run and reserve owned IDs.
3. Capture deep immutable config and release locks.
4. Resolve credentials, spawn, wait, build, probe or call providers outside registry/persistence locks.
5. Reacquire registry lock; compare owner pointer/token, run IDs, configRevision and cancellation state before attaching results.
6. If stale, dispose only the resources created by that operation. Never stop a newer run by project ID alone.
7. Emit the resulting state outside locks.

Do not add a global mutex held for an entire build. One conflicting mutation may run per application; independent applications can run concurrently. Whole-application Stop cancels active mutations, waits for their cleanup, then acquires shutdown ownership. It must not wait while holding registry/persistence locks.

Use a small explicit conflict table, not a queue: configuration edits, service lifecycle changes, preview mode switches and publication changes exclude each other and builds/deployment preparation. One build may run per application; one provider deployment may run per application. The sole overlapping write-operation exception is rebuilding/activating a static preview while an already-started direct-static deployment holds its immutable artifact lease, provided config/public endpoint remain unchanged. That deployment keeps its captured artifact; later preview activation does not replace its upload input. An unconsumed preparation becomes stale when its selected artifact changes. Stop cancels both operations. Read-only snapshots/status checks and serving HTTP remain available throughout.

Refactor the existing `startupDone`, `startupCancel`, `stopDone` fields into one small admission helper only if needed to enforce this rule consistently. Keep the existing 20-run stop-during-startup regression. An already stopped run remains stopped if a late context callback arrives.

### 4.3 Minimal operation model and Wails contract

Do not change existing synchronous method signatures without a migration. Keep them as wrappers while new UI uses asynchronous methods.

```go
// NEW: redacted DTO; times may use the project's established JSON time format.
type OperationState struct {
    ID             string `json:"id"`
    Kind           string `json:"kind"`
    ProjectID      string `json:"projectID,omitempty"`
    ServiceID      string `json:"serviceID,omitempty"`
    ConfigRevision int64  `json:"configRevision,omitempty"`
    RunID          string `json:"runID,omitempty"`
    Phase          string `json:"phase"`
    Status         string `json:"status"`
    ArtifactID     string `json:"artifactID,omitempty"`
    DeploymentID   string `json:"deploymentID,omitempty"`
    ErrorCode      string `json:"errorCode,omitempty"`
    Message        string `json:"message,omitempty"`
}
```

Statuses: `running`, `succeeded`, `failed`, `canceled`, `unknown`. Phases are task-specific (`validating`, `building`, `staging`, `uploading`, `creating`, `checking`, etc.). Progress counters report real bytes/files, never fabricated percentages. Keep at most 100 terminal snapshots in memory; never evict active/unknown provider records required for recovery.

Bound unresolved remote journals to ten per application, including removed-application tombstones. When full, reject another create until the user reconciles or explicitly dismisses a retained record; never silently discard unknown ownership to free space. Keep this as a small retained list beside the current deployment record, not a second job database.

Proposed **NEW** Wails entry points:

```text
StartApplicationOperation(projectID, expectedRevision) -> OperationState
PublishApplicationOperation(projectID, expectedRevision) -> OperationState
InstallConnectorOperation() -> OperationState
StartServiceOperation(projectID, serviceID, expectedRevision) -> OperationState
BuildService(projectID, serviceID, expectedRevision) -> OperationState
StartPreview(projectID, serviceID, artifactID, expectedRevision) -> OperationState
StartPublishing(projectID, expectedRevision) -> OperationState
StopPublishing(projectID) -> OperationState
PrepareVercelDeployment(projectID, expectedRevision) -> DeploymentPreparation
DeployFrontend(projectID, preparationID) -> OperationState
GetOperation(operationID) -> OperationState
CancelOperation(operationID) -> error
```

Use numeric `int64` revisions in Go and generated TypeScript models; do not hand-maintain parallel `any` DTOs. Service stop and application stop can remain existing methods initially, provided they obey bounded shutdown and the same admission guard.

`CancelOperation` ends local work/checking. After an ambiguous provider creation it preserves `unknown`; it does not assert that a remote deployment was canceled. Remote cancel/delete is a separate explicitly named capability and is not required for this release.

Only provider creation/recovery phases need a durable journal: extend existing `FrontendDeployment` and existing publishing ownership metadata. Do not persist every log/progress event. On restart, interrupted local builds become canceled and services restore stopped; unresolved remote creation remains unknown.

### 4.4 Required bounds

| Resource | Initial bound / behavior |
|---|---|
| Static artifact | 10,000 files; 100 MiB total; 25 MiB per file |
| Traversal work | 40,000 visited entries including skipped entries; depth 64 |
| Static copy | Fixed-size streaming buffer; enforce actual bytes, not just initial stat size |
| Build | 10 minutes default; context cancels process tree and staging |
| Project mutations | One conflicting active mutation; reject extra requests instead of queueing |
| Concurrent builds | Two globally; reject busy or use explicit user retry, no unbounded queue |
| Runtime installs | Two globally; same catalog ID single-flight |
| Vercel upload | Start sequential; at most two workers if measured need justifies it |
| HTTP/provider error bodies | At most 64 KiB retained/redacted |
| Provider reads | At most 3 attempts for retryable failures, bounded total deadline |
| Gateway | Preserve existing 128 request/connection caps, 64 MiB body and 32 KiB headers |
| Gateway drain | Five seconds, then cancel requests/close upgraded connections |
| Application stop | One 15-second overall deadline; all waits consume remaining time |
| Desktop Quit | One 20-second overall deadline across applications; bounded parallel cleanup |

Limits may be reduced per configuration. They may not silently exceed hard ceilings through a WebView input. Admission does not replace OS resource limits; report actual limiter support.

## 5. Ordered work packages and Track H mapping

| Task | Main Track H items | Depends on | Deliverable |
|---|---|---|---|
| R00 | H01, H06 | None | Current tree compiles; rooted artifact ownership/store restored |
| R01 | H06 | R00 | Artifact security, limits, lifetime, cancellation proven |
| R02 | H02, H04 | R01 | Schema/operation/ownership contracts and secret resolution |
| R03 | H03, H05 | R02 | Deterministic, validated dev/build/preview command compilation |
| R04 | H04, H06, H07 | R03 | Build + local static/SSR preview end to end |
| R05 | H07, H08 | R04 | One endpoint resolver and explicit public route scopes |
| R06 | H08 | R05 | Verified Cloudflare publication and generation-safe stop/retry |
| R07 | H09 | R02, R06 | Vercel Git preparation, source variants, durable recovery |
| R08 | H10 | R01, R04, R07 | Artifact-owned direct static Vercel delivery |
| R09 | H11 | R02, R03 | Managed runtime catalog/install/remove/use leases |
| R10 | H12 | R04, R05, R09 | Verified FrankenPHP classic hosting |
| R11 | H13 | R02, R04, R05 | Explicit, validated, owned Docker services |
| R12 | H14 + earlier UI gates | R04–R11 capabilities | Full import, service editor and publication journey |
| R13 | H14 | R02, R12 | Tray/single-instance/recoverable desktop lifetime |
| R14 | H15 | All enabled capabilities | Real platform/provider acceptance and release evidence |

R09 can be implemented after R03 without waiting for provider work. R10/R11 remain optional user-selected execution modes, but their completion must not be claimed if unimplemented. Do not expose enabled UI controls before a capability's backend acceptance gate passes.

## 6. R00–R01: artifact repair and security gate

### R00. Restore a compilable artifact baseline

**Files:** `engine/process/artifact.go`, `artifact_fs.go`, `artifact_flags_*.go`; NEW `artifact_store.go`; existing `artifact_test.go`; `go.mod`; repository CI and README.

1. Read the interrupted files in full. Keep their public function names used by tests and callers. Do not assume they are correct simply because they mention `os.Root`.
2. Keep Go 1.26.8 as the minimum currently selected toolchain. It is already installed in this environment. Keep CI reading go.mod rather than maintaining four independent version literals. Do not downgrade to Go 1.23 and reintroduce unsafe path-string opens.
3. Add `randomArtifactName` using `crypto/rand` or `uuid.NewString`; never a clock-only or user-controlled directory name. Prefer returning an error on entropy failure over silently generating a predictable fallback.
4. Complete `artifactOrigin` as an **unexported staging ownership object**, with: a mutex for consume/discard, pinned storage and artifact `*os.Root` handles, generated relative directory name, deep immutable metadata, and whether ownership has transferred.
5. `StageStaticArtifactContext` returns metadata with an unexported origin pointer. The staged root lives under application storage outside the project root. No caller-supplied `StaticArtifact{Root: ..., ID: ...}` can manufacture a valid origin.
6. Restore `NewStaticArtifactStore`, `Activate`, `Current`, and `Handler` in `artifact_store.go`. Preserve existing callers. Add `Close` and a staged-artifact discard operation.
7. Do not require renaming to `active-<hash>`. Keep the unique app-generated artifact directory; activation is an atomic pointer change to a completed snapshot. Artifact content ID is the full SHA-256 manifest digest. Two builds with equal content may have distinct staging directories and the same content ID.
8. Clone stored metadata and file slices. Modifying an input DTO after activation must not alter the serving root, manifest, ID or active artifact.
9. `Activate` must verify actual storage root identity, not a string path prefix. It must reject an origin from a different store/service. The store is scoped to one project/service in R04; metadata hash alone is not authorization.
10. Run gofmt on all changed Go files. Compile process, gateway, projects and desktop adapter packages. Fix missing APIs rather than deleting their tests.

**R00 gate:** compilation restored under Go 1.26.8; existing static tests retained; forged artifact activation rejected. R00 alone does not authorize public static serving.

### R01. Implement precise artifact lifetime and file access

**Files:** R00 files plus NEW `artifact_security_test.go` and `artifact_lifetime_test.go` if grouping helps readability.

#### A. Ownership transitions

Use this state model. It is sufficient; do not build a cache framework.

```text
staged --Activate--> current --replacement/Close--> retired --last release--> disposed
staged --Discard-------------------------------------------------------> disposed
current --Activate(same origin)---------------------------------------> current (idempotent)
new staged with same content ID and compatible build metadata --deduplicate--> disposed; current unchanged
```

- The store owns an active snapshot. Each HTTP request and upload acquires a temporary lease.
- Acquire under store mutex: reject closed/unavailable store, increment reference count, return the exact snapshot plus an idempotent Release function/object.
- Release and replacement update refcounts under store mutex. Close handles and remove files **after releasing** that mutex.
- Replacement retires the previous snapshot; it cannot delete its files while any request/upload lease exists.
- `Close` stops new acquisition and retires current. Existing leases finish; the last release disposes it. The caller drains/stops the HTTP gateway before closing the store during normal shutdown.
- Discard cannot dispose an origin already transferred to a store. Double discard/release/close must be harmless.
- Content identity and deployment eligibility are separate. Equal bytes do not make an older endpoint/config/build record current. Deduplicate only when owner and binding/purpose metadata are compatible; otherwise activate the new snapshot even when its content hash matches. Preparations retain both content ID and build operation identity. Never mutate metadata already held by a lease.
- Before cleanup, verify that the storage-relative directory is still the owned directory. Use rooted removal and close Windows handles in a compatible order. Never remove an arbitrary path supplied in public metadata.
- On startup, remove only abandoned directories with valid LocalCloud ownership receipts/names under this service's artifact storage. Do not sweep arbitrary project output. Persisted artifacts may be reopened only after full manifest/ownership revalidation; simplest v1 behavior is restore stopped and require rebuild.

Suggested internal shapes; final names may differ but semantics may not:

```go
// NEW: internal, never returned through Wails.
type artifactSnapshot struct {
    origin  *artifactOrigin
    refs    int  // protected by store mutex
    retired bool // protected by store mutex
}
// StaticArtifactStore owns mutex, current snapshot, storage identity, closed flag.
// ArtifactLease owns one snapshot reference and sync.Once for Release.
```

Expose an internal `Acquire(artifactID)` lease API for upload and serving. Its file open operation accepts only an exact manifest-relative path. A lease must not expose a filesystem root to the WebView.

#### B. Rooted copy algorithm

1. Reject blank source/output paths before `filepath.Abs`; blank must not mean process working directory.
2. Open the trusted selected frontend root, then the explicit output directory relative to that root. Reject output equal to source root, escaping relative paths, absolute/drive/UNC input where a relative path is required, and symlink/reparse-point components.
3. `os.Root` provides containment but may follow internal symlinks. Retain the additional no-symlink checks and opened-file identity comparison. A lexical `pathWithin` check is only preliminary validation.
4. Traverse using pinned directory handles and bounded `ReadDir` batches, not `filepath.WalkDir` followed by absolute `os.Open`.
5. Count every visited entry, including excluded/private entries. Enforce depth before recursing. Never load an unbounded directory listing into memory.
6. For every directory: inspect relative to pinned parent, open relative to it, compare the opened directory identity with the inspected identity, and reject change. Close each child handle on all paths.
7. For every file: reject symlink/socket/FIFO/device/non-regular metadata; open relative to the pinned parent; verify the opened object is the inspected regular file. Unix opens must be nonblocking and final-component no-follow so a FIFO swap cannot hang before fstat. Verify equivalent Windows behavior with actual reparse-point tests.
8. Copy with `remaining = min(maxFileSize, maxTotalBytes-totalBytes)` and `remaining+1` as overflow sentinel. Recheck actual bytes before adding them to total. Initial stat size is not a quota guarantee.
9. Check context during traversal and each copy read. A canceled build cannot activate a finished-but-not-yet-committed stage.
10. Compare pre/post size and modification metadata using the opened source handle. Reject observed changes. Compute SHA-256 over exactly the copied bytes. This is a best-effort consistent build snapshot, not a sandbox against another process with the same OS user modifying app-owned files.
11. Validate each path component: reject embedded separators/backslashes/NUL/CRLF, dot segments, trailing space/dot aliases, Windows drive/ADS/device names, and portable case collisions before creation. Join accepted components using `/` for manifest-relative paths; nested paths such as `assets/main.js` are valid. Count directories as well as files when detecting case-colliding tree paths.
12. Exclude hidden files, credentials, VCS, dependencies, source maps and private keys. Use one shared public-artifact policy for local preview and Vercel; do not let them diverge. Hidden `.well-known` files are excluded in this release unless a later explicit policy change adds a tested allowlist.
13. Build the manifest in sorted relative-path order using unambiguous delimiters and full digests. Metadata includes file lengths, content ID, creation time and owner/build identity at project layer.
14. Any failure closes handles and removes only the newly staged directory. Preserve the currently active artifact.

#### C. Static HTTP rules

- Only GET and HEAD; other methods return 405 with `Allow`.
- `/` serves manifest `index.html` even when SPA fallback is disabled.
- Exact manifest files serve through a rooted open; directories never list contents.
- Directory-index behavior is explicit: `/docs/` and `/docs` may resolve `docs/index.html` if that exact entry exists.
- SPA fallback is enabled only for a declared SPA/static recipe. It requires GET or HEAD HTML navigation, an extensionless path, and no API/asset/private prefix. `Accept: text/html;q=0`, script fetches and ordinary non-HTML requests do not qualify.
- Missing `/api`, `/api/...`, configured API prefix, `/assets/...`, `/static/...`, JavaScript, CSS or images return 404 rather than index.html.
- Decode once. Reject encoded separators, NUL and dot traversal; validate both escaped representation and decoded path. Do not repeatedly unescape until a path becomes valid.
- Preserve Range/If-Range/HEAD semantics via `http.ServeContent`. Set ETag from the manifest digest and `X-Content-Type-Options: nosniff`. Use revalidation caching initially; do not promise year-long immutable caching for unhashed filenames.
- Hold the snapshot lease through the complete response. Do not call `Current()` and later open a directory that may already have been retired.

#### D. Required artifact tests

| ID | Arrange / trigger | Required outcome |
|---|---|---|
| ART-01 | Activate identical origin twice, then separately stage identical content | No error, no missing active directory, unused stage cleaned |
| ART-02 | Block request immediately after lease acquisition; activate B while A is blocked | Request receives complete A, later request receives B; A removed only after release |
| ART-03 | Mutate public artifact Root/ID/Files DTO after staging/activation | Store/response unchanged or invalid input rejected; never serve caller path |
| ART-04 | Forge artifact metadata without staging origin / from another store | Activation rejected before rename/delete/open of arbitrary path |
| ART-05 | Swap leaf and intermediate directory to symlink between inspect and open | No outside/private bytes copied or served; reject/retry safely |
| ART-06 | Swap a regular file to FIFO/device; exercise Unix and Windows-specific equivalent | Bounded failure; no hung staging/request |
| ART-07 | Grow file beyond remaining total quota during copy | Stage fails; old preview unchanged; temporary stage removed |
| ART-08 | Deep tree, huge empty-directory tree, many skipped hidden entries | Visit/depth quota enforced without unbounded memory or handles |
| ART-09 | Cancel during command and during staging | Descendants terminated, stage discarded, operation canceled, old artifact unchanged |
| ART-10 | `/`, real assets, directory index, SPA nav, missing asset/API, malformed encoding, HEAD/Range/ETag | Exact HTTP rules above |
| ART-11 | Close with active request/upload lease, then repeat close/release | No race, deadlock, double-close or premature removal |
| ART-12 | Same output under paths differing only by case; Windows reserved/ADS paths | Portable collision/path rejection |

Use deterministic test barriers around the specific filesystem boundary. Do not rely solely on probabilistic goroutine loops. Keep test hooks unexported and injected into internal helpers, never enabled by production environment variables.

**R01 gate:** all ART cases pass under race detector where applicable; actual Windows reparse/open/cleanup tests pass or Windows static capability remains explicitly unavailable. No public static integration before this gate.

## 7. R02–R04: configuration, commands and local hosting

### R02. Close model, operation and secret ownership gaps

**Files:** `engine/projects/config.go`, `persist.go`, `transactions.go`, `project.go`, `application.go`, `engine/keyring`; NEW `engine/operations/manager.go`, `engine/projects/service_secrets.go`; Wails adapters and generated models.

1. Introduce schema v3 **once**, for the execution/config semantics in this plan. Extend optional fields compatibly; never reinterpret an old custom argv as a recipe. Read v1/v2/v3; reject future schemas without rewriting.
2. Back up the source bytes before migrating. Create backup without overwriting an existing backup. If a prior backup exists, verify expected source identity or use a unique migration backup name. Use private modes and preserve corrupt/future files byte-for-byte.
3. Add persisted publication target (`site` or `api`) and endpoint bindings from section 3. A v2 publication target is inferred from the existing `publishThroughGateway` behavior and topology, with fixture tests for each old combination. Do not publish during migration.
4. Add optional `RuntimeSelection` with `source = system | managed` and `catalogID` for managed mode. System custom executable remains in the structured command. A managed ID never accepts an arbitrary URL or installation path.
5. Add optional typed `Recipe` metadata with only supported fields: recipe ID, dev/build/preview package script names, Python import target, PHP document root, and Go package where applicable. Validate that fields belong to that recipe; reject unknown combinations.
6. Choose one command authority: when Recipe is present, commands are compiled by the engine from that recipe and shown read-only as a preview; reject conflicting writable structured commands. When Recipe is absent, existing structured commands remain authoritative custom commands. Migrate existing v2 commands with Recipe absent to preserve behavior.
7. Canonicalize selected service roots and persist the authorized roots of the application. A separate root outside the initial workspace requires an explicit folder selection in the import/editor flow. Verify containment again at execution; do not trust a forged scan result as root authorization.
8. Keep validation pure where possible: return normalized deep copies and field-specific errors. Provider connection resolution is a separate read-only preparation step, never part of generic local config validation.
9. Extend `cloneProjectConfig`, snapshot/transaction copies and config equality tests for every new map/slice/pointer. Unchanged settings saves must preserve service IDs, roots, recipe/custom mode, endpoint bindings, runtime selection and deployment linkage.
10. Implement the small operation store from section 4.3. Operations retain cancel/done internally and expose redacted snapshots. Add project admission tokens; thread existing lifecycle methods through them without nested admission deadlocks.
11. Make edits reject running/starting/stopping services, active builds, preview runtimes and publication changes that require restart. Permit safe provider-link edits only if no conflicting deployment is active. Compare `expectedRevision` before preparing and before committing.
12. Extend persisted `FrontendDeployment` with operation phase, target/team/project/source identity, endpoint snapshot, artifact ID when relevant, and config revision. Retain only redacted recovery data. Do not erase an unknown operation just because a settings screen refreshed.
13. Implement service secret references as opaque IDs in a service-owned namespace. NEW Wails write API accepts `{projectID, serviceID, envKey, value, storageMode}`; engine derives namespace from owned IDs. Return storage mode/reference, never the value.
14. Resolve only references belonging to the selected project/service just before execution. Explicitly reject provider namespaces, cross-project references, reserved env keys and missing/session-expired secrets. Never accept a `service/key` string that lets a caller read an arbitrary keyring entry.
15. Environment order: scrubbed inherited environment → configured non-secret env → service secrets → LocalCloud-owned HOST/PORT/endpoint values. Provider credential names remain forbidden even if supplied as a service secret.
16. Builds for static/browser output MUST NOT receive service secrets in this release. Also remove known configured service-secret variable names from inherited build environment. Build env uses public non-secret bindings only. An explicit dependency-registry auth feature would require separate design; do not leak backend secrets to solve an install issue.
17. Do not log secret values or serialize merged child env. Suppress exact known secret values from retained logs where feasible, but document that arbitrary application code under the same OS user is trusted and can intentionally disclose its own secrets. Provider tokens must never be passed to that code.

Reserve the optional fields required by later tasks in this same schema increment: `ServiceConfig.Docker` (authorized local Compose paths, selected service, declared container port and explicit writable mount subpaths), typed `FrontendConfig.Bindings` from section 3.3, and typed global preferences consumed by R12/R13. Persist no canonical Compose secret document, daemon credentials, runtime absolute installation path or operation handle. Preserve the current complementary owners: `FrontendConfig` owns provider connection/project/team/target/ref, and `VercelDeliveryConfig` owns delivery mode/source service/new project name. Do not copy link fields into a second writable structure. Migrate legacy env-key/request-consumer fields to their corresponding binding list and retain compatibility accessors. Write fixtures for backend-only applications connected to a remote Git frontend as well as managed FE/BE pairs; Git delivery does not require inventing a local frontend service, while direct static does. Runtime, Docker and recipe fields must be mutually consistent; native commands/recipes cannot simultaneously override a Docker service definition.

**Tests:** v2→v3 preservation; unknown schema/backup failure; stale concurrent save; forged root; deep-copy mutation; one operation admission; stop cancels in-flight work without a lock wait; own/missing/cross-service/provider secret references; browser build receives no service secret; operation state survives WebView reload; durable unknown deployment remains recoverable.

**R02 gate:** the model has one writable source per field and operations cannot bypass revision/run ownership. Existing migration/settings/lifecycle tests remain green.

### R03. Compile and verify dev/build/preview commands

**Files:** `engine/scanner/scanner.go`, `engine/process/recipe.go`, `command.go`, platform process helpers, `engine/projects/application.go`; NEW small `engine/projects/service_command.go` if it avoids growing application.go.

1. Add one `CompileServiceCommand(config, purpose, endpointResolution, runtimeResolution)` entry point used by development, build and preview. Purpose is `dev | build | preview`; do not select commands by checking arbitrary filename suffixes.
2. Re-read bounded manifests before each operation. Verify saved package script still exists. If manifest/runtime/recipe selection changed incompatibly, fail with a reload/review action. Never execute scripts or Python imports during scan.
3. Cache discovery only by a bounded, stable manifest fingerprint and return deep copies. Invalidate on relevant manifest/lockfile changes. A directory name alone cannot classify SSR as static.
4. Bound manifests before JSON/TOML parsing and bound candidate directory depth/count. Preserve the current two-service cap. Composer scripts can be strings or arrays; invalid optional metadata must produce a specific scan result rather than panic.
5. Use configured runtime selection. Resolve Node/npm on Windows to the actual Node executable plus npm CLI JS, not `.cmd`/PowerShell. Keep custom Node argv as Node argv; do not reinterpret every Node command as npm.
6. Keep dev-only port/host flags out of build commands. For Vite/Next supported recipes use verified flags and strict port selection. For unknown frameworks require explicit argv; do not invent a generic `--port`.
7. Python requires an explicit import target and selected environment. A blank import target is a validation error, not guessed `main:app`. Probe the selected executable for required modules with a bounded explicit command only when the user starts/probes the runtime.
8. PHP/Laravel development requires an explicit document root; Laravel `public/` must exist. Do not serve the repository root by default. Hosted PHP is R10, not `php -S`.
9. Go development may use `go run <selected package>`; preview builds to an application-owned executable path and launches that exact result. HOST/PORT env is a declared project contract, not proof arbitrary Go code obeys it. Health/port ownership still gates readiness.
10. SSR preview requires a declared production command. Next defaults can be generated from its saved package scripts; missing `build` or production script is an actionable error. Do not treat `.next` as a static artifact.
11. Preserve explicit executable/argv for custom commands and all existing provider scrubbing. Shell-free outer argv does not make `npm run` project scripts untrusted-safe; explain once at project import.
12. Fix/verify process completion ordering: final stdout/stderr drains finish without racing `Cmd.Wait` pipe closure, output remains bounded, and completion channels close exactly once. Do not wait forever for inherited child pipes after cancellation; use a bounded drain/WaitDelay strategy with tests.
13. Stop must never send a late kill to a recycled PID/process group. Preserve process tree termination and Windows Job Object ownership; do not trade descendant cleanup for a naive `finished` early return without regression tests.
14. For builds, return succeeded/failed/canceled as an operation result, separate from long-lived server status. A clean build exit cannot mark the whole application stopped.

**Required real fixtures:** Node/npm Vite; Node/npm Next SSR; Bun package script; Python FastAPI; Python Flask dev plus Waitress preview; Go HTTP program; explicit custom program; PHP and Laravel dev only when installed. Fixtures must honor a chosen nondefault port and loopback host. Check build argv receives no dev flags, missing scripts/modules fail, port conflicts fail, final log line is retained, cancellation terminates descendants, and Windows npm uses no shell wrapper.

A missing runtime is an explicit skip in an optional developer matrix; CI/release must install the designated fixture runtime before declaring that runtime supported. Do not count skips as passing platform acceptance.

### R04. Wire build and preview into owned application state

**Files:** NEW `engine/projects/build.go`, `preview.go`; existing lifecycle/adapters; artifact store; gateway; operation store; config/persistence DTOs; new integration fixtures.

#### Static build and preview sequence

1. `BuildService` accepts only projectID, serviceID, expectedRevision. Resolve paths/commands/env from saved config. Reject arbitrary output/artifact paths at Wails boundary.
2. Reserve a build operation and capture config revision, endpoint snapshot and its generation, selected runtime and recipe purpose. Acquire runtime use lease if managed. Enforce one project build and the two-build global bound.
3. Reject a build if another active server is using the same mutable build output (SSR case below). An existing immutable static preview may remain active.
4. Resolve backend binding before compilation. For local same-origin preview, the browser value is the API prefix, not the ephemeral preview port. For direct static Vercel, resolve the verified public URL before the build; do not reuse an artifact built with a local binding.
5. Execute build through the command runner, publish bounded build logs with operation identity, and stage using R01 only after successful completion.
6. Attach immutable project-layer metadata: `{artifactID, projectID, serviceID, buildOperationID, configRevision, endpointSnapshot, endpointGeneration, purpose, createdAt}`. Do not expose storage root/handles as a Wails DTO.
7. Recheck cancellation, owner and config/endpoint revision before registering/activating the artifact. A stale success becomes canceled/superseded and its new stage is discarded.
8. Keep at most the current artifact, one most-recent staged candidate per service, and leased retired artifacts. Superseding an unused candidate discards it. This is not an unbounded build history.
9. `StartPreview` validates artifact ownership and its config/endpoint snapshot. It acquires the artifact lease/store handler; never reruns arbitrary project code just to serve static bytes.
10. Reuse one gateway per application. Extend gateway construction to allow **static frontend without a backend**: backend route returns 404 when no backend is configured, and 503 only when a configured backend is unavailable. Do not invent a dummy backend port.
11. For a static FE/BE pair, attach the static handler to the gateway and keep the managed backend target/availability check. Keep local-host/public-host rules from R05.
12. If already in static preview, activation replaces the artifact behind the same local gateway URL. Preserve URL, backend process and old in-flight requests. Do not tear down/restart the listener on each rebuild.
13. Switching from a running frontend dev process to static preview is explicit and requires stopping that frontend first. Do not run both on the same configured service port. The gateway owns the browser-facing listener; the static frontend owns no Node process/PID.
14. Show static service state as ready/running with `runtimeMode=static` and no PID; do not attribute all application's CPU to a nonexistent frontend process. Count gateway/engine overhead separately from child metrics if shown.
15. Integrate stop/remove/shutdown: cancel builds, await bounded cleanup, stop ingress, drain gateway, stop frontend/backend processes as applicable, release artifacts and runtime leases. Never remove files while an uploader/request holds a lease.
16. Persist configuration and deployment identity, not active file descriptors/listeners. On restart, restore stopped, show last artifact metadata only if safely revalidated, and require explicit preview start.

#### SSR preview sequence

1. Choose `PreviewKind=command`, build with the selected production recipe, then start its production command using the generic service owner and health gate.
2. This release does not promise zero-downtime SSR rebuild. If the active SSR server uses the build output being replaced, require stopping it before rebuild. Do not run `next build` over files being read by `next start`.
3. A failed static rebuild preserves the old static preview. A failed explicitly stopped SSR rebuild remains stopped with retained logs; label this difference accurately in UI.
4. Server endpoint bindings use absolute owned loopback URLs; browser bindings remain same-origin when appropriate. Test a real SSR request that performs backend fetch, not only an HTML status response.

**Tests:** static standalone with no Node process; static pair API routing; same-URL rebuild A→B; failed/canceled/stale build retains A; HTTP lease held during rebuild; two concurrent build attempts; old artifact cannot deploy for a changed public endpoint; no PID shown for static; SSR start requires successful build; SSR rebuild while active rejected; Stop during build leaves no stage/process/listener; Remove during upload cannot invalidate its lease.

**R04 gate:** `BuildService` → operation → artifact → `StartPreview` → real local HTTP works through Wails adapters/tests. Helpers alone are insufficient.

## 8. R05–R06: endpoint resolution and publication

### R05. One resolver and one public routing policy

**Files:** `engine/projects/application.go`, `project.go`; NEW `engine/projects/endpoints.go`, `publishing.go` when moving related functions; `engine/gateway/gateway.go`; `app_frontend.go`; endpoint tests.

1. Consolidate `ResolveBackendEndpoint`, `frontendEndpoint`, `publishThroughGateway`, `PublicBackendURL`, `frontendBackendURL` into a common engine decision path. Keep compatibility wrappers if public callers need them. Do not retain subtly different private/public validation in every layer.
2. Use a typed result containing browser base, local server base, public backend base, API mount/strip decision, selected service IDs, publication target and endpoint generation. Public URL is optional until verified.
3. Derive loopback target from the current owned service/run, never an HTTP query/header or caller-provided URL. Validate backend address before spawning a pair requiring a loopback gateway; do not start a public-bind process and only then discover the gateway rejects it.
4. Normalize prefix as an absolute non-root path, reject escapes/dot segments/query/fragment, and enforce segment boundary matching. Preserve prefix unless `StripPrefix=true`.
5. Implement the matrix in section 3. A server-only frontend fetch must not get `/api`; a Vercel deployment must not get a loopback URL; standalone frontend with no backend gets no invented binding.
6. For external/public endpoint health probes, validate public HTTPS, reject credentials/query/fragment and private/reserved addresses, resolve DNS under a deadline, and verify every address. Connect to a vetted address with original TLS server name/Host; redirects and ambient HTTP proxy are disabled. This avoids resolving a safe hostname once and later dialing a private address after DNS changes.
7. Probe only the configured health path/status with bounded body, three-second request timeout and ten-second overall preparation deadline. Do not send provider credentials to application health endpoints. If backend health requires app authorization, use a separate explicitly scoped health secret; never borrow a provider token.
8. Local health/ownership and public health are distinct fields. An external backend's health result must not mark a nonexistent local backend process running.
9. Extend gateway public-host state with `scope=site|api` and generation. `SetPublicURL` replaces the old public hostname; failure/stop revokes it. Keep registered local listener hosts.
10. For public API scope, reject public-host non-API paths before frontend dispatch. Local-host requests still follow local topology. Browser same-origin checks use the trusted current public scheme, never attacker-supplied forwarded headers.
11. Test CORS and WebSocket origin enforcement on both frontend/backend paths. Use exact allowed origins; no wildcard preview-domain shortcut. A Vercel preview URL discovered after creation requires explicit authorized origin synchronization or clear backend-owned CORS instructions in direct mode.
12. Make endpoint/route/publication revision part of deployment preparation and artifact metadata. On reconnect URL change, mark old public-bound artifacts/preparations stale. Do not automatically deploy or restart the frontend merely because the URL changed.

For Vercel browser requests through the gateway, add one narrowly scoped origin-registration path: preparation explicitly includes permission to register the exact origin returned for that deployment. After provider ownership/URL validation, attach that origin to the current publication generation's runtime CORS set. Union it with configured exact origins; retain at most the current candidate and previous successful deployment origin. On candidate failure/cancel remove its origin; on success retire the superseded origin. Persist the approval and exact origin in the deployment journal so restart can reconstruct it only after revalidating the selected provider identity. This updates origin admission only, never a route or upstream, and does not mutate project revision mid-deployment. Check operation/publication identity before attachment; stop/replacement revokes the runtime set. If the user did not approve registration, show the exact origin and backend/CORS setup action. Direct backend mode remains backend-owned CORS; LocalCloud must not claim it changed that backend's policy.

**Tests:** every row in section 3; server/browser binding distinction; strip/preserve mapping; invalid prefixes; backend port reuse; public API host cannot serve frontend; local site still works after publication stops; old hostname rejected; HTTPS scheme ownership; external DNS rebinding/private redirects; provider transport not used in local mode; old artifact invalid after endpoint generation changes.

### R06. Cloudflare readiness and independent publishing lifecycle

**Files:** `engine/tunnel/tunnel.go`, `tunnel_api.go`, `install.go`, existing readiness tests; project publishing owner; Wails methods/operation state.

1. Use a common tunnel-instance reservation path for both temporary and named modes. Reserve the application publication generation before remote resource creation or child spawn. Do not ignore a failed reservation in the missing-binary path.
2. A publishing run owns context, process, stdout/stderr drains, generation, selected local port, connector status, public health state and last diagnostic. Synchronize all reads/writes; do not rely on `sync.Map` to protect fields inside an instance.
3. Model discovery (`urlKnown`), connector registration, and public reachability separately. `CONNECTED` compatibility status is emitted only when current-generation connector registration and public health both pass.
4. Temporary tunnel output containing a trycloudflare URL does not pass readiness. Parse bounded stdout and stderr for the verified connector-version format, and fail clearly on unexpected/missing registration. Use fixtures from the pinned/selected supported binary version.
5. Register the named public hostname with the gateway **before** public health polling. For temporary mode, register the discovered URL as soon as known, still reporting not ready until all gates pass.
6. Compute public health paths through the resolver. With gateway API stripping, `/health` may map to `/api/health`. Without stripping, a backend health path outside the routed API prefix must be rejected or explicitly changed, not silently probed against frontend HTML.
7. Start publication with a 60-second overall readiness deadline and bounded retries. Cancel all readiness work on process exit, StopPublishing or generation replacement.
8. `StopPublishing` cancels only its publication context, waits for that exact instance, revokes public host/public endpoint state, and leaves application services/gateway-local access untouched.
9. Direct backend exit/stop cancels its publication before the listener can be reused. Gateway publication may keep serving the frontend with API 503. Never stop a newer publication using an old callback's project ID alone.
10. Reconnection uses bounded exponential backoff/jitter, retains last error and distinguishes reconnecting from ready. A new URL revokes the old host and increments endpoint generation. Do not erase terminal failure diagnostics merely by deleting the instance from the manager.
11. Named tunnel and DNS resources retain persisted ownership flags. Stop does not delete them. Separate explicit remove validates IDs, account, hostname and ownership again, and never removes a pre-existing unrelated resource.
12. Starting a local frontend explicitly bound to a direct public backend follows: backend → local health → API tunnel → connector + public health → endpoint snapshot → frontend command/build → local gateway. This is the currently rejected combination; remove its rejection only after this sequence and rollback tests exist.
13. If frontend later fails, preserve healthy backend/API tunnel for diagnostics and report partial. If publication never becomes ready, do not start a frontend with a fabricated loopback substitute for its required public binding.
14. SSE is unsupported on Cloudflare Quick Tunnels. Require named publishing when the user selects an SSE requirement; gateway SSE tests alone do not prove provider support. See the official [Quick Tunnel limitations](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/trycloudflare/).

Connector installation is part of this gate. The current `engine/tunnel/install.go` downloads a moving `latest` release without a catalog digest; do not treat it as already verified. Replace that with a reviewed exact version/platform URL and SHA-256, a redirect-host allowlist, actual byte ceiling, staged download, digest check before execution and atomic versioned activation. Installation is an explicit cancellable operation; starting a tunnel may report a missing binary but must not silently install it. Never overwrite/remove a binary used by a live tunnel. Probe the selected version and use matching registration fixtures. Add mismatch/truncation/redirect/cancel/active-version tests. Keep the implementation in the existing installer initially; R09 may reuse a small verified-download helper if it truly removes duplicated code, without a general installation framework. The legacy Bun `latest` downloader must delegate to R09 before its UI control remains enabled.

**Tests:** duplicate start before named provisioning; URL-only output not ready; registration without reachable API not ready; named host present before probe; wrong frontend HTML never accepted as backend health; stop during spawn/registration/probe/backoff; old generation callback ignored; direct backend port reuse; reconnect host replacement and artifact staleness; StopPublishing preserves FE/BE; local actions make zero provider calls; named owned/unowned cleanup. Re-run gateway SSE/WS tests and live named SSE in R14.

**R06 gate:** public readiness is proved independently of local startup, and publication can start/stop/retry without replacing the application run.

**Verified provider compatibility correction (2026-09-15):** locally managed named tunnels use Cloudflare's `/accounts/{account_id}/cfd_tunnel` create/get/delete resource, with `config_src: "local"` on creation. The old `/tunnels` creation/deletion path was corrected. Explicit removal must verify the remote tunnel account/ID and, for owned DNS, the zone account and exact record hostname/CNAME target before deletion. See the [integration report](flexible-hosting-progress-2026-09-15-r06-integration.md) for official API references and fixture evidence; this is not live provider acceptance.

## 9. R07–R08: Vercel delivery and recovery

**Review repair checkpoint (2026-09-15):** The R07–R09 quick-review findings have been repaired and passed the local regression gate. See [repair evidence and limits](flexible-hosting-progress-2026-09-15-r07-r09-fixes.md) for strict recovery identity/pagination checks, checked static-deployment persistence and restart handling, receipt containment, and pollable/cancellable runtime installation. This supplements the original completion reports below; live provider and Windows runtime acceptance remain outstanding.

### R07. Prepare and execute Git-linked deployments safely

**Files:** `engine/vercel/client.go`, `sync.go`, `endpoint.go`; `engine/projects/transactions.go`; `app_frontend.go`; NEW `engine/vercel/prepare.go`, `recovery.go`; extend existing provider and adapter tests.

#### A. Read-only preparation contract

1. Add paginated project listing scoped to the selected team. Fetch one bounded page per UI request; do not load every project on screen mount. Production code fixes the API base to Vercel; the injectable test base is not a Wails setting.
2. `PrepareVercelDeployment(projectID, expectedRevision)` resolves credentials internally, checks project ownership/revision, resolves the current public endpoint, and performs bounded provider reads only. Local-only endpoints fail before provider calls. Preparation never updates env, creates projects, uploads files or deploys.
3. Return a redacted `DeploymentPreparation`: opaque preparation ID, project revision, delivery mode, selected provider project/team, target, Git source summary or artifact ID, public endpoint/bindings, intended env changes by key/scope, incompatibilities, and expiry. Keep the full trusted snapshot engine-side. Use a five-minute expiry and at most one current preparation per application.
4. Invalidate preparation when project revision, target, provider account/team/project, source selection, endpoint generation or artifact changes. `DeployFrontend` accepts the preparation ID, not a caller-supplied copy of the preview payload. Consume it once under admission; duplicate clicks return the existing operation or an explicit conflict.
5. Target defaults to preview. Preview requires an explicit nonempty branch/ref. Production shows the linked production branch and is a separate deliberate action. Do not deploy another branch merely because that branch has the latest successful deployment.
6. Derive repository identity from the selected project's current Git link. Extend typed provider-specific source structs only after checking the current request schema. Keep numeric repository IDs lossless (`json.Number`, validated decimal text, or raw typed decoding), never `float64`.
7. Implement supported GitHub, GitLab and Bitbucket source variants with recorded response/request fixtures from official schemas. Unsupported Git link types produce a field error before mutation. Do not reuse GitHub fields for another provider or send an old deployment's unvalidated source map.
8. A branch selection means the branch at deployment creation time. Show this in preparation. Do not attach a historical SHA from the latest deployment. Supporting an explicitly pinned commit later requires a distinct UI/config choice; do not claim a branch preview freezes a commit.
9. Read env definitions and calculate an exact change set per binding: key, preview/production target, preview branch, and custom environment IDs. Reject duplicate/ambiguous definitions and shared-target values that would change another environment. Do not silently split shared definitions or overwrite unrelated values.
10. A preparation may show the endpoint value because it is public, but must never return token values, unrelated env values, decrypted secrets or raw provider error bodies. Return error codes with bounded redacted context.

#### B. Mutation sequence and durable state

1. Reserve the application operation and persist a deployment journal before the first provider write. Record operation ID, account/team/project identity, delivery mode, target/ref, endpoint snapshot/generation, config revision, UTC creation/request-start time, approved origin-registration intent, and phase. If persistence fails, make zero provider mutations.
2. Re-read the selected project/Git link and affected env definitions immediately before mutation. Compare with preparation. If changed, fail with `preparation_stale` and request a new preparation; do not silently revise an approved change set.
3. Update only exact authorized env scopes. If the provider returns an env ID, retain it in the journal for diagnostics. Re-read and verify the intended values/scopes before creation. An already-matching env value requires no write.
4. Env changes are not a cross-provider transaction. If a later step fails, leave verified env changes in place, report the exact affected keys/scopes, and preserve the previous deployment. Do not blindly roll back a value another actor may have edited. Retry starts with another read/verification.
5. Persist `creating` before sending deployment creation. Include non-secret metadata with a namespaced operation ID and local application ID in the provider-supported `meta` field; also retain target/source identity locally. Metadata is for correlation, not authorization.
6. Send creation once. A definite validation/auth rejection is failed. A timeout, lost response, cancellation after request transmission, or uncertain server result is `unknown` until reconciled. Never automatically retry creation because the HTTP client failed to receive an ID.
7. On success, persist the deployment ID and URL immediately, before polling. If this persistence fails, keep the earlier durable `creating` record and report unknown; recovery must locate the remote operation.
8. Poll the exact returned deployment ID, scoped to the selected team. Use bounded reads/backoff and a ten-minute checking window. Exhausting that window stops checking and retains the ID; it does not mark a still-running remote build failed.
9. Map provider states explicitly: queued/building → running, ready → succeeded, error → failed, canceled → canceled. Keep provider state separately when useful. Do not infer success from an HTTPS URL being allocated.
10. Finishing an old operation checks operation identity before mutating the current journal. Do not let a late callback overwrite a newer configuration/deployment. Redacted operation history may retain its own result.

If browser bindings are present, verify the browser-to-backend connection separately from provider READY. Apply the approved exact-origin registration from R05 for gateway mode; for direct mode show backend-owned CORS setup and its actual check result. A deployed frontend can be READY while its API connection is not configured. Show both states and do not redeploy merely to fix runtime CORS.

#### C. Recovery after disconnect or restart

1. On startup, convert a durable `creating` record without a deployment ID to unknown. With an ID, resume status reads on user request. Never send another creation automatically during app restore.
2. Add `RecoverFrontendDeployment(projectID, operationID)` as a read-only remote reconciliation operation. Validate it belongs to the current application's retained journal; caller cannot inspect arbitrary deployment IDs.
3. If the ID is missing, list deployments scoped to exact team/project and a bounded creation-time window. Match operation metadata exactly, then confirm target and source identity. Follow pagination up to ten pages/1,000 records or a 30-second deadline; reaching the bound yields unknown.
4. One exact match attaches/persists its ID before polling. Multiple matches remain unknown with a diagnostic. No match immediately after a timeout is inconclusive because listing may lag. Offer a later check; do not claim safe retry from absence alone.
5. A user may deliberately create a new deployment after seeing that the prior result is unknown. Preserve the unresolved record and assign a new operation ID; state that a duplicate may exist. This is an explicit new action, never automatic recovery.
6. `CancelOperation` stops local polling/upload work. With a known remote deployment, say “Stopped checking; deployment may continue on Vercel.” Do not label this as provider cancellation.
7. Verify provider ownership again before attaching recovered results. Account/team changes invalidate preparation and cannot authorize recovery against another account's similarly named project.

**Tests:** first deployment without history; paginated team project selection; all enabled Git source variants; explicit preview ref; production linked branch; exact env target/branch match; shared/custom/duplicate env rejection; re-read conflict; two bindings; no provider call for loopback; no creation on persistence failure; one POST after lost response; recovery with zero/one/two matches; page/deadline bounds; restart with known ID; stale operation completion; cancellation after creation; token redaction.

**R07 gate:** UI-independent preparation → verified env mutation → one creation → persisted ID → check/recovery works against an HTTP fixture server. Live Git delivery remains a separate R14 gate. Verify request shapes against the current [Vercel deployment API](https://vercel.com/docs/rest-api/deployments/create-a-new-deployment), rather than assuming all Git integrations share fields.

### R08. Connect direct static delivery to owned artifacts

**Files:** `engine/vercel/static.go`, `static_test.go`; artifact lease API from R01; project build/deployment orchestration; `app_frontend.go`; NEW static adapter/recovery tests.

1. Keep direct static and Git-linked delivery distinct. Direct upload accepts only static/SPA artifacts, never `.next`, a server bundle, PHP source or an arbitrary directory supplied through Wails. SSR uses Git-linked delivery for Vercel in this release.
2. Preparation selects an existing compatible unlinked static project, or describes an explicit new-project creation. Merely opening the project selector never creates a project. Validate requested name/team locally and show the intended remote creation in Review.
3. For an existing project, read current link/framework/build/install/root/output settings and reject incompatible settings. Do not modify a Git/SSR project into a static project as a side effect. Recheck immediately before creation, including after uploads if they took time.
4. For a new project, persist `creating_project` with intended name/team before the API call. Use documented static-compatible project settings. Persist the returned project ID before uploads. A lost creation response remains unknown; exact name alone does not prove ownership. Do not retry or delete an apparently matching pre-existing project without conclusive ownership evidence.
5. Build the frontend with the resolved public endpoint before preparing its deployment. Build metadata must include project/service/revision, delivery purpose, public bindings and endpoint generation. A local `/api` artifact cannot be relabeled as suitable for a Vercel frontend requiring an absolute URL.
6. `DeployFrontend` acquires the exact owned artifact lease and retains it until upload readers close. Validate metadata against preparation, including endpoint generation. A changed temporary tunnel URL requires an explicit rebuild, not env mutation on Vercel.
7. Replace the production adapter's `[]StaticUploadFile{Data: []byte}` input path with a bounded manifest plus lease-backed file readers. The existing byte-slice helper may remain a small test wrapper; production must not materialize the entire artifact a second time in memory.
8. Validate the complete manifest, file count, byte totals and portable paths before any upload. The manifest comes from staging, but the uploader still enforces its protocol bounds. An uploaded `vercel.json` or source file must not override engine-owned deployment settings; keep provider configuration engine-generated and reject that filename in direct-static output.
9. Calculate Vercel SHA-1 by reading the leased bytes; local artifact identity remains SHA-256. Deduplicate upload requests by SHA-1 plus size and verify matching content metadata. Keep a bounded buffer, stream each file, and hold no registry/store mutex during hashing/network I/O.
10. Upload raw file bytes with the documented digest/size headers and selected team scope. Retry content-addressed uploads at most three times with cancellable backoff; each retry reopens the same leased artifact entry. Never read the mutable build output directory again. See [Vercel file upload](https://vercel.com/docs/rest-api/deployments/upload-deployment-files).
11. Start sequentially. Add at most two workers only if a measured fixture/live acceptance benefit justifies it. Cancellation stops opening files, closes current readers and releases the lease exactly once. In-flight responses may arrive later but cannot attach another operation's state.
12. Create a deployment with manifest references, static-compatible settings and operation metadata. Omit target for preview; set production explicitly. Use the same durable create/recovery path as R07. Do not update provider env for a bundle already built locally.
13. Implement SPA routing as engine-generated deployment routing under the current API schema. Preserve exact assets and API paths before HTML fallback; no catch-all that returns HTML for missing JS or `/api`. If the provider cannot reproduce the selected routing contract, reject that SPA mode with a precise reason until verified. Do not silently ship a broken catch-all.
14. Persist the deployed artifact ID, endpoint snapshot, provider project/team, deployment ID and target. Keep the previous successful deployment reference until the replacement reaches ready. A failure never deletes a previous remote deployment or automatically deletes a newly created provider project.
15. Local project removal cancels its upload and respects its artifact lease; it does not delete remote Vercel resources. For a creation already in flight, retain the minimal unresolved provider journal as a tombstone until reconciled or explicitly dismissed.

**Tests:** no source/secret/outside-root files; stale endpoint/revision/artifact rejection before upload; same bytes after mutable source changes; rebuild while upload holds old lease; cancellation and remove during upload; no whole-artifact allocation; identical-content deduplication; team query on every request; incompatible project settings before/after upload; explicit new-project preparation; unknown project creation; preview vs production payload; exact asset/deep link/missing JS/API routing; persistence failure/lost response/recovery.

**R08 gate:** real local build → immutable artifact → prepared direct upload → provider fixture requests → persisted deployment result is covered end to end. Live static HTML and SPA navigation must pass R14 before claiming direct static Vercel delivery complete.

## 10. R09: managed runtime installation and selection

**Files:** NEW `engine/runtimes/catalog.go`, `manager.go`, `download.go`, `extract.go`, platform-specific file helpers and tests; `engine/process/recipe.go`; project runtime lease integration; NEW `app_runtimes.go`; Settings UI integration in R12.

### A. Catalog and capability contract

1. Use a small checked-in catalog for Node, Bun, Go, FrankenPHP and Astral Python standalone on explicitly tested OS/architecture combinations. Python uses verified `install_only`/`install_only_stripped` distributions, not a full build archive or an invented python.org portable archive. Preserve system Python/PHP support through R03. Follow Astral's [distribution layout](https://github.com/astral-sh/python-build-standalone/blob/main/docs/distributions.rst) when declaring executable paths and archive prefixes.
2. Each entry contains immutable catalog ID, product/version, OS/architecture and any CPU/libc requirement, exact HTTPS URL, permitted redirect hosts, archive format, compressed/extracted byte ceilings, file count, expected SHA-256, executable relative paths, probe argv and expected version pattern. Missing checksum or unsupported platform means unavailable, not an unverified install option.
3. Select release versions and digests from official release assets at implementation time, record source URLs and verification date beside entries, and review supported/security status. Do not copy example versions from this document into production without verification. Catalog changes are code-reviewed releases; no arbitrary remote catalog or “latest” URL at runtime.
4. Verify publisher checksums/signatures where provided while preparing the checked-in catalog. Node publishes signed checksum material; use the project's [binary verification instructions](https://github.com/nodejs/node#verifying-binaries). Runtime installation then compares against the reviewed catalog digest before executing anything.
5. Detect system candidates separately using bounded, scrubbed version probes. Discovery never installs, changes PATH, updates shell files or executes repository scripts. Persist selection by catalog ID for managed runtimes; absolute executable paths are engine-resolved.
6. NEW APIs: `ListRuntimeCatalog`, `ListRuntimeCandidates`, `InstallRuntime(catalogID) -> OperationState`, `RemoveManagedRuntime(catalogID) -> error`. Installation uses global operation admission and per-catalog single-flight, not a fake project ID. Return installed/available/in-use/unsupported states and truthful disk sizes.

### B. Download, extraction and activation sequence

1. Store managed runtimes under the application's private data directory, outside source folders. Derive every path from a validated catalog ID. Open/pin the storage root and use rooted operations; a caller cannot choose a destination.
2. Reserve install identity, check free space against the catalog's conservative budget, and create a unique private staging directory. Free-space checks are advisory; handle ENOSPC safely during writes. Existing working versions remain untouched.
3. Download with HTTPS, bounded connect/response/overall deadlines, catalog host allowlist and at most three safe retries. Validate redirects at every hop, limit to three, and never forward credentials. Installer transport has no provider tokens. Do not use `curl | sh`, PowerShell install scripts, npm global install or OS package managers.
4. Stream to an exclusively created stage file while calculating SHA-256 and enforcing actual compressed bytes. Reject partial/overlong payloads and mismatched digest before opening the archive or running probes.
5. Extract with hard limits on total actual bytes, entries, per-entry size, path depth and elapsed time. Reject absolute paths, traversal, drive/UNC/ADS paths, device files, FIFOs, sockets, setuid/setgid bits and duplicate/case-colliding destinations. Do not trust declared archive sizes or use an unrestricted external extractor.
6. Default to rejecting links. If an official catalog archive requires symlinks, permit only explicitly reviewed internal links: create regular files first, validate the complete link graph for containment/cycles, create links last, and never extract a later entry through them. Reject hard links initially. Windows packages must not silently bypass reparse-point validation.
7. Strip an archive's known top-level directory only as specified by its catalog entry. Reject unexpected executable locations. Set minimal file permissions; do not make every extracted file executable or world-writable.
8. Close file writers, then run the catalog's bounded version probe with provider credentials scrubbed. Compare the actual runtime version/platform with the catalog. A successfully extracted but non-executable binary is failed, not installed.
9. Write an installation receipt with catalog ID, digest, relative executables and version inside the private stage. Atomically activate the complete directory on the same filesystem. On Windows, ensure probe processes/handles are closed before rename. If a valid installation already won the race, discard only this operation's stage.
10. Open installed executables through the validated owned installation. Keep runtime leases for running services, builds and probes. Removal rejects an in-use runtime; it never kills processes to complete removal. Release leases on every failure/cancel/exit path.
11. On restart, revalidate receipts and expected files before advertising installed. Partial stages are not installations. Clean only stage directories whose owned receipt/name/identity can be proven; do not recursively delete unknown directories under a user-selected path.
12. Cancellation deletes only the operation's incomplete stage and leaves any previous installation selected. An update is installing another immutable catalog ID, followed by explicit selection; do not replace the executable of a running process.

### C. Use and tests

1. R03 command compilation resolves the selected installed runtime and acquires its lease before spawning. Missing managed runtime returns `runtime_missing` with the selected catalog ID; it does not silently use a different system version.
2. Node's npm script launcher uses the verified bundled npm JavaScript entry and selected Node executable, including Windows. Preserve package-local executable resolution without exposing provider tokens. Bun uses the catalog's CPU-compatible asset; do not assume every x64 machine supports AVX2. Check [Bun installation requirements](https://bun.sh/docs/installation) when authoring entries.
3. Test local HTTPS/fixture downloads for checksum mismatch, truncation, redirects, timeout, cancel, ENOSPC, archive traversal, symlink graph escape, decompression bomb, duplicate paths and permission stripping. Test concurrent same-ID installs, different-ID global limit, version mismatch, interrupted activation, stale receipt and removal with active leases.
4. Run one real verified install/probe/build on each enabled platform/runtime combination in R14. Mark unsupported combinations unavailable rather than passing tests by skipping silently.

**R09 gate:** no unverified bytes execute, interrupted installs preserve working versions, selected managed runtimes actually drive R03 commands, and removal respects active ownership. No daemon, package-manager wrapper or runtime auto-updater is introduced.

## 11. R10: FrankenPHP classic PHP/Laravel hosting

**Files:** NEW `engine/process/frankenphp.go`, `frankenphp_test.go`; recipe/compiler and scanner metadata; project service startup; runtime catalog; PHP integration fixtures.

1. Treat hosted PHP as one owned FrankenPHP child process per service. Use classic request mode; do not add worker mode, Octane, process pools, automatic queue workers or migrations. Keep an installed compatible PHP CLI for dependency preparation and ordinary development.
2. Validate the explicit document root inside its authorized service root. Laravel requires `public/index.php` and installed `vendor/autoload.php`; generic PHP requires an explicit entry/root. Missing dependencies produce a preparation error and instructions. Do not execute Composer automatically during scan/start or silently serve the repository root.
3. Resolve a verified system/managed FrankenPHP candidate and probe required PHP version/extensions under a deadline before reserving public ingress. Read Composer's bounded manifest for requirements; if requirements cannot be determined reliably, show the unsupported constraint and require explicit correction. Do not treat `php-cli` as a universal replacement for PHP/Composer flags.
4. Generate a private per-run configuration under app storage. Do not load the repository's arbitrary Caddyfile. Use typed Caddy JSON where practical to avoid template injection; if using a Caddyfile, centralize correct escaping and reject control characters/placeholders in user paths. Validate/adapt the generated configuration with the exact selected binary before serving.
5. Set an explicit HTTP loopback listener and allocated port. Disable the admin API, automatic HTTPS and config autosave. Do not rely on `auto_https off` alone to select HTTP; Caddy documents that the protocol still depends on the site/listener configuration. See [Caddy global options](https://caddyserver.com/docs/caddyfile/options).
6. Configure two initial PHP threads, at most two threads, and a five-second queue wait using directives supported by the selected release. Keep memory/CPU enforcement in the common process limiter. Verify these directives with the actual binary and [FrankenPHP configuration documentation](https://frankenphp.dev/docs/config/); unsupported directives must fail preflight.
7. Route only through the selected document root. Deny dotfiles, `.env`, VCS, backup/config/source-private paths and direct access to application-private directories. Disable directory browsing. Test encoded paths and symlink escapes; do not assume a root directive alone confines symlinks. For this release, reject document-root symlinks/reparse points that could expose private files, including Laravel's optional public storage link, with a clear explanation until an explicit safe storage mapping exists.
8. Set PHP `display_errors=Off`, `display_startup_errors=Off`, `expose_php=Off`, `log_errors=On`, and direct errors into bounded process logs. Keep configuration files free of embedded secrets; inject authorized service env at spawn. Never return PHP stack traces as LocalCloud error pages.
9. Hosted Laravel requires production/debug-off behavior. Inject `APP_ENV=production` and `APP_DEBUG=false` as owned hosted-mode values, but detect an existing config cache and explain that it can override env. Do not claim the override worked solely from process env. Require the user to prepare a compatible cache or remove/rebuild it explicitly; do not rewrite `.env`, create keys, run migrations or clear caches automatically.
10. Trust forwarding information only from the owned local gateway path. Preserve the gateway's header-scrubbing policy. Document exact framework trusted-proxy configuration required for its selected version; never recommend trusting arbitrary Internet sources. Verify generated redirects/cookies use the actual public HTTPS scheme behind publishing.
11. Start through the service owner with app/service/run identity, runtime lease, process limits and health probes. Stop through the common cancellation/process-tree path; remove only the run's private config after the child exits. A PHP service failure must produce the same partial/gateway-503 behavior as another backend.
12. Bind-loopback and private-file rules are correctness boundaries; application PHP still runs as the user's OS account. Do not describe native FrankenPHP hosting as an untrusted-code sandbox.

**Tests:** path with spaces/quotes; invalid config before spawn; only loopback listener; admin port absent; no automatic HTTPS listener/certificate operation; `/index.php` and Laravel route success; dotfile/traversal/symlink denial; debug/cache mismatch; missing extension/dependencies; queue bound; limit/OOM propagation; trusted HTTPS redirect; stop and restart cleanup; no provider token in child env.

**R10 gate:** generic PHP and a prepared Laravel fixture serve real requests and stop cleanly on each advertised platform. Current [FrankenPHP distribution documentation](https://frankenphp.dev/docs/) includes Windows packages; inspect the actual selected package layout and dependencies rather than assuming Linux's single-file layout applies to Windows.

## 12. R11: optional Docker execution

**Files:** NEW `engine/docker/client.go`, `compose.go`, `policy.go`, `manager.go`, corresponding tests; project service owner integration; Docker config fields in the R02 schema; NEW Wails capability/preparation adapter.

### A. Supported scope and preparation

1. Docker remains an explicit per-service execution choice. Native stays the default. Detect CLI version, Compose v2 capability, current context and daemon reachability separately. Missing CLI, unreachable daemon and denied socket access are different user errors. Do not install Docker, change groups/socket permissions or start a daemon.
2. Support only a local daemon endpoint on the current machine in this release: a validated Unix socket or Windows named pipe. Reject SSH/TCP remote contexts and inherited overrides that point elsewhere. Record the chosen context/endpoint in preparation; recheck before action. Distrobox filesystem visibility can differ from the daemon host: verify selected bind paths are actually accessible to that daemon and report mapping failure before claiming ready.
3. A selected Compose service maps to one existing LocalCloud frontend/backend/web service. A pair may select exactly two services. Automatic extra dependencies, sidecars and arbitrary orchestration graphs are outside the two-service model. Reject a selected service whose required dependency is not selected; never start it silently.
4. Accept explicit local Compose file(s) within authorized roots and selected service names. Reject remote `-f` URLs, `include`, external `extends`, undeclared profiles and external resources in the initial supported subset. Reject unselected dependencies even when Compose would normally start them.
5. Read bounded source files, inspect unsupported constructs, and invoke `docker compose config` with structured argv and explicit project directory/files. Normalize using a pinned/tested Compose version and JSON output; this command is read-only but may resolve inputs. Do not print its env-expanded output or use `config --environment` in logs. See [Compose config behavior](https://docs.docker.com/reference/cli/docker/compose/config/).
6. Initial env policy rejects implicit `.env`/`env_file` consumption and unresolved interpolation. Require public non-secret variables explicitly in the LocalCloud editor; service secrets use owned references. Prevent ambient `COMPOSE_*`, `DOCKER_HOST`, `DOCKER_CONTEXT` and provider credentials from changing evaluation. Pass the intended local context explicitly and use an empty explicit env file where supported.
7. Validate the full normalized model, then generate an app-owned canonical Compose JSON containing only selected services and supported fields. Never validate one file and later run mutable user Compose files. Escape literal `$` values for Compose's second interpolation pass and verify normalization of the generated file matches the intended model before `up`.
8. NEW `DockerPreparation` is engine-owned and revision/fingerprint-bound, like other preparations. Return selected services, image/build actions, local ports, mounts, limits, daemon identity and policy errors. Do not return secret values or the raw canonical document.

### B. Enforced normalized policy

| Field / capability | Initial policy |
|---|---|
| Network mode | Default app-owned bridge; reject host/container/service namespace sharing |
| Privileges | Reject privileged, devices, added capabilities, unconfined security profiles, host PID/IPC, custom runtimes |
| Container identity | Reject user `container_name`; generate project name and reserved ownership labels |
| Published ports | Engine-generated `127.0.0.1:<owned-port>:<declared-container-port>/tcp`; reject public/unspecified host bindings, port ranges, UDP and extra ports |
| Bind mounts | Canonical authorized service paths only; read-only by default; each writable subpath must be explicit in Review; reject sockets, daemon pipes, device paths and storage/keyring directories |
| Named volumes | App-owned names only; reject external/pre-existing adoption; never remove volumes during stop/remove |
| Networks | App-owned bridge only; no external network attachment or arbitrary driver/options |
| Secrets/configs | Reject Compose external secret/config sources; resolve only LocalCloud-owned service references |
| Restart policy | Disabled/`no`; lifecycle remains owned by LocalCloud; no background resurrection after Quit |
| Resource limits | Require supported memory/CPU/PID limits; verify applied values by inspect; report actual support |
| Images | Show exact selected image/tag/digest; pull is explicit operation, not scanner behavior |
| Build | Explicit local context and Dockerfile inside authorized roots; reject remote contexts, SSH forwarding, host networking, privileged entitlements and undeclared build secrets |

Image build commands and container entrypoints are application code; do not reinterpret them as host shell commands. Docker access may confer broad host privileges, so these checks constrain generated actions without promising isolation from a malicious user controlling the same daemon.

### C. Run, health and cleanup sequence

1. Reserve app/service/run identity and persist a minimal owned Docker run receipt before creating resources: local daemon identity, generated Compose project name, application/service/run IDs and canonical config fingerprint. Namespace names using validated IDs plus a short random run suffix; never user display names alone.
2. Acquire required build/runtime operation admission. If the UI action includes pull/build, show it explicitly and run bounded commands with cancellation and redacted output. Existing images do not authorize a silent network pull on Start locally. A missing image returns an actionable pull/build requirement.
3. Start only selected services with explicit owned project name/file and dependency expansion disabled. Use detached mode; successful Compose CLI exit means resources were requested, not healthy. Track returned/inspected container IDs with exact ownership labels and daemon identity.
4. Never use a Compose CLI PID as a service PID. Poll/subscribe to container state with bounded retry and one shared manager watcher where practical. Run the same owned loopback HTTP readiness check as native services; a container health check alone does not prove the configured route is reachable.
5. Confirm published mappings and resource settings by inspect before marking ready or attaching a tunnel. Unexpected public mappings or missing limits fail the run and stop only its newly created owned containers.
6. Stream logs through bounded service log buffers, tagged with run identity; include stderr and cap lines. Obtain container metrics from Docker; represent missing metrics as unavailable. Do not attribute all daemon CPU to a service.
7. Integrate gateway availability with current container/run health. Container exit or stop revokes direct publication before its host port can be reused. Old watcher events cannot resurrect a replacement run.
8. Stop uses captured exact owned IDs, verifies labels again, applies the remaining shared shutdown deadline, and escalates to killing only those containers if needed. Do not run broad `compose down`, prune commands, `--remove-orphans`, `down -v`, or kill by a name prefix.
9. Remove only owned stopped containers and disposable app-owned networks after verifying no unrelated attachments. Preserve named volumes and images. If ownership cannot be proved, leave the resource and report it.
10. On restart, list only resources with the reserved application ownership label and confirm daemon/receipt identity. Display stale owned resources for explicit stop/recovery; do not silently adopt unrelated containers or start services. Recovery verifies the stored config fingerprint and actual ports before attaching gateway health.
11. Private canonical configuration/secret files exist only while needed, with private permissions; clean them after commands finish unless needed for controlled stop (prefer ID-based stop). Never store provider tokens there. Document that service env is visible to users with daemon access.

**Tests:** CLI/daemon distinction; remote context rejection; hostile ambient env; changed Compose between preparation/run; interpolation escapes; dependencies/profiles; public port/host network/socket/privileged rejection; symlinked bind roots; exact service selection; generated labels; inspect mismatch cleanup; Compose exits before health; old container event; stop only owned ID; persistent volume preserved; crash recovery; Distrobox bind-path mismatch; secret-free diagnostics.

**R11 gate:** a selected standalone service and FE/BE pair run through real local Docker, gateway health and bounded stop, while an unrelated container and volume remain untouched. Do not claim optional Docker support complete from command-string unit tests.

## 13. R12: complete the user journey and useful settings

**Files:** `frontend/src/components/AddProjectModal.tsx`, `EditRunModal.tsx`, `FrontendConnection.tsx`, `ProjectCard.tsx`, `LogTerminal.tsx`; `screens/DropZone.tsx`, `Launching.tsx`, `ProjectDetail.tsx`, `Settings.tsx`, `Dashboard.tsx`; `App.tsx`, `types.ts`, `i18n/strings.ts`; existing focus/navigation hooks; Wails adapters and generated bindings. Add focused components under `components/` only when a screen has a coherent reusable section.

### A. Bridge and state ownership first

1. Finish the enabled engine APIs and generate Wails bindings from the same source before editing their consumers. Preserve old signatures as delegating compatibility wrappers where used. Do not hand-edit generated DTOs or add `any` casts to suppress missing fields.
2. Introduce a small typed capability DTO from the engine: supported recipes/execution kinds, runtime availability, Docker CLI/daemon status, provider connection storage mode, static/platform readiness and tray availability. Unsupported capabilities show a reason; they must not expose a working-looking action.
3. Reuse the existing application snapshot stream/polling. If operations need polling, use one bounded poll per visible active operation, stop on terminal state/unmount, and refresh from engine state after WebView reload. Do not create separate polling loops in every card, modal and settings panel.
4. Keep saved config, draft form and runtime snapshot separate. Forms retain `expectedRevision`. A save conflict preserves the draft and offers reload/review; it must not silently overwrite newer nested service config.
5. UI disable rules mirror engine validation for clarity, but engine validation remains authoritative. A direct Wails call must reject the same unsafe configuration/action.

### B. Four-step import/edit flow

| Step | Required fields and behavior | Continue condition |
|---|---|---|
| 1. Source | Native folder picker/drop; bounded discovery; select one web/FE/BE or FE+BE; authorize additional roots explicitly; show ambiguous candidates | Supported topology and authorized roots |
| 2. Run | Per-service runtime source/version, native/Docker, recipe or structured command, dev/preview choice, listener/port, health path, resource limits; show computed command | Every enabled service validates; missing prerequisites have an action |
| 3. Connect and publish | Managed/local/external backend choice; browser/server binding keys; API mount/strip; optional publication target/mode; Vercel mode/project/team/target/ref only when selected | Endpoint/routing combination valid; local mode needs no provider token |
| 4. Review and act | Service processes, local URL, browser/server API bases, public routes, connector count, build/install/pull requirements and remote mutations | Exact chosen action can be prepared |

Implementation sequence:

1. Replace single-runtime assumptions in the current modal with one draft `ProjectConfig` and a selected service editor. Use stable service IDs; switching tabs must not recreate IDs, reset sibling values or overwrite hidden fields.
2. Do not execute manifests on drop. Display detected recipes with confidence/reason, and require an explicit role when ambiguous. A monorepo root must not automatically select every package or install dependencies.
3. Offer “Recipe” and “Custom command” as the two command authorities from R02. Recipe-derived argv is a readable preview. Custom editing uses executable plus argument rows, not a shell command string. Switching modes requires an explicit form action and preserves a draft for discard.
4. Show the browser entry URL as the gateway URL for local pairs. Internal ports belong in service details, not competing “Open app” buttons. For a standalone backend, label the open link API/health as appropriate.
5. Show the strip-prefix example concretely: browser `/api/users` → backend `/users` or `/api/users`. Server binding preview must be absolute. Explain that publishing the API route exposes it even when its process listens on loopback.
6. Keep local defaults private: publishing off; Vercel unselected; no background provider validation required to start. Saved publication credentials/preferences do not change the meaning of Start locally.
7. Review offers actions with exact semantics: **Save**, **Start locally**, **Build and preview**, **Publish website**, **Publish API**, **Deploy to Vercel**. Do not combine all of them behind a generic Deploy button.
8. Build and preview sequences R04 build completion then exact artifact preview; failed build shows logs and retains the last static preview. If SSR must stop first, show that before executing. Never promise a seamless SSR rebuild.
9. Publishing actions show site/API scope and required startup work. A local frontend requiring a public backend uses the explicit R06 sequence. A saved public requirement cannot make Start locally silently create a tunnel; local start returns a clear prerequisite message with the Publish API action.
10. Deploy to Vercel opens the read-only preparation result. Preview is default; production has a clearly labeled action. Execution uses the preparation ID; stale preparation sends the user back to an updated Review, preserving form choices.
11. Missing runtime installation, Docker pull/build or dependency preparation must be a visible action. Do not bury unrelated side effects in loading spinners or automatically run project scripts after discovery.

### C. Project detail and error recovery

1. Display one application header and a compact service list. Each service shows role, mode, actual status, readiness, last error, and its own Start/Stop/Restart/log selection. A running backend with a failed frontend is Partial, not globally Stopped or Ready.
2. Show separate Local access, Publishing and Vercel deployment sections. Local health, connector registration, public reachability and Vercel build state are separate facts. A tunnel URL allocation alone must never turn every status green.
3. Active operations show phase and measured progress, with Cancel/Stop checking labels appropriate to the operation. Reloading the UI attaches to the same operation ID; it does not resubmit it.
4. Provide Stop publishing and Stop application as separate controls. Stopping frontend preserves backend and permitted API publication. Stopping backend leaves frontend content available and explains API 503.
5. An unknown deployment shows retained operation/deployment IDs, Check again, and the R07 explicit-new-deployment warning when relevant. Do not replace unknown with a transient toast that disappears before the user can act.
6. Logs filter by service and operation; keep existing bounded buffering/virtualization. Preserve chronological identity and show dropped-line counts when applicable. Autoscroll only while the reader is at the bottom; do not reset selection on every snapshot.
7. Port-in-use, health timeout, stale script, missing runtime, incompatible Vercel project and external endpoint failures each identify the affected field/service and a concrete recovery action. Do not expose raw Go structs or provider token-bearing response bodies.
8. Keep user-triggered remote URLs validated before `BrowserOpenURL`: allow HTTP(S) browser links only, reject credentials/control characters and arbitrary URI schemes. Artifact paths or provider API base URLs are never links supplied by WebView input.

### D. Settings with an actual consumer for every control

Use five groups. Route/command/deployment-target settings stay in the application editor.

| Group | Keep / implement | Required functional proof |
|---|---|---|
| General | Theme, language, close behavior; notifications only for implemented events | Theme preview/discard works; language persists; close behavior reaches engine; real crash/publication notification obeys preference |
| Defaults | New-service CPU/memory and preferred runtime source/version | A newly imported service receives them; existing applications remain unchanged; impossible defaults validate |
| Runtimes | System candidates, managed install/version/disk usage/in-use/remove; Cloudflared installation/status | Uses R09 or the hardened connector installer; cancel and restart state work; active versions cannot be removed |
| Connections | Vercel/Cloudflare account scope, connected/test status, session vs keyring storage, disconnect | Tokens are write-only; test is explicit/bounded; disconnect explains affected active operations without deleting remote resources |
| Diagnostics | App/build/platform versions, limiter/tray/Docker capability, redacted logs export, paths with explicit open action | Values come from engine/build info; export excludes tokens/secret env; unavailable metrics say unavailable |

1. Remove controls without an implemented consumer. In particular, do not persist a notification toggle unless the engine/event handler actually reads it. Do not display a fake runtime preference that is ignored during import.
2. Consolidate durable engine-used preferences in typed core config: close behavior, resource/runtime defaults and notification preferences. Appearance/language may remain frontend-owned using existing theme/i18n hooks. Migrate old localStorage preferences once through an explicit typed save; do not create two writable sources for the same setting.
3. Extend the config loader/save validator and clone logic for new preferences. A settings save must preserve unknown-to-that-screen valid fields and all project service state. Replace the current `as any` config assembly with generated types and a typed update adapter.
4. Keep draft/save/discard behavior coherent across tabs. Save success appears only after persistence succeeds. A config read failure disables destructive/default-replacing save and offers retry. Theme preview resets on discard/unmount.
5. Runtime operations continue if the user navigates away; the page shows their current engine state when reopened. Replace legacy download buttons with wrappers into the verified installer where applicable. Cloudflared remains its own connector capability, with verified download and readiness version support.
6. Provider disconnect removes the selected stored connection only. If a request is active, cancel its local work and preserve unknown provider results. Existing named resources/deployments remain remote. Do not make disconnect a tunnel/DNS/project deletion action.
7. Show actual memory/CPU enforcement availability; a soft monitoring threshold must not be described as an OS hard limit. Defaults are bounded by validated platform capabilities and policy ceilings, not just slider positions.
8. Use build-injected version/commit information when available; remove hardcoded release claims such as `0.1.0-dev` from authoritative diagnostics. A development build may explicitly say unknown/dev.

### E. Visual and accessibility implementation

1. Keep the existing design tokens and component system. Use restrained surfaces, clear type hierarchy, aligned form labels and a single primary action per section. Remove decorative gradients, repeated status cards and motion that do not help the user make a decision.
2. Fit the main journey at the existing 1024×768 window and a narrower supported width; long paths, branch names and errors wrap/truncate accessibly without hiding actions. Avoid nested scrolling panels when a normal page scroll suffices.
3. Reuse `useDialogFocus` and unsaved-navigation handling. Every modal has a visible title, correctly associated labels/errors, initial focus, keyboard operation, Escape behavior and focus restoration. Destructive stop/remove controls have distinct labels.
4. Status must include text, not color alone. Respect reduced motion and maintain readable contrast/focus indication in light/dark modes. Move focus to the first invalid field on submission, without clearing sibling state.
5. Test interactions with Testing Library: complete local pair import; recipe/custom toggle; preserve sibling fields; local start without credentials; static rebuild failure; invalid private Vercel endpoint; stale preparation; Stop publishing vs Stop app; settings save failure/discard; reload operation; unknown deployment; keyboard navigation.
6. Capture/review actual desktop screenshots for Source, Run, Review, partial failure, deployment unknown and Settings at target sizes. Browser screenshots with mocked bindings are useful UI evidence but do not prove Wails integration.

**R12 gate:** a user can create, run, inspect, stop, edit and recover every enabled topology without editing persisted JSON. Every settings control has a tested consumer, and no UI action suggests an unavailable backend capability works.

## 14. R13: tray, single instance and recoverable desktop lifetime

**Files:** `main.go`, `app.go`; NEW `desktop_tray.go`, platform adapter files and lifetime tests; core settings; desktop build configuration if a small dependency is required.

1. Keep Wails v2 for this task. Inspect installed v2 options/runtime source and use its `SingleInstanceLock` and close callbacks. Do not import a Wails v3 tray example into v2 or migrate frameworks to obtain a tray icon.
2. First make a minimal Linux/Windows tray integration experiment outside application lifecycle code. Choose one maintained, pinned tray dependency only after proving compatibility with Wails' event loop on both platforms. Record dependency/version, event-loop ownership, native library requirements and test evidence in `docs/desktop-tray-integration.md`. This is a bounded dependency decision, not permission to ship an untested adapter.
3. Hide platform differences behind a small tray adapter: initialize, availability change, show/hide menu state, destroy. Tray callbacks request Wails window/lifecycle actions through supported application-context dispatch; they do not mutate registry maps or directly manipulate GUI objects from an arbitrary goroutine.
4. Create a stable single-instance identifier. A second launch brings the first window forward and exits without starting another registry/tunnel/process set. Do not interpret second-instance arguments as commands to execute or auto-import untrusted paths.
5. Keep application operations attached to the process/application context. Closing or hiding the WebView does not cancel its services/builds. The window is a client of engine state, so reopening refreshes snapshots/operations.
6. Close behavior defaults to hide only after a functioning tray is available. If the tray host is unavailable, prevent inaccessible background mode: retain/show the window and offer explicit Quit, or apply a clearly selected stop-and-quit preference. Do not unconditionally set `HideWindowOnClose=true` before capability detection.
7. Menu actions are Open LocalCloud, Stop all applications, Quit LocalCloud. Open restores/focuses the main window. Stop all leaves the desktop process available. Quit is one idempotent asynchronous shutdown path with a 20-second overall deadline, shared by menu/window/OS shutdown paths.
8. Quit stops accepting new work, cancels operations, revokes publishing, drains gateways, stops owned processes/containers, flushes minimal durable journals and closes stores/runtime leases. Cleanup across projects is bounded in parallel; never give each project another independent 20 seconds sequentially.
9. Avoid callback recursion: distinguish user close, hide and explicit quitting flags under synchronization. OnBeforeClose must not block the GUI thread waiting for child shutdown. Start cleanup once, then invoke final quit on completion/deadline.
10. Unknown provider operations remain journaled through Quit. A shutdown timeout records the unfinished owned resources for diagnosis/recovery; it does not claim they stopped. Never kill arbitrary stale PIDs without current process identity checks.
11. Detect Linux tray-host loss where the selected integration allows it; restore a recoverable window or report loss while open. Test CachyOS/Distrobox with the actual session D-Bus and tray host. Failure to expose the host session correctly is an environment limitation, not a reason to install an OS service.
12. Do not add launch-at-login, systemd services, Windows services or a background daemon in this release. Those require separate lifetime/install/uninstall design.

**Tests:** close keeps local HTTP serving; reopen reflects same run; second launch activates first; tray missing never strands hidden app; stop all vs quit; simultaneous close/quit idempotence; build/upload/publish during quit; bounded shutdown with hung child/WS; unknown journal after restart; Windows Job Object cleanup; Linux host-session/tray behavior.

**R13 gate:** actual Windows and Linux desktop runs demonstrate recoverable close/reopen and explicit bounded Quit. A headless build or mocked tray test alone does not complete this task.

## 15. R14: platform, provider and performance acceptance

**Files:** extend `.github/workflows/build.yml`; add small deterministic fixtures under NEW `localcloud/testdata/hosting/`; add NEW `docs/flexible-hosting-acceptance.md` containing actual evidence. Fixtures must not contain production credentials or require an external provider for normal CI.

### A. Fixture inventory and evidence format

1. Create minimal fixtures for static HTML/SPA, Vite FE + HTTP BE, SSR FE performing a real server-side backend fetch, Node/Bun, Python FastAPI/Flask, Go, generic PHP, prepared Laravel and optional Compose FE/BE. Prefer small deterministic fixtures; do not add a large sample product or fetch dependencies during unit tests.
2. Pin fixture dependencies and document any explicit install command. Scanner tests use bounded manifests without running them. Runtime acceptance uses installed dependencies and actual child processes. Missing prerequisite means not run with reason, not pass.
3. Record each acceptance row as `passed | failed | not_run | unsupported`, with date, OS/architecture, tool/runtime versions, exact command/user actions, observed HTTP/state result, cleanup result and artifact/screenshot/log reference. Redact secrets and personal provider data.
4. Initial desktop release targets are Linux amd64 and Windows amd64. Other targets require their own verified runtime catalog, platform tests and release build before advertising support. Distrobox is an additional Linux environment check; it does not substitute for Windows or a native desktop run.

### B. Required acceptance matrix

| ID | Scenario / trigger | Observable success | Required level |
|---|---|---|---|
| ACC01 | Import legacy v1 and current v2 config, save, restart | IDs/settings preserved, backup exists, services stopped, schema v3 valid | Automated migration + desktop |
| ACC02 | FE-only and BE-only local start | Correct local URL; zero provider calls; no invented sibling | Real process + desktop |
| ACC03 | Managed FE/BE local pair | Browser uses one local gateway; API request succeeds; no tunnel process/resource | Real HTTP + desktop |
| ACC04 | SSR local pair | Browser relative binding and server absolute fetch both work | Real SSR fixture |
| ACC05 | Build static A, serve A, failed build B, successful build C | Failure preserves A; C activates at same URL; held A request finishes | Automated lease/HTTP + desktop |
| ACC06 | Build/output malicious symlinks, FIFO, growth, traversal | Bounded rejection, no outside bytes, no hung goroutines/processes | Automated Linux + actual Windows equivalent |
| ACC07 | Stop BE; unrelated process takes its port | API returns 503; FE remains; old service cannot become healthy | Real race/lifecycle integration |
| ACC08 | Publish website for local pair | Only gateway tunnel; both intended site/API work over public HTTPS | Live Cloudflare |
| ACC09 | Publish API via gateway, then stop publishing | Public FE paths 404; API works; after stop both local services remain | Fixture + live Cloudflare |
| ACC10 | Temporary tunnel discovery, disconnect, replacement URL | Registration/reachability distinct; stale URL/preparation/artifact revoked | Fixture + live temporary tunnel |
| ACC11 | Named SSE and WebSocket | Stream/upgraded connection works; bounded stop closes it | Gateway test + live named tunnel |
| ACC12 | Git Vercel preview, first deployment, exact branch | Correct source/scope; endpoint used; ready state verified | Fixture + live Vercel |
| ACC13 | Creation succeeds remotely but response is lost | No automatic duplicate POST; exact operation can recover or remains unknown | Fault-injection fixture; live check if practical |
| ACC14 | Direct static HTML and SPA preview to Vercel | Exact built bytes and endpoint; assets/deep links work; missing JS/API not HTML | Artifact fixture + live Vercel |
| ACC15 | Local FE using direct public BE; local FE using external BE | Correct explicit endpoint sequence; no unintended FE publication | Real fixture + live tunnel/external test endpoint |
| ACC16 | Managed runtime install/cancel/restart/remove in-use | Digest enforced; working runtime retained; lease blocks remove | Fixture + each enabled real runtime/platform |
| ACC17 | FrankenPHP generic PHP and Laravel | Correct routes, private paths denied, debug off, bounded stop | Actual supported binary/platform |
| ACC18 | Docker standalone/pair alongside unrelated container | Loopback mappings and limits; only owned resources stop; volumes retained | Actual local Docker |
| ACC19 | Close/reopen, second launch, Quit during work | Same runs after reopen; no duplicate owner; bounded explicit shutdown | Actual Linux/Windows desktop |
| ACC20 | Settings change/save/discard/reload | Every preference affects its intended consumer; no nested service loss | React behavior + desktop |
| ACC21 | Missing keyring/session restart/provider disconnect | Truthful storage status, missing secrets actionable, no token in logs/builds | Platform keyring + fixture |
| ACC22 | Sustained HTTP/log/build pressure and repeated start/stop | Enforced bounds, responsive UI, resources return to baseline | Measured local load |

For live provider rows, use explicitly authorized disposable projects/domains and record ownership before creation. Preparation and local fixtures can be completed without a provider account. If credentials, platform or authority are unavailable, retain `not_run` and keep the corresponding release claim incomplete; do not fabricate success or delete unrelated resources to clean up.

### C. Performance and security acceptance procedure

1. Measure a release build on a documented machine. Record idle CPU/RSS, then local pair CPU/RSS, 100 concurrent short requests, one SSE/WS stream, and a 100 MiB artifact build/upload fixture. Record elapsed time, p50/p95 request latency, allocations/peak RSS where available and final open descriptors/handles/goroutines.
2. Ensure HTTP bodies and uploads stream: increasing artifact size must not allocate another full artifact-sized byte slice. Use Go allocation/heap profiles to find copies; optimize only the measured path. Keep the established hard bounds in section 4.4.
3. Repeat local start/stop and static rebuild 20 times. After a short settling interval, no owned child/listener/stage/runtime lease remains after stop; retained memory/log/history is bounded. Compare against a baseline with tolerances explained in evidence, not a hard machine-independent RSS number.
4. Keep local UI interaction responsive during build/upload/install. No provider request, archive extraction or registry-wide lock should block a click/state snapshot for its operation's full duration. Investigate sustained blocking over 250 ms in ordinary snapshot/admission paths on the documented machine; this is an investigation threshold, not a universal network performance promise.
5. Run race tests, static vetting and the relevant adversarial fixtures. Verify provider token scrubbing, owned-root access, exact CORS/origins, public-host revocation, no ambiguous-create retries and owned cleanup. Do not add unrelated security tooling as a replacement for these boundary tests.
6. Audit dependencies actually added for archive/tray support, pin versions and record their licenses/platform requirements. Avoid broad dependency upgrades in a functional task unless required to resolve a concrete incompatibility/security issue.
7. Update README's support table to the evidence actually obtained. Current README contains broad earlier “implemented and verified” claims; replace them with feature/platform/provider distinctions, and link the acceptance report. Do not carry historical green claims into the new release by copying the old table.

**R14 gate:** every advertised capability has passed its required acceptance level, all unavailable rows are visible, and the release documentation matches the tested source/build. H15 remains incomplete while mandatory live/platform acceptance is not run.

## 16. Verification commands and environment rules

These are commands for the **future implementation**, not tests claimed to pass when this plan was written. R00 must repair the known compilation failure first. Run from the specified directory; use the repository-selected Go toolchain, not the system Go outside the module.

### 16.1 Inspect and restore the baseline

From the repository root:

```bash
git status --short
git diff --check
```

From `localcloud/`:

```bash
go version
go env GOVERSION GOTOOLCHAIN
GOCACHE=/tmp/poorcloud-gocache go test -run '^$' ./engine/process
```

Expected at entry: the missing artifact symbols in section 2.1. Expected after R00: compile succeeds. Keep Go 1.26.8 or a deliberately reviewed supported newer patch that includes the required rooted-filesystem fixes. Do not downgrade to 1.23/1.24 just to match an old README or host install.

### 16.2 Focused and complete Go checks

Run only packages relevant to each task first; the following is the full integration checkpoint from `localcloud/`:

```bash
GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./engine/...
GOCACHE=/tmp/poorcloud-gocache go vet ./engine/...
GOCACHE=/tmp/poorcloud-gocache go test -race -count=20 -timeout=180s ./engine/projects -run '^TestApplicationStopDuringHealthCheckDoesNotResurrect$'
```

Tests must use `t.TempDir`, injected config paths, local fixture servers and session/test secrets. Audit new tests so they do not read/write a user's real persisted project registry/keyring or contact providers. If a legacy integration command needs `XDG_CONFIG_HOME`, use a unique temporary directory for that run; never replace the user's `HOME`.

On Linux with installed GTK/WebKit 4.1 development libraries and frontend assets built:

```bash
GOCACHE=/tmp/poorcloud-gocache go test -tags webkit2_41 -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet -tags webkit2_41 ./...
wails build -tags webkit2_41
```

The existing Wails build regenerates bridge files. Inspect generated changes, then repeat affected TypeScript checks. Do not suppress binding generation to hide a mismatched DTO. If a toolchain/dependency download or sandbox restriction blocks a required command, report the exact error and use the environment's approval mechanism; do not bypass it or call the check passed.

### 16.3 Frontend checks

From `localcloud/frontend/`, install from the lockfile if dependencies are missing, then check:

```bash
npm ci
npm run typecheck
npm test
npm run build
```

Do not reinstall dependencies on every small edit when the existing installation matches the lockfile. A React test that mocks Wails only proves the UI interaction; retain adapter/real desktop evidence for the corresponding engine effect.

### 16.4 Windows and CI

From `localcloud/` on Linux, these are compile-only checks:

```bash
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 go test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
```

On an actual Windows runner, run `go test -race -count=1 -timeout=180s ./engine/...` with the required compiler/toolchain, the root adapter tests, frontend checks and `wails build`. Add actual filesystem reparse/handle cleanup and process Job Object tests. If symlink privileges are unavailable, report those cases not run and provide a suitable Windows test host before enabling the affected capability.

Update CI to run adapter tests (the current Linux desktop job only compiles the root package), new packages and real Windows engine tests. Keep toolchain selection in `go.mod`. Use ordinary push/PR checks for local tests; live provider acceptance is explicit/manual and must not expose provider secrets to untrusted fork code. Desktop tray interaction still requires an interactive host test.

## 17. How an implementing agent must execute one task

Use the following procedure for every R task:

1. Read this document's authority, contracts, relevant task and dependencies. Inspect the current named files; do not assume the baseline is unchanged after another implementer works.
2. Record the current compilation/test state and the exact acceptance cases to add. If a prerequisite is incomplete, work on that prerequisite first. Do not build an adapter around an insecure/missing foundation.
3. Write the smallest failing boundary/integration test that distinguishes the required behavior from the current behavior. Add deterministic hooks only at actual I/O boundaries (clock, dialer, filesystem operation, process spawn); do not add public test-only knobs to Wails.
4. Implement the typed engine boundary, then ownership/cancellation/error behavior, then persistence, then adapter/UI. Keep resource cleanup in the same owner as resource creation. No unrelated refactor or broad dependency update.
5. Run focused tests, inspect the diff and exercise failure/cancel/stale-owner paths. After the task's focused gate passes, run the relevant wider integration checks once. Repeat wider checks only after new changes or unresolved failures justify it.
6. Generate bindings when contracts change. Update field validation, clone/migration tests and consumers together; never leave two conflicting sources of truth temporarily enabled.
7. Record task completion evidence in a dated progress note, link it from section 20, and identify the exact next task. Include any unsupported/not-run platform cases. A “done” checkbox without evidence is invalid.
8. Before handing off, leave a compilable tree if implementation was authorized. If interrupted, report exact partial edits, compile failures and the next repair action as this plan does for R00. Never conceal incomplete source behind a previously built binary.

Copyable task prompt:

```text
Implement R__ from docs/flexible-hosting-execution-plan.md.
That document is the remaining-work source of truth. Read sections 1–5,
the selected task, its prerequisites, and sections 16–20 first.
Inspect the current worktree; preserve unrelated and untracked changes.
If a prerequisite gate lacks evidence, complete it before this task.
Implement only the authorized task and necessary integration. Use the
specified contracts, ownership, bounds and failure behavior. Do not weaken
tests, silently change scope, introduce a second registry, or expose an
unsupported capability. Run the focused and relevant integration checks.
Record exact commands/results, files changed, platform/provider gaps and
next task in the execution checklist with a linked progress report.
Do not deploy externally unless that action is authorized in this session.
```

If a current official provider/runtime schema contradicts a proposed payload, stop only the affected dependent mutation, verify the primary documentation, update the plan with the exact compatibility decision and fixtures, then continue. Do not guess fields or silently skip the acceptance case.

## 18. Cross-cutting failure and rollback contract

| Failure point | State to preserve | Required cleanup / user result |
|---|---|---|
| Config validation or stale revision | Saved config and existing runs | Field/conflict error; no spawn or provider mutation |
| Backup/persistence before remote write fails | Original bytes / prior journal | No remote write; actionable storage error |
| Backend startup fails | Config, logs; no fake healthy backend | Stop only failed run; no dependent FE/publication using it |
| Frontend startup fails after backend ready | Healthy backend, permitted API publication | Partial state; Start frontend can recover |
| Static build/staging fails | Current artifact and gateway URL | Discard only new stage; retain build logs |
| SSR rebuild fails after explicit stop | Config, old build diagnostics | Remain stopped; no claim old server survived |
| User stops publishing | Local services, gateway and active artifact | Revoke exact public generation and readiness |
| Backend exits during direct publication | Frontend if any, diagnostics | Cancel exact tunnel before port reuse |
| Public endpoint changes during build/deploy prep | Existing deployment and service state | Mark captured endpoint stale; explicit rebuild/reprepare |
| Provider env write succeeds, create later fails | Previous remote deployment and changed env scope record | Report partial mutation; no blind rollback |
| Provider create outcome uncertain | Durable operation/source/target identity | Unknown; read-only reconciliation, no automatic create retry |
| Polling canceled | Known deployment ID and remote state | Stop checking; remote may continue |
| Runtime install fails/cancels | Prior installed versions/selection | Remove only owned incomplete stage |
| Docker start partially succeeds | Unrelated containers/volumes | Stop only new owned resources; show partial diagnostic |
| App removed while remote create pending | Minimal unresolved provider journal | Cancel local work; keep tombstone; no remote deletion |
| Quit exceeds overall deadline | Durable unresolved operation/resource receipts | Report unfinished ownership; do not claim complete cleanup |

Persist only the state needed to avoid losing ownership/recovery. Local in-flight state can reset stopped/canceled on restart. Unknown provider creation and owned Docker resources require durable identity. This distinction prevents both accidental duplicate remote writes and an unnecessary general job database.

## 19. Technical reference policy

Primary documentation used to resolve this plan's external contracts was checked during September 12–13, 2026. Recheck exact schemas and release assets when implementing provider/catalog adapters; these URLs are references, not immutable dependency pins.

- Rooted filesystem containment and its limits: [Go os.Root explanation](https://go.dev/blog/osroot) and [Go release history](https://go.dev/doc/devel/release). Keep the supported patched toolchain; lexical path checks alone do not protect a later open from a symlink swap.
- Git/static deployment request and metadata: [Vercel create deployment](https://vercel.com/docs/rest-api/deployments/create-a-new-deployment); raw upload: [Vercel upload deployment files](https://vercel.com/docs/rest-api/deployments/upload-deployment-files). Save small sanitized fixtures for the API variants actually enabled.
- Quick Tunnel transport limits: [Cloudflare Quick Tunnels](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/trycloudflare/). Named SSE acceptance is required separately.
- Compose normalization/selection: [Docker Compose config](https://docs.docker.com/reference/cli/docker/compose/config/) and [Compose up](https://docs.docker.com/reference/cli/docker/compose/up/). Validate normalized inputs and run the generated owned snapshot.
- Runtime catalog provenance: [Node binary verification](https://github.com/nodejs/node#verifying-binaries), [Bun installation](https://bun.sh/docs/installation), [Astral standalone distributions](https://github.com/astral-sh/python-build-standalone/blob/main/docs/distributions.rst), [FrankenPHP distributions](https://frankenphp.dev/docs/). Exact release URL/digest/platform belongs in the checked-in catalog and review evidence.
- PHP server behavior: [FrankenPHP config](https://frankenphp.dev/docs/config/) and [Caddy global options](https://caddyserver.com/docs/caddyfile/options). Validate generated configuration with the selected binary before startup.

Repository source remains authoritative for existing function signatures. Installed Wails v2 module source is the version-specific reference for desktop options/event-loop integration; do not use a moving “next” guide as proof that an API exists in v2.12.0.

## 20. Execution checklist and completion accounting

This checklist was created on 2026-09-13. All entries below describe remaining work. Existing partial components are recorded in section 2; no task is marked complete by this documentation change.

| Task | Status | Evidence / next required action |
|---|---|---|
| R00 | [x] | [Completed 2026-09-13](flexible-hosting-progress-2026-09-13-r00.md); Windows filesystem acceptance still belongs to R01 |
| R01 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r01.md); actual Windows reparse/open/cleanup acceptance remains unavailable |
| R02 | [x] | [Completed 2026-09-13](flexible-hosting-progress-2026-09-13-r02.md); Windows was compile-only and no provider/publication behavior was executed |
| R03 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r03.md); Bun/PHP fixtures skipped because runtimes are missing, and Windows was compile-only |
| R04 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r04.md); Windows was compile-only and no Windows desktop execution was performed |
| R05 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r05.md); full race suite and Linux build passed; Windows compile-only and no live provider acceptance |
| R06 | [x] | [Completed 2026-09-15 on Linux](flexible-hosting-progress-2026-09-15-r06-complete.md); operation/UI, process/static sequencing, real pinned Linux connector installation and ingress validation passed; registration format checked against pinned source, live edge/provider acceptance remains R14 and Windows is compile-only |
| R07 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r07.md); Windows compile-only and live Git deployment acceptance belongs to R14 |
| R08 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r08.md); Windows compile-only and live provider static acceptance belongs to R14 |
| R09 | [x] | [Completed 2026-09-13 on Linux](flexible-hosting-progress-2026-09-13-r09.md); Windows was compile-only and real download acceptance belongs to R14 |
| R10 | [/] | [Verified Linux FrankenPHP foundation](flexible-hosting-progress-2026-09-15-r10-foundation.md); Composer/extensions, application integration and prepared Laravel acceptance remain |
| R11 | [ ] | Optional owned Docker execution |
| R12 | [ ] | Complete UI journey and functional settings |
| R13 | [ ] | Tray, single instance, recoverable close and Quit |
| R14 | [/] | [Desktop, packaging and local load evidence](flexible-hosting-acceptance.md) (2026-12-27). Complete the remaining native matrix and authorized live provider checks before release. |

Track H completion mapping:

| Original item | What must be finished before marking complete |
|---|---|
| H01 | R00 plus section 16 checks on the current source and CI toolchain |
| H02 | R02 and migration/settings preservation acceptance |
| H03 | R03 plus process-tree/limits/cancellation regression checks |
| H04 | R02/R04 lifecycle integration, service logs/health/metrics and R12 controls |
| H05 | R03 discovery/recipe acceptance plus R12 import/edit flow |
| H06 | R00/R01/R04 artifact/build/preview gates and R12 actions |
| H07 | R01/R04/R05 routing/security/static integration and streaming checks |
| H08 | R05/R06 explicit publication/endpoint behavior plus relevant live R14 rows |
| H09 | R07 plus R12 Git flow and live R14 Git acceptance |
| H10 | R08 plus R12 direct-static flow and live R14 static/SPA acceptance |
| H11 | R09 plus R12 runtime management and enabled-platform install acceptance |
| H12 | R10 plus prepared PHP/Laravel platform acceptance |
| H13 | R11 plus real Docker ownership/cleanup acceptance |
| H14 | R12/R13 plus actual desktop interaction acceptance |
| H15 | R14; every advertised mandatory acceptance row has evidence |

For each completed row replace the status with `[x]`, link a dated evidence note and identify any remaining restriction. Use `[/]` for partial work and keep the next concrete action in the evidence column. If a platform/provider gate is not run, mark the component partial or explicitly unavailable; do not move the missing work out of view to make the phase appear complete.
