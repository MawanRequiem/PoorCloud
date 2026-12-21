# Flexible hosting R03 progress — 2026-09-13

## Result

R03 is complete on Linux for the installed fixture set. Dev, build, and preview commands now use one validated compiler, bounded manifest rereads, stable fingerprint-based discovery caching, typed recipe/custom command authority, selected runtime resolution, endpoint bindings, strict Vite/Next port handling, explicit Python/PHP/Go recipe requirements, and static-build secret isolation.

Process completion now waits for bounded stdout/stderr drains after `Cmd.Wait`, caps retained line length, uses `WaitDelay` for inherited pipes, closes completion channels after drains, and serializes group termination against process reaping. Build execution returns `succeeded`, `failed`, or `canceled` independently from long-lived application state.

## Real fixture results

- Node/npm Vite: passed using Node v26.5.0 and npm 11.17.0; dev, build, and preview used a chosen nondefault loopback port.
- Node/npm Next SSR: passed using Node v26.5.0 and npm 11.17.0; dev, build, and production preview used a chosen nondefault loopback port.
- Python FastAPI, Flask dev, and Flask Waitress preview: passed using Python 3.14.4, FastAPI 0.141.1, uvicorn 0.52.4, Flask 3.1.3, and Waitress 3.0.2.
- Go HTTP dev, owned build, and exact executable preview: passed using Go 1.22.2.
- Explicit custom program and port-conflict rejection: passed.
- Missing saved package script and missing Python module failures: passed.
- Final stdout/stderr log retention and cancellation of an inherited descendant tree: passed repeatedly under the race detector.
- Bun package script: explicit skip; Bun is not installed on this host.
- PHP and Laravel dev: explicit skip; PHP is not installed on this host.

Bun and PHP skips are not counted as passing platform acceptance. Windows npm resolution and platform process files compile for windows/amd64, but no Windows process, Job Object, npm, or desktop execution was performed.

## Changes

- `localcloud/engine/scanner/scanner.go`
- `localcloud/engine/scanner/scanner_test.go`
- `localcloud/engine/process/recipe.go`
- `localcloud/engine/process/command.go`
- `localcloud/engine/process/runner.go`
- `localcloud/engine/process/processguard.go`
- `localcloud/engine/process/command_completion_test.go` (new)
- `localcloud/engine/process/command_tree_linux_test.go` (new)
- `localcloud/engine/process/command_environment_test.go`
- `localcloud/engine/process/recipe_windows_test.go` (new)
- `localcloud/engine/projects/config.go`
- `localcloud/engine/projects/application.go`
- `localcloud/engine/projects/service_command.go` (new)
- `localcloud/engine/projects/service_command_test.go` (new)
- `localcloud/engine/projects/service_command_integration_test.go` (new)
- `localcloud/frontend/src/i18n/strings.ts`
- `localcloud/frontend/src/screens/ControlPanel.tsx`

## Verification

From the repository root:

```sh
POORCLOUD_R03_MATRIX=1 POORCLOUD_R03_PYTHON=/tmp/poorcloud-r03-venv-20260913/bin/python GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -count=1 -timeout=600s ./engine/projects -run '^TestR03' -v
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -race -count=1 -timeout=300s ./engine/...
GOCACHE=/tmp/poorcloud-gocache go -C localcloud vet ./engine/...
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -race -count=20 -timeout=300s ./engine/process -run '^TestCommandCancellationTerminatesDescendantTree$|^TestRunCommand'
GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -race -count=20 -timeout=300s ./engine/projects -run '^TestApplicationStopDuringHealthCheckDoesNotResurrect$'
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-process-windows.test.exe ./engine/process
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-projects-windows.test.exe ./engine/projects
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go -C localcloud test -c -o /tmp/poorcloud-scanner-windows.test.exe ./engine/scanner
npm --prefix localcloud/frontend run typecheck
npm --prefix localcloud/frontend test
git diff --check
```

Results: every listed command passed. The real fixture matrix reported the Bun and PHP skips identified above. Windows checks were compilation only.

## Next task

R04: wire build and preview into owned application state, artifact leases, gateway lifetime, and operation results.
