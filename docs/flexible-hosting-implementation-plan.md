# LocalCloud Flexible Hosting Implementation Plan

> **Remaining-work source of truth:** use [Flexible hosting execution plan](flexible-hosting-execution-plan.md), completed September 13, 2026. It records the actual interrupted baseline and defines ordered tasks R00–R14, contracts, tests and completion gates. Start at R00. This original document remains product/design history; where implementation details differ, the execution plan takes precedence. In particular, the new plan requires public HTTPS for Vercel in this release and supports standalone frontend/backend configurations.

## 1. Objective

Expand LocalCloud into a local-first FE/BE hosting orchestrator while preserving the current single-project behavior.

Supported arrangements:

| Arrangement | Frontend | Backend | Public transport |
|---|---|---|---|
| Local development | LocalCloud-managed | LocalCloud-managed | None |
| Local preview | Built/static or SSR preview | LocalCloud-managed | None |
| Public LocalCloud app | LocalCloud-hosted | Loopback backend through /api | One tunnel to gateway |
| Vercel FE + local BE | Vercel | LocalCloud-managed | One HTTPS backend tunnel |
| Local FE + external BE | LocalCloud-managed | User HTTPS URL | None |
| Standalone app | One process owns FE and BE routes | Same process | Optional one tunnel |

A Vercel browser cannot reach localhost on the developer machine. A Vercel link must use a reachable HTTPS or private-network endpoint. A local-only endpoint must be rejected before any provider mutation.

A public LocalCloud frontend may proxy /api to the loopback backend using one public hostname. This removes a separate backend hostname/tunnel; it does not make the API private. Authentication and authorization remain the backend application's responsibility.

This release does not provision remote backends, databases, queues, workers, or operating-system services.

Priorities are native execution, truthful network state, least privilege, bounded resources, compatibility with existing projects, and a small maintainable implementation.

## 2. Canonical project model

Keep projectID as the persistent identity. The UI may call a paired project an application, but do not create a second registry.

A project contains either:

- one standalone web service; or
- one frontend and one backend service.

Reject more than two services in v1.

### 2.1 Service configuration

Add a versioned services collection. Existing Run, Health, Publishing, and Frontend fields remain decode-compatible during migration, but services becomes authoritative.

Required fields:

- stable service ID;
- role: web, frontend, or backend;
- canonical root directory;
- runtime kind: native or docker;
- runtime: node, bun, php, python, go, or custom;
- structured development command;
- optional build command;
- optional preview command;
- preview kind: static or command;
- port and bind address;
- output directory for static builds;
- health configuration;
- CPU and memory limits;
- non-secret environment bindings and keyring/session secret references.

Represent commands as an executable plus argument array. Never persist a single shell command string.

Add backend endpoint configuration:

- mode: local, tunnel, or external;
- endpoint URL when external or resolved;
- tunnel mode: temporary or named;
- gateway mode: direct or gateway;
- API prefix, default /api;
- optional prefix stripping;
- exact allowed origins.

Keep the existing Vercel link configuration and add:

- delivery mode: git or static;
- source frontend service ID;
- optional project name for create-or-select flow.

### 2.2 Validation

Backend validation is authoritative:

- maximum one frontend and one backend;
- canonical paths remain under the selected workspace or explicitly selected separate directory;
- NUL bytes and invalid enum values are rejected;
- ports are valid and conflict-checked;
- default bind address is 127.0.0.1;
- 0.0.0.0 requires explicit confirmation and warning;
- local endpoints are available only to local frontends;
- Vercel deployment rejects loopback and private-network endpoints;
- external URLs require HTTPS, a host, and no credentials;
- endpoint health checks are bounded and do not follow redirects;
- no provider token is stored in project JSON or frontend state.

### 2.3 Migration

1. Increase project schema version to 2.
2. Migrate an old project into one web service using Run and Health.
3. Preserve IDs, revisions, limits, publishing metadata, frontend links, deployment IDs, and keyring references.
4. Save a private backup before promoting migrated data.
5. Reject unknown future schemas without rewriting them.
6. Keep corrupt files byte-for-byte and expose read-only recovery.
7. Restore migrated services stopped.
8. Commit in-memory state only after atomic persistence succeeds.
9. Keep compatibility fields read-only through wrappers; do not allow two writable sources of truth.

