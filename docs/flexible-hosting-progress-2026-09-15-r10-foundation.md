# R10: verified FrankenPHP foundation — 2026-09-15

R10 is in progress, not complete. R11 has not started. The starting tree had no FrankenPHP process implementation; hosted PHP preview was rejected and the catalog selected 1.2.5. Earlier tracked/untracked implementation was preserved.

## Implemented

- Replace the old catalog entry with Linux amd64 FrankenPHP 1.12.7. The official [release API](https://api.github.com/repos/php/frankenphp/releases/tags/v1.12.7) reports SHA-256 `323bc1c1a116cbc15ad525c972c845d525d23808e19cb94fb423d252b207c086`; the downloaded 170,717,632-byte binary matches it. Actual version output: FrankenPHP 1.12.7, PHP 8.5.10, Caddy 2.11.4. This is checksum verification, not independent publisher signature verification. Byte ceilings are 180 MiB and GitHub's release asset redirect host is allowed. Old selections fail explicitly instead of silently selecting a replacement.
- Add `engine/process/frankenphp.go`: explicit public root/index.php validation, symlink/special-file rejection, 40,000-entry/depth-64 bounds, private per-run configuration, centralized path quoting, bounded minimal-environment probes and validation with the exact selected binary. Laravel checks require public/index.php and vendor/autoload.php and reject an existing config cache; no dependencies/caches/project files are automatically modified.
- Generate classic configuration with admin, automatic HTTPS and config persistence disabled; two initial/maximum threads and a five-second queue wait; PHP error display disabled and errors sent to stderr. Deny common private/config/backup paths and omit directory browsing. [Version-specific configuration source](https://github.com/php/frankenphp/blob/v1.12.7/docs/config.md).
- Actual adaptation exposed a critical distinction: `http://127.0.0.1:<port>` still generated a wildcard socket. Add explicit `bind 127.0.0.1`; the test asserts the adapted socket, not just the source text.
- Fix common process cleanup on rejected/canceled starts and finish cleanup before signaling completion. The real PHP test caught the previous completion-before-cleanup race.

Preparation is currently available only on Linux amd64. It is not yet connected to the app's hosting lifecycle or exposed as an enabled UI capability.

## Evidence

From `localcloud/`:

```sh
POORCLOUD_TEST_FRANKENPHP=/tmp/poorcloud-frankenphp-1.12.7 GOCACHE=/tmp/poorcloud-gocache go test -race -count=1 -timeout=180s ./...
GOCACHE=/tmp/poorcloud-gocache go vet ./...
GOOS=windows GOARCH=amd64 GOCACHE=/tmp/poorcloud-gocache go test -c -o /tmp/poorcloud-r10-process.exe ./engine/process
```

All passed. Real-binary coverage includes quoted/spaced paths, adapted admin/HTTPS/listener/thread settings, PHP HTTP requests, private/encoded path denial and process stop/config cleanup. Unit tests cover invalid roots, symlinks, missing Laravel dependencies/cache, and rejected-start cleanup. Ordinary runs explicitly skip the real-binary test unless its environment variable is set. Windows was compile-only; hosting remains unavailable there.

## Exact continuation

1. Add bounded Composer manifest/lock requirements and actual PHP version/extensions preflight. Use an owned probe script: the actual binary's `php-cli --help` interprets `--help` as a filename. Do not assume PHP CLI flag compatibility. Unsupported constraints must fail explicitly.
2. Resolve selected system/managed FrankenPHP separately from PHP CLI development commands. Validate catalog product and retain the runtime lease through validation, child exit and every failure cleanup path.
3. Connect preparation through the existing compiler/service owner. Supply owned APP_ENV=production and APP_DEBUG=false, neutralize inherited PHP configuration overrides, preserve authorized service env/provider scrubbing, and attach the per-run cleanup. Keep the hosting UI unavailable until acceptance passes.
4. Run a real prepared Laravel fixture with installed dependencies. Current generic PHP serving and Laravel missing-file checks are not Laravel acceptance. Verify version-specific framework trusted proxies, public HTTPS redirects/cookies through the owned gateway, and debug-off behavior.
5. Cover service restart/failure, lease lifetime, queue saturation, limits/OOM and gateway availability. Current tests assert queue configuration, not saturated-queue behavior, and are process-component tests, not application lifecycle acceptance.
6. Inspect the official Windows package/dependencies and execute its acceptance gate before enabling that platform. No Windows binary execution or live provider action occurred here.
7. Mark R10 complete only when section 11's full gate passes. R12 UI and R14 provider/platform work remain separate.

Native PHP runs with the user's OS permissions. Initial public-tree validation is not an untrusted-code sandbox or protection against malicious same-user file changes after validation.
