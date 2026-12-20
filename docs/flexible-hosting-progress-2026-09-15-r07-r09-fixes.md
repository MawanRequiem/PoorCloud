# R07–R09 review fixes — 2026-09-15

Scope: repair the four findings from the R07–R09 quick review. This is a local regression gate, not live provider or Windows runtime acceptance. R10–R14 remain unfinished.

## R07: verify recovery candidates before attaching them

- Persist the resolved Git source as JSON and the creation timestamp before the creation request. Recovery uses this retained source, not a subsequently changed provider link or an empty configured production branch.
- Search only the operation's project/team and a creation window from five minutes before to fifteen minutes after the retained timestamp.
- Correlation metadata locates candidates; a scoped deployment detail request verifies project, target, timestamp, operation/application metadata, and the actual repository/ref. Preserve large numeric GitHub/GitLab IDs without float conversion; map Bitbucket repository/workspace UUIDs explicitly.
- Request `withGitRepoInfo=true`, as required by the [Vercel deployment detail API](https://vercel.com/docs/rest-api/deployments/get-a-deployment-by-id-or-url). A null target is treated as preview.
- Static recovery requires retained artifact identity and matching deployment metadata, with no Git source.
- Missing legacy proof stays inconclusive. Incomplete pagination, a non-advancing cursor, the ten-page/1,000-record bound, or the deadline cannot produce a successful attachment. Recovery performs reads only.

Regression evidence: provider fixtures cover valid GitHub/GitLab/Bitbucket and static recovery, missing ref/time, wrong repository/project/target/artifact, out-of-window candidates, ambiguity, ten-page exhaustion and cyclic pagination. Project-level recovery fixtures exercise the retained journal.

## R08: stop remote work when the journal cannot be saved

- Check persistence of artifact identity and project-creation intent before proceeding to provider writes.
- Check persistence of the returned project ID before uploading any files. If saving fails after remote creation, stop uploads, retain an unknown in-memory result, and leave the durable creation intent available for restart reconciliation. The returned error includes the remote project ID for manual reconciliation.
- Startup converts interrupted project creation/upload phases without a deployment ID to unknown. The app's frontend status event preserves unknown creation outcomes.
- Permit an empty frontend project ID only in the explicit new static-project configuration carrying a project name and source service ID. Standalone frontend validation and Git delivery still require a project ID. This fixes the restart validation failure discovered by the new regression test.
- Persist artifact identity before deployment and include it in remote correlation metadata.

Regression evidence: normal new-project delivery succeeds; an unwritable journal prevents provider creation; failure saving a returned project ID prevents uploads and remains unknown after loading the durable journal again. These are real filesystem failures using a directory at the persistence destination, not mocked successful writes.

## R09: validate receipts and expose real install operations

- Bound receipt reads to 64 KiB and compare catalog ID, product, version, digest and executable paths with the catalog.
- Require a direct installation directory under runtime storage. Rooted filesystem access rejects escaping receipt/executable symlinks and traversal. Executables must be regular files; contained package-manager symlinks remain supported.
- `InstallRuntime` delegates to the existing operation manager. Its returned ID can be polled with `GetOperation` and canceled with `CancelOperation`; application shutdown supplies the parent cancellation context. Managed runtime and connector installs share installation admission.

Regression evidence: altered metadata, oversized receipts, escaping file/directory links and path substitutions are rejected; valid contained links work. The app-level install test polls success, checks snapshot independence, rejects a concurrent install and cancels a blocked HTTP download without producing a usable installation.

## Verification and remaining limits

- Full `go test -race -count=1 -timeout=180s ./...`: passed, including projects (42.250 s).
- `go vet ./...`: passed.
- Windows amd64 compile-only tests for projects and runtimes: passed.
- Full `wails build -tags webkit2_41`: passed, including binding generation, frontend compilation and Linux application packaging. Wails still emits its existing `Not found: time.Time` binding warnings.
- `npm run typecheck`: passed. `npm test`: all 12 tests across four files passed.
- `git diff --check`: passed after removing whitespace introduced by binding generation.

No live Vercel write or Cloudflare publication was performed. Receipt validation does not claim protection against a malicious same-user process replacing files after validation. This repair does not re-verify every runtime catalog asset or complete the desktop/runtime/provider acceptance matrix. An unknown remote project creation can still require manual reconciliation; it must not be blindly retried.