## 3. Generic command runner

Extract the lifecycle from engine/process/runner.go into StartCommand. Keep RunDevServer as a compatibility wrapper.

StartCommand owns:

- executable resolution;
- structured argv;
- working directory and environment;
- stdout/stderr drains;
- bounded log buffers;
- context cancellation;
- process-tree termination;
- resource-limit attachment;
- completion and exit result.

Rules:

1. Never invoke sh, cmd.exe, PowerShell, or another shell to interpret form input.
2. Never split display commands with strings.Fields.
3. Reject NUL and empty executable names.
4. Reject .cmd and .bat as generic executable fallbacks on Windows.
5. Resolve with LookPath or a canonical configured path.
6. Support only documented literal placeholders such as {port} and {host}.
7. Reject unknown placeholders.
8. Merge environment once and compare keys case-insensitively on Windows.
9. Apply LocalCloud-owned host, port, and API variables last.
10. Remove provider credentials from inherited child environments.
11. Revalidate manifests and selected scripts before every launch/build.
12. A successful build is succeeded, not a stopped or crashed server.
13. A process exit with code zero is stopped only for a server operation.
14. Builds use a default ten-minute timeout.
15. Cancellation terminates descendants and closes pipes.

Safe argv prevents LocalCloud interpolation. It does not sandbox trusted project scripts.

## 4. Runtime discovery and recipes

Use a small built-in recipe table, not a plugin framework. Scanning reads manifests as data and never executes scripts or imports application modules.

First-class native recipes:

- Node/Bun: validated package script; existing Vite, Next, Astro, Remix, and Nuxt port handling.
- Vite/static: build then LocalCloud Go static server.
- Next/SSR: build then production start command.
- PHP: installed PHP built-in server for local development only.
- Laravel: installed PHP and Artisan for local development.
- PHP hosted: pinned FrankenPHP classic process with explicit document root.
- FastAPI: selected Python environment plus Uvicorn.
- Flask: local Flask development server; hosted Flask uses Waitress.
- Go: explicit main package with go run for development, compiled binary for preview.
- Custom: explicit executable and argv.

Recipe constraints:

- Build commands receive no development port flags.
- Unknown frameworks use custom commands and are not given invented flags.
- Go host and port behavior must be explicitly configured because Go has no universal HTTP flags.
- Python import targets are explicit.
- PHP document root is explicit; never expose the repository root by default.
- Missing dependencies produce an actionable error.
- Start does not run migrations, generate keys, rewrite .env, or install dependencies automatically.

### 4.1 Managed runtime catalog

Use one embedded catalog with opaque IDs, exact versions, OS/architecture requirements, immutable HTTPS URLs, SHA-256 digests, archive limits, executable paths, capability probes, and license notices.

Use official Node, Bun, Go, and FrankenPHP artifacts, and Astral Python standalone install-only distributions.

Installation sequence:

1. Accept a catalog ID only.
2. Install under app storage runtimes/provider/version/platform.
3. Serialize the same entry and cap global installs at two.
4. Download to private staging with HTTPS-only redirects, cancellation, timeout, and size limits.
5. Verify the complete digest before extraction.
6. Reject traversal, absolute paths, device entries, FIFOs, Windows drive/UNC/ADS paths, and case collisions.
7. Permit only catalog-approved relative archive links that stay inside staging.
8. Enforce cumulative expanded-byte and entry-count limits.
9. Run only catalog-defined bounded probes.
10. Write a receipt containing digest, version, executable paths, and capabilities.
11. Atomically promote staging.
12. Never alter system PATH or shell profiles.
13. Prevent removal while any service uses the runtime.
14. Do not silently replace an unavailable pinned runtime with another major version.

No mutable /latest URL, placeholder digest, downloaded installer script, or arbitrary URL is allowed.

## 5. Service lifecycle

Every operation owns projectID, serviceID, and runID. Replace project-only monitor, log, and health keys with typed service/run keys.

Each service owns its context, process or artifact, health state, resource monitor, logs, port reservation, and run ID.

Paired start order:

