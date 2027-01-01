# PoorCloud management panel — design interview

Status: working brief, not a feature-completion report. Track decisions here before replacing the desktop UI.

## Confirmed direction

PoorCloud is a VPS-style control panel for software engineers hosting on their own hardware. A project is an application, not a virtual machine. Show the technical details engineers need without making the screen look like a game, a terminal theme, or a marketing site.

The previous prototype spent space on a landscape while hiding the evidence needed to diagnose a failure. Retire that direction. Keep comfortable spacing, readable type, and restrained feedback.

## Jobs the panel must support

- Check whether the computer has room for another service. Distinguish host capacity and current usage from configured project limits. A cap is not a reservation.
- Inspect CPU and RAM by project, change limits, and see whether the OS enforces them. Make restart requirements explicit before saving. Never report missing measurements as zero.
- Diagnose a broken site. Separate process state, local health, tunnel reachability, and Vercel deployment. Show the failing step and offer the relevant action without restarting working services.
- Inspect logs by service, preserve scroll position during an incident, and copy relevant output. A static frontend has no dedicated process to measure.
- Restore selected projects after a power cut. Keep public exposure and production deployment consent clear.

## Design review questions

1. Can someone identify the failing project, its resource pressure, and its latest relevant error at the default 1024 × 768 window size?
2. Does each chart, color, icon, and motion explain a real state or action? Remove decorative graphs, invented numbers, repetitive stat tiles, and ornamental labels.
3. If the logo disappeared, would this still look like a tool for operating a local host? Prefer aligned readings, meaningful units, actual ports and commands, and direct controls over oversized illustrations.
4. Can the user distinguish a running process from a working site without relying on color? Can they reach logs and resource controls by keyboard?

## Decision 01 — Hybrid workspace (confirmed)

Open on the host overview: machine resource usage, a project table, and the Bring online action. Selecting a project opens its dedicated management workspace. Keep the project and service sidebar available in both views. A resizable bottom console can collapse or expand and stays accessible when switching views, with Console, Events, and Deployments tabs.

Chosen over a table-only panel or a project-first desktop manager so operators can move between host capacity, individual services, and failure evidence without losing the console.

## Decision 02 — Project-based grouping (confirmed)

One project groups a standalone app or a frontend/backend pair. Show one project row in the host table. Expand the project in the sidebar to select a service. Offer project-wide start/stop alongside independent service controls, resource limits, logs, commands, and ports. Show a Vercel-hosted frontend as a connection, not a local process consuming CPU or RAM.

