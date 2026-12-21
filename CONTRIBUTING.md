# Contributing to PoorCloud

Documentation corrections, reproducible bug reports, tests, and focused fixes are welcome. Search [existing issues](https://github.com/MawanRequiem/PoorCloud/issues) first. Discuss new hosting modes, automatic public exposure, or production deployment changes before coding.

1. Fork the repository, clone your fork, and create a branch from `main`: `git switch -c fix/tunnel-reconnect`.
2. Follow [local setup](README.md#run-from-source). Use a disposable project and fake provider responses. Normal tests should not require tokens, public tunnels, or live deployments.
3. Keep changes focused. Include a regression test for behavior changes and update affected instructions. For recovery changes, cover both a changed URL and a repeated event for the same URL.
4. Run relevant checks from the repository root:

```sh
cd localcloud
go test -race -count=1 -timeout=60s ./engine/...
cd frontend
npm ci
npm run typecheck
npm test
npm run build
```

5. Review `git diff` and `git status`. Commit only intended files, push your branch to your fork, and open a pull request against `main`. Link the issue and report checks run, skipped platforms, and any provider side effects.
6. Address review comments on the same branch. Maintainers review the change and CI results before merging. A cross-compile is not a Windows runtime test.

Never post tokens, cookies, real project state, session exports, or unredacted logs. Report security issues privately via GitHub's **Report a vulnerability** option if available; otherwise request a private contact without posting details. No open-source license has been selected; ask the maintainer about reuse rights before redistribution.