1. Validate services and endpoint configuration.
2. Start backend.
3. Wait for backend local health.
4. Resolve backend endpoint.
5. Inject endpoint into frontend environment.
6. Start or build frontend.
7. Start gateway when selected.
8. Verify gateway routing.
9. Start and verify publishing when selected.
10. Report each state separately.

Stop order:

1. Stop public ingress.
2. Stop gateway admission and drain requests.
3. Close remaining upgraded connections after the deadline.
4. Stop frontend.
5. Stop backend.
6. Release monitors, logs, listeners, and temporary artifacts.

If frontend startup fails, leave a healthy backend running and report partial failure. If backend fails, keep available frontend content and return API 503. Ignore callbacks from replaced runs.

Never hold registry or persistence locks while launching, waiting, stopping, probing, uploading, or contacting providers.

## 6. Frontend build and local hosting

Development starts the configured frontend command, injects the selected backend binding, and binds loopback by default.

Static preview:

1. Run the configured build.
2. Require output inside the frontend root.
3. Stage to an app-owned artifact directory.
4. Serve through a Go static server, without a second Node process.
5. Support SPA fallback only for extensionless HTML navigation outside /api.
6. Return 404 for missing JavaScript, CSS, images, and API routes.
7. Keep the previous artifact if rebuild/staging fails.
8. Record artifact ID, config revision, endpoint value, file sizes, and SHA-256 hashes.

Initial limits: 10,000 files, 100 MiB total, 25 MiB per file.

Use traversal-resistant filesystem opens such as os.OpenRoot. Reject symlinks, devices, sockets, FIFOs, hidden secret files, .env*, VCS files, private keys, package-manager credentials, and files outside the artifact root.

SSR preview runs the framework's production start command after build. SSR output is never treated as static output.

## 7. Go gateway

Implement one gateway per project inside LocalCloud using net/http and httputil.ReverseProxy.

Routing:

- listener binds 127.0.0.1;
- upstream resolves only from the selected managed backend service ID;
- /api and /api/... route before frontend fallback;
- /apix remains frontend traffic;
- preserve /api by default;
- one explicit prefix-strip option;
- preserve valid query parameters;
- reject NUL, backslash, encoded separators, and traversal;
- never redirect mutating API requests;
- backend errors remain backend errors;
- unavailable backend returns generic 503;
- API errors never fall through to index.html.

Reverse proxy:

1. Use ReverseProxy.Rewrite.
2. Set Transport.Proxy to nil.
3. Reuse connections and bound dial/header timeouts.
4. Strip incoming Forwarded, X-Forwarded-*, and Cloudflare identity headers.
5. Generate only LocalCloud-owned forwarding metadata.
6. Preserve application authorization, cookies, status, and body.
7. Do not rewrite cookies or redirects heuristically.
8. Accept only configured local and current public hosts.
9. Never select upstream from request input.
10. Keep Wails management handlers outside the public gateway.

Streaming:

- preserve WebSocket upgrades;
- stream SSE without full-response buffering;
- do not use http.TimeoutHandler;
- preserve flushing and hijacking interfaces;
- track upgraded connections and close them on stop.

Initial gateway limits:

| Limit | Default |
|---|---:|
| Request headers | 32 KiB |
| Request body | 64 MiB |
| Header timeout | 5 seconds |
| Body timeout | 30 seconds |
| Idle timeout | 60 seconds |
| Upstream dial | 3 seconds |
| Response headers | 30 seconds |
| Concurrent requests/connections | 128 |
| Graceful shutdown | 5 seconds |

Reject excess admission with 503 and Retry-After. Do not maintain an unbounded queue.

CORS gateway mode accepts exact normalized HTTP(S) origins. Reject wildcard, null, malformed, or path-bearing origins. Recognize preflight only when OPTIONS, Origin, and Access-Control-Request-Method are present. Validate requested methods and headers, return 204, and set Vary headers. Preserve ordinary application OPTIONS. Credentialed CORS requires exact origins. Apply origin checks to WebSockets.

Direct tunnel mode leaves CORS to the backend and displays exact framework instructions.

## 8. Endpoint and Cloudflare behavior

Local endpoint is derived from the managed service or local gateway and is never sent to Vercel.