Keep related services together without introducing the database, worker, or multi-app hierarchy of a general infrastructure manager. This matches the [supported service topology](flexible-hosting-execution-plan.md#L94-L103).

## Decision 03 — Independent service limits (confirmed)

Set CPU and RAM limits independently for each local service. The project row summarizes usage and the sum of configured limits; it has no separate editable budget or shared resource pool. Changing one service’s limits does not change its sibling’s. Exclude remote connections from local totals. This matches the [existing service configuration](../localcloud/engine/projects/config.go#L421-L423).

## Decision 04 — Configurable host protection (confirmed)

Offer three host-wide allocation policies: strict, warn on overcommit (default), and unrestricted. Compare the sum of configured local service limits against host capacity minus user-defined CPU and RAM headroom. Headroom is a planning allowance, not an OS reservation. Show live usage separately, with configurable CPU and memory warning thresholds. Unrestricted allocation does not disable per-service limits or input validation.

## Decision 05 — Priority-based recovery (confirmed)

At desktop login, wait for the configured startup delay, check host resources, then start selected projects sequentially in priority order: Critical, High, Normal, Low. Respect service dependencies: when a frontend needs its backend, wait for backend readiness first. Priority determines order, not permission to bypass host protection. In unattended warning mode, defer projects that would exceed the budget rather than waiting for a confirmation dialog. Show a recovery report with each outcome, the reason for any deferral, and a way to review deferred projects.

## Decision 06 — Lightweight historical monitoring (confirmed)

Retain seven days of local resource history across app restarts. Use 1-second samples for the latest 5 minutes, 10-second intervals to 1 hour, 1-minute intervals to 24 hours, and 5-minute intervals to 7 days. Preserve peaks alongside averages. Show current, average, peak, and applicable limits; mark gaps as unavailable. No custom retention, crash markers, or external monitoring integration in this scope. This decision covers metrics, not log contents.

## Decision 07 — Persistent rotating logs (confirmed)

Keep logs locally across restarts. Rotate by age and size, with configurable defaults of 7 days, 500 MB total, 100 MB per project, and 2,000 lines in memory. Restrict file access and mask known secrets before storing or exporting; arbitrary application output may still contain sensitive information. Clearing the view does not delete stored history. Keep the console searchable and filterable by project, service, source, and available severity. Support pause/follow, copy, and export without losing scroll position.

## Decision 08 — Apply resource changes live where supported (confirmed)

Before applying, show each setting’s current and proposed values and whether it needs a restart. Let users apply supported live changes alone or explicitly apply all and restart only the affected service. Never silently restart a service or lower its memory limit below current usage. Warn and require a safe choice, such as raising the proposed limit or restarting. Distinguish requested limits from verified enforcement. Live adjustment still needs platform-specific implementation and testing.

## Decision 09 — Balanced density (confirmed)

Use one table layout with expandable project rows, indented service rows, aligned CPU and memory readings, ports, and contextual actions. Keep project health and resource pressure visible when rows are collapsed. Use readable labels and reserve monospace for technical values and logs. No density switch or oversized project cards. Validate the layout at 1024 × 768 with the console open.

## Decision 10 — Engineering workspace (confirmed)

Use native-feeling controls, 6–8 px corners, thin chart lines, and brief motion tied to state changes. Use IBM Plex Sans for interface text and Geist Mono for logs, commands, and aligned readings. Give both themes equal attention. Reserve tangerine for primary actions, selection, and brand accents. Use labels alongside status colors; avoid decorative glow, gradients, and constant animation.

Dark palette: canvas `#191A1C`, sidebar `#151618`, surface `#222326`, borders `#343539`, primary text `#E8E8E6`, secondary text `#A1A3A8`. Accent `#F5824A`, success `#65C18C`, warning `#E5B454`, error `#E57272`. Light canvas `#F6F6F3`; adapt foregrounds and accents for contrast.

## Decision 11 — Context-aware console with pinning (confirmed)

By default, show all logs on the host overview, combined service logs in a project, and that service’s logs when inspecting a service. Pinning keeps the current source, filters, search, and scroll position while navigating elsewhere. Keep the pinned source visible. Unpinning follows the current view immediately. Use one log viewer, without extra source tabs or an interactive shell.

## Decision 12 — Separate batch actions from saved recovery (confirmed)

Table checkboxes select projects temporarily. Offer Start, Stop, Restart, and explicit actions to change recovery membership or priority. Confirm disruptive actions and identify affected projects. Checking or clearing rows never changes startup preferences. Bring online and desktop login both use the saved recovery list, independent of the table selection. No custom project groups.

## Decision 13 — Automatic recovery with bounded retries (confirmed)

When automatic recovery is enabled, restart only the failed service after an unexpected exit or repeated failed health checks. Preserve healthy siblings and the tunnel wherever possible. Never undo an intentional stop. Use configurable retry limits and exponential backoff; reset the count after sustained healthy operation. Record attempts and outcomes in Events. After exhaustion, stop retrying, mark the service as needing attention, and offer logs and manual retry. Identify out-of-memory failures explicitly. Tunnel or Vercel failures alone must not restart healthy local services.

Proposed defaults for the prototype: five retries starting after 5 seconds, reset after 10 healthy minutes, and three consecutive failed checks at 15-second intervals. These are not verified runtime defaults.

## Decision 14 — Smart detection with progressive configuration (confirmed)

Scan without executing commands. Support a standalone folder, a frontend/backend monorepo, separately selected repositories, or a local backend linked to an existing Vercel frontend. Show editable service paths, runtime, install/build/start commands, ports, and limits. Expand environment, networking, Vercel, and recovery settings on demand. Offer Save only and Review & launch. Before launch, show commands, resource totals, public exposure, and provider changes without revealing secrets. Require explicit approval before execution.

## Decision 15 — Per-service deployment modes (confirmed)

Choose Development, Static hosting, Production server, or Custom command independently for each local service. Prefer production-oriented defaults where supported; development mode is explicit. Show the detected commands, output directory where relevant, and last successful build. On recovery, reuse a valid successful build rather than rebuilding solely because the computer restarted. A failed static rebuild must not replace the last working artifact. A build containing an obsolete API URL is not valid for the new endpoint.

## Decision 16 — Configurable networking (confirmed)

Backend-only hosting is a first-class setup. A user can import an API, run it privately or publish it through one Quick Tunnel, and copy the public endpoint without configuring a frontend, Vercel account, or owned domain. Vercel sync is an optional integration, not a prerequisite. A backend-only project has no frontend process or resource allocation.

Also support local-only, frontend-only, hybrid Vercel, and local frontend/backend pairs. For local pairs, default to one gateway with relative `/api` routing; allow separate endpoints as an advanced option. Public exposure requires explicit approval. Separate simultaneous tunnels and additional custom routes still require engine work.

## Decision 17 — Configurable URL change actions (confirmed)

After a changed public endpoint passes its health check, run only explicitly configured actions. Start with scoped Vercel environment updates and redeployment, safe updates to a selected key in an authorized local environment file, and outbound webhooks. Show each action’s outcome and failure history without exposing secrets. Backend-only hosting requires no actions. Keep dependent service restarts, copying the URL, and desktop notifications available as design options, not implicit side effects. No general-purpose scripting or workflow editor.

## Decision 18 — Manual Git deployment (confirmed)

Keep local folders fully supported. Allow users to clone public or authorized private repositories, choose a branch, check for updates, review changes, and explicitly pull and deploy. Show current and incoming revisions and deployment history. Install dependencies as needed, build, and restart only affected services. Preserve the previous working build where possible. Never silently overwrite uncommitted work. No automatic polling or push-triggered deployments in this scope.

## Decision 19 — Independent deployment by default, coordinated on request (confirmed)

Default to deploying the changed service. Let the user explicitly select both services and review revisions, build order, health checks, and expected interruption before deploying. For a shared repository, update the checkout once. Service selection controls builds and restarts, not which files Git changes. Warn when shared files or a development watcher could affect an unselected service. Preserve healthy services and existing tunnels where possible.

## Implementation handoff (requested after the interview)

Prepare a standalone, repository-grounded execution plan for 6.2 Sol. Reconcile the current branch, the earlier hosting plan, and these decisions. Identify existing capabilities, gaps, and superseded requirements. Include ordered work packages, dependencies, exact code locations, contracts, migration and rollback steps, tests and commands, acceptance criteria, and a first-task prompt. Distinguish confirmed decisions from proposed defaults and flag unresolved choices instead of guessing.

## Decision 20 — Continue independent URL actions (confirmed)

A failed action blocks only its dependents. Report successful, failed, and blocked steps separately. Retry safe transient failures with bounded backoff. Manual retry runs failed steps and releases blocked dependents once prerequisites succeed; never replay successful steps for the same endpoint. Reconcile unknown remote outcomes before retrying. If the tunnel URL changes again, invalidate stale retries. Do not roll back to an expired URL.

## Decision 21 — System runtimes, managed versions, and optional Docker (confirmed)

Each service can choose a system runtime, a PoorCloud-managed version, or Docker. Native hosting must work without Docker. Detect compatible installations and project requirements where possible. Allow multiple managed versions without global PATH changes. Require approval and verified downloads for installation. Show version, location, disk use, and references; block removal while in use and warn about stopped projects. Docker is an execution option, not an expansion beyond the standalone or frontend/backend scope of Decision 02.

## Decision 22 — Full Docker management, optional for hosting (confirmed)

Add a separate Infrastructure workspace for local containers, images, volumes, networks, Compose stacks, and registries, including resources created outside PoorCloud. Include Dockerfile builds, prebuilt images, Compose import, container logs and metrics, limits, ports, and persistent storage. This expands the product beyond the application-only Docker scope in Decision 21 and the earlier R11 plan. Keep native hosting independent of Docker. Explain missing prerequisites; never silently install Docker or change system permissions.

## Decision 23 — Projects with linked infrastructure (confirmed)

Keep Decision 02’s standalone or frontend/backend project model. Manage Docker resources and Compose stacks in Infrastructure. Projects can link to existing resources without duplicating them or taking ownership. Track who created each resource separately from which projects use it. Show whether it is shared or dedicated, and count shared consumption only once in host totals. Dedicated resources may start with a project by explicit opt-in. Stopping one project must not stop shared resources. Removing a project unlinks resources; it never implicitly deletes linked databases, persistent volumes, or unrelated containers.

## Decision 24 — Hierarchical environment management and secret vault (confirmed)

Support global, project, and service variables with explicit inheritance and overrides. Show each effective value’s source, conflicts, and whether a change needs a restart or rebuild. Include bulk editing, authorized .env import and updates, and dynamic endpoint bindings. Never automatically commit environment files.

Keep reusable credentials in the OS-backed vault, with references rather than plaintext values in project configuration. Each consumer must be authorized explicitly. Show affected services before rotating a shared secret and let the operator control restarts. Keep provider management tokens separate from application secrets and never inject them into hosted services. Warn about browser-visible variables. Mask known secrets in logs and exports.

## Decision 25 — Desktop mode with system tray (confirmed)

Default to closing the window to a working system tray. Keep hosting, logging, health checks, monitoring, and recovery active; suspend unnecessary chart rendering. If the tray is unavailable or disappears, keep the window accessible. A second launch restores the existing instance. Support optional launch at desktop login, start minimized, and restoration of selected projects. No independent daemon, OS service, or pre-login startup.

Show project status, attention count, and available resource readings in the tray. Offer Open, Bring online, Stop all projects, Settings, and Quit. Stop all leaves the app running. Explicit Quit defaults to confirmation when services are active and gracefully shuts down owned workloads without stopping shared or unrelated infrastructure. Preserve the existing login option; it supersedes the older R13 prohibition on login startup.

## Decision 26 — In-app notification center and native desktop alerts (confirmed)

Keep a persistent local notification history with timestamps, read/unread state, Mark all as read, and links to the relevant project, service, logs, or deployment. Use native desktop notifications for immediate local alerts, including while minimized. No Telegram, Discord, or external notification channels in this scope. This does not remove the URL synchronization webhooks in Decision 17.

## Decision 27 — Windows and Linux as equal release targets (confirmed)

Prioritize x86-64 on Windows and Linux. Require native acceptance on both platforms; cross-compilation is not runtime evidence. Verify resource enforcement, credential storage, login startup, tray availability and fallback, and optional Docker integration. Report unavailable capabilities accurately. Proposed Linux coverage includes Ubuntu/Debian, Arch/CachyOS, and Fedora across KDE/GNOME and Wayland/X11. Record the actual combinations tested. macOS and ARM64 are outside the initial release gate.

## Decision 28 — Native installers, portable builds, and integrated updates (confirmed)

Target a Windows installer and portable ZIP, plus Linux AppImage, DEB, RPM, and PKGBUILD. Deliver incrementally, documenting which formats have passed installation, upgrade, and uninstall tests. Include dependency checks, desktop integration, optional login startup, and published checksums. Install runtimes on demand rather than bundling them all.

Show installed and available versions, release notes, and update preferences. Default to automatic checks, ask before downloading, and require explicit installation confirmation. Verify release authenticity and integrity before installation. Preserve project configuration, back up before migration, and provide failed-upgrade recovery. Never automatically interrupt hosted services. Defer package-managed Linux upgrades to the owning package manager.

## Decision 29 — Prototype and enforced visual acceptance (confirmed)

Review an interactive prototype before production implementation. Approval of this process is not approval of the design. Cover overview, project workspace, resource limits, history, console, import, networking, deployments, Docker, runtimes, secrets, notifications and settings. Use clearly identified simulated data only in the prototype. Require human sign-off, then compare production captures with the approved reference in both themes at 1024×768, 1280×720, 1366×768, 1440×900, 1920×1080 and 2560×1440. Include interaction, accessibility, data integrity and performance evidence; reject decorative clutter, invented readings and nonfunctional controls.

## Evidence

- [Original design intent](../DESIGN.md#1-overview)
- [Project state exposed to the desktop](../localcloud/frontend/src/types.ts#L3-L39)
- [Service controls, log handling, and resource enforcement requirements](flexible-hosting-execution-plan.md#13-r12-complete-the-user-journey-and-useful-settings)