External endpoint is explicit HTTPS, credential-free, bounded-health-checked, and injected directly into local frontend builds. Do not add an external upstream proxy in v1.

Tunnel endpoint uses temporary or named Cloudflare:

1. Start backend.
2. Wait for local health.
3. Start direct tunnel or gateway tunnel.
4. Discover connector registration.
5. Register public host with gateway.
6. Verify public health through the mapped route.
7. Report connector readiness and public reachability separately.

Public FE + local BE publishes only the gateway. Stopping publishing leaves services running. Hostname or route changes require explicit publishing restart. Preserve named tunnel ownership and cleanup. Temporary tunnels have SSE and concurrency limitations; mark named tunnels required when SSE is selected.

## 9. Vercel delivery

### 9.1 Git-linked

1. List projects with pagination and selected team scope.
2. Select project, target, branch, environment key, and endpoint.
3. Permit first deployment without deployment history.
4. Retrieve selected project's Git integration metadata.
5. Construct a typed Git source from trusted repository metadata and selected ref.
6. Do not clone an old deployment source map.
7. Omit historical SHA when selecting current branch.
8. Require explicit preview ref; show production branch.
9. Read environment variables before mutation.
10. Match key, target, and branch exactly.
11. Refuse unsafe shared-target changes.
12. Re-read after writing.
13. Trigger deployment only after verification.
14. Persist operation ID, deployment ID, endpoint snapshot, and config revision.
15. Keep production an explicit action.

### 9.2 Direct static

Supports validated static/SPA output. Git-linked delivery is required for SSR.

1. Build the selected local frontend with endpoint injected at build time.
2. Stage safe output.
3. Select compatible Vercel project or create one.
4. Reject incompatible Git/SSR project settings.
5. Exclude secrets, VCS, dependencies, source maps, and outside-root files.
6. Hash file contents with SHA-1 for Vercel and SHA-256 locally.
7. Upload raw bytes through POST /v2/files with digest and size.
8. Create deployment through POST /v13/deployments with file references.
9. Omit target for preview and explicitly set production.
10. Persist deployment ID before polling.

Updating a Vercel environment variable cannot rewrite already-built JavaScript. Direct static delivery therefore injects endpoint values during the local build and avoids unnecessary environment mutation.

### 9.3 Recovery

- Persist operation phase before mutation.
- Retry bounded GETs and content-addressed uploads.
- Never automatically retry ambiguous creation.
- Recover lost responses through scoped listing and exact operation metadata.
- Preserve unknown when outcome cannot be proven.
- Stop checking cancels local polling only.
- Keep previous deployments after replacement failure.
- Do not automatically delete newly created projects after later failure.

## 10. Optional Docker

Docker is explicit and never the default.

1. Detect CLI and daemon separately.
2. Support a selected Compose service.
3. Generate a LocalCloud project name and ownership labels.
4. Use loopback-only mappings.
5. Reject privileged mode, host networking, Docker socket mounts, shared container names, and unreviewed public mappings.
6. Start only selected services.
7. Track container IDs and health independently from the Compose CLI.
8. Apply explicit resource limits where supported.
9. Stop only owned containers.
10. Never remove volumes, prune Docker, or remove unrelated containers.
11. Discover stale owned containers after crash and offer recovery.
12. Do not alter daemon permissions or install Docker automatically.

## 11. Managed PHP/Laravel hosting

Use FrankenPHP classic mode as one native process per PHP service. Keep installed PHP for local development and dependency preparation.

1. Require explicit document root; Laravel uses public/.
2. Require public/index.php and installed dependencies.
3. Use a private per-run configuration directory.
4. Generate loopback HTTP listener with admin API and automatic HTTPS disabled.
5. Deny dotfiles and private configuration paths.
6. Start with two PHP threads and bounded queue wait.
7. Disable displayed errors and version exposure.
8. Enable bounded error logging.
9. Set Laravel production environment and debug off for hosted mode.
10. Do not rewrite .env, generate keys, migrate, or assume caches update.
11. Check required extensions before startup.
12. Configure trusted proxy behavior for the known gateway/tunnel proxy.

FrankenPHP php-cli is not a universal PHP CLI replacement. Composer preparation requires a compatible real PHP CLI. Do not add a shell shim that strips unsupported flags.

## 12. Tray lifetime

Closing the Wails window hides it while LocalCloud remains running. Explicit Quit performs bounded shutdown.

Tray actions:

- Open LocalCloud.
- Stop all applications.
- Quit LocalCloud.

Use Wails single-instance behavior. Keep operations attached to the application context. If no tray host is available, keep the main window recoverable and explain the limitation. Do not install an OS service or boot task.

## 13. Wails APIs

Add capability groups while keeping old methods as wrappers:

- discovery: ScanApplication, ListRuntimeCandidates, ProbeRuntime;
- configuration: ValidateProjectConfig, SaveProjectConfig;
- lifecycle: StartApplication, StopApplication, StartService, StopService;
- build: BuildService, StartPreview;
- publishing: StartPublishing, StopPublishing, CheckPublishedEndpoint;
- Vercel: ListVercelProjects, PrepareVercelDeployment, DeployFrontend, CheckFrontendDeployment;
- operations: GetOperation, CancelOperation;
- runtimes: ListRuntimeCatalog, InstallRuntime, RemoveManagedRuntime;
- desktop: ShowMainWindow, QuitApplication.

Long operations return operation IDs. Mutating configuration requires expected revision. Service actions resolve ownership and never accept arbitrary PIDs. Provider preparation is redacted and execution rejects stale preparations.

## 14. UI flow

Use four steps:

1. Source: select folders, detect monorepo services, assign roles.
2. Run: choose development/preview, runtime, native/Docker, commands, ports, and limits.
3. Connect and publish: choose local, external, direct tunnel, or gateway; configure Vercel only when needed.
4. Review and start: show processes, URLs, routes, tunnel count, builds, and provider changes.

Actions must be explicit: Start locally, Build and preview, Publish website, Publish API, Deploy to Vercel, Stop publishing, Stop application.

Application details show separate FE/BE process and health state, local URLs, public routes, gateway state, Vercel state, operations, and service-filtered logs.

Block invalid combinations with actionable messages. Settings contain only reusable defaults: appearance, language, close-to-tray, runtime installation, Docker availability, provider connections, resource defaults, notifications, and diagnostics. Project-specific routes, commands, origins, and deployment targets remain in the project screen.

## 15. Security and performance

- loopback is the default bind address;
- public /api exposure is clearly stated;
- CORS is not authentication;
- native projects run with the user's privileges;
- limits are controls, not sandboxing;
- credentials never enter bundles, logs, URLs, child environments, or uploads;
- gateway upstreams resolve only to selected loopback services;
- static files and runtime archives use confined filesystem access;
- all downloads, builds, logs, bodies, files, and connections are bounded;
- process trees are stopped completely;
- Docker is never an automatic fallback;
- Distrobox network and cgroup limitations are measured and reported;
- hidden UI pauses unnecessary rendering but retains selected services;
- gateway overhead is benchmarked against direct loopback.

## 16. Acceptance tests

Runtime and lifecycle:

- Node/Bun, PHP/Laravel, Python/FastAPI/Flask, Go, and custom fixtures start and stop.
- Argument edge cases remain literal.
- Missing runtime/dependency/stale script errors are actionable.
- Build cancellation/timeouts clean descendants.
- FE/BE logs, health, limits, and restart state remain isolated.
- Stale callbacks cannot mutate current state.

Topology and gateway:

- Local FE + BE succeeds with zero tunnel/provider calls.
- Local FE + external BE verifies without creating a tunnel.
- Public FE + local BE uses exactly one gateway tunnel.
- /api reaches only selected backend; /apix remains frontend.
- Prefix mapping, query parameters, traversal rejection, Host checks, proxy headers, CORS, preflight, cookies, authorization, WebSockets, and SSE behave correctly.
- API errors never return frontend HTML.
- Gateway stop closes upgraded connections and releases ports.

Artifacts and Vercel:

- Failed rebuild leaves previous artifact.
- Endpoint change invalidates old artifact.
- Symlink/path races cannot escape artifact root.
- Secret/config/VCS files are excluded.
- First Git deployment works without previous history.
- Branch changes cannot retain old SHA.
- Failed environment reads cause zero writes.
- Static uploads hash bytes, handle zero-byte files, and recover unknown outcomes.
- SSR direct upload returns an actionable error.
- A browser fixture makes a real request and validates a known backend response marker.

Runtime installer and Docker:

- Bad checksum, malicious archive, cancellation, and path traversal are handled safely.
- Pinned runtimes survive restart.
- PHP extension/CLI limitations are reported before start.
- Docker starts only selected services and preserves unrelated containers and volumes.

Platforms:

- Linux X11 and Wayland, including CachyOS/Distrobox.
- Windows WebView2, Job Objects, tray, and managed runtime paths.
- Native operation remains usable without Docker.

## 17. Implementation order

- [x] 1. Toolchain baseline and regression protection.
- [x] 2. Schema v2, service model, migration, and revision-safe persistence.
- [x] 3. Generic command runner — `StartCommand` now owns executable resolution, strict argv/placeholder validation, deterministic environment merging, provider credential scrubbing, process-tree cancellation, resource-limit reporting, bounded logs, and exit/OOM events. `RunDevServer` remains a compatibility wrapper with the existing event names. Unit and integration coverage includes validation, env precedence, output draining, lifecycle events, and cancellation.
- [ ] 4. **In progress:** service-aware lifecycle, logs, health, and monitoring. Local standalone/pair startup, selective recovery, stop ordering, run ownership, and actual child-process integration tests are implemented. Service secret resolution and full UI acceptance remain.
- [ ] 5. **In progress:** bounded scanner and native recipes implemented; migration/package argv fixes tested. Real runtime/platform recipe acceptance remains.
- [ ] 6. **In progress:** artifact staging and static handler components exist. Confined-open races, artifact lifetime/repeated activation, and build/preview integration must be completed before public static hosting.
- [ ] 7. **In progress:** gateway proxy, CORS, host ownership, request/connection limits, SSE/WebSocket and shutdown tests implemented. End-to-end static artifact serving depends on H06.
- [ ] 8. **In progress:** local gateway endpoints and publishing wiring implemented. Public readiness/reconnect acceptance and managed-frontend plus direct-tunnel ordering remain.
- [ ] 9. **In progress:** GitHub project-link source, precise env scope, write verification, public endpoint checks, and mocked provider coverage implemented. Other Git providers and end-to-end acceptance remain.
- [ ] 10. **In progress:** prevalidated, team-scoped static upload engine implemented and tested. Artifact ownership, operation recovery, Wails/UI and live acceptance remain.
- [ ] 11. Managed runtime installer.
- [ ] 12. FrankenPHP PHP/Laravel hosting.
- [ ] 13. Optional Docker execution.
- [ ] 14. Tray lifetime and final UI flow.
- [ ] 15. Live provider and platform acceptance.

Parallel agents may begin only after service, event, and persistence contracts are merged. One owner controls generated Wails bindings and shared frontend state. Each phase is complete only when its focused tests and acceptance gate pass.

Current evidence and next execution gates: [2026-09-12 progress review](flexible-hosting-progress-2026-09-12.md). Unchecked entries labeled **In progress** contain implemented components but have not met the whole-phase acceptance gate.

## 18. Verification commands

Run after each relevant phase:

    go test -race -count=1 -timeout=180s ./engine/...
    go vet ./engine/...
    npm --prefix frontend ci
    npm --prefix frontend run typecheck
    npm --prefix frontend test
    npm --prefix frontend run build
    go test -tags webkit2_41 -count=1 -run '^$' ./...
    wails build -tags webkit2_41

Use isolated test storage and mocked provider HTTP servers. Live Cloudflare/Vercel resources require a designated fixture and recorded redacted evidence.

## 19. Assumptions

- v1 manages frontend and backend web services only.
- Databases, workers, queues, and remote backend provisioning are later work.
- Native execution is default; Docker is optional.
- Cloudflare is the supported public transport for a local backend.
- Vercel cannot use a local-only endpoint.
- Backend authentication remains application-owned.
- Gateway mode provides routing and CORS, not authentication.
- Direct Vercel delivery initially supports static output; Git-linked delivery supports SSR.
- Existing projects, revisions, secrets, publishing resources, and compatibility methods remain intact.
