# Contributing to PoorCloud

Documentation corrections, reproducible bug reports, tests, and focused fixes are welcome. Search [existing issues](https://github.com/MawanRequiem/PoorCloud/issues) first. Discuss new hosting modes, automatic public exposure, or production deployment changes before coding.

1. Find a task in the [panel checklist](https://github.com/MawanRequiem/PoorCloud/issues/3) or open an issue first. Use a plain-language title, explain the impact, give a reproducible example and list observable acceptance checks. Include dependencies and scope limits. Maintainers apply one type (`bug`, `enhancement`, `documentation`, `testing`, `ci` or `tracking`), one `area: …`, one `priority: high` or `priority: normal`, and a milestone. Use high priority for integration blockers.
2. Fork and clone the repository. Start each task from upstream `develop`, not `main` or another feature branch. Use a separate worktree for parallel work. For example, for issue #5:

   ```sh
   git remote add upstream https://github.com/MawanRequiem/PoorCloud.git
   git fetch upstream develop
   git switch -c fix/5-project-isolation upstream/develop
   ```

3. Follow the [local setup](README.md#run-from-source) from the dependency installation step. Use a disposable project and fake provider responses. Normal tests should not require tokens, public tunnels, or live deployments.
4. Keep changes focused. Include a regression test for behavior changes and update affected instructions. For recovery changes, cover both a changed URL and a repeated event for the same URL.
5. Run the relevant checks from the repository root:

```sh
cd localcloud
go test -race -count=1 -timeout=180s ./engine/...
cd frontend
npm ci
npm run typecheck
npm test
npm run build
```

6. Review `git diff` and `git status`. Commit only intended files in logical steps, e.g. `fix(projects): isolate approvals by project (#5)`. Push to your fork and open a focused PR against `develop`. Use a conventional title, `Refs #5`, matching labels and milestone. Report checks, skipped platforms and any provider side effects.
7. Address review comments on the same branch. Maintainers review the change and CI results before merging. A cross-compile is not a Windows runtime test. GitHub only honors closing keywords for the default branch. Use a separate reviewed integration PR to `main` and close only verified work.

## SonarQube before a pull request

Before opening a PR, push the branch to the shared repository and wait for **SonarQube branch quality gate** for the exact head SHA. Include the run link in the PR. Fork contributors can scan a local checkout or ask a maintainer to scan a reviewed copy, without sharing credentials. A skipped or failed job is not a pass. After opening the PR, also check the merge build and SonarQube Cloud status when available.

Maintainers configure a reachable SonarQube Server with branch analysis enabled, the repository variable `SONAR_HOST_URL`, and a project-scoped `SONAR_TOKEN` secret in the protected `sonar-analysis` environment. Limit environment access to trusted branches and require reviewer approval where supported. Fork PR jobs never receive that token. Community Build can scan the exact revision in a separate local project with a recorded `develop` baseline; it cannot accept `sonar.branch.name`.

For a local scan, produce coverage from the affected tests, then use the quality gate from the repository root:

```sh
(cd localcloud && go test -coverprofile=go.cover ./engine/...)
npm --prefix localcloud/frontend ci
npm --prefix localcloud/frontend test -- --coverage.enabled --coverage.reporter=lcov
sonar-scanner -Dsonar.projectKey=your-local-project -Dsonar.scm.revision="$(git rev-parse HEAD)"
```

Set `SONAR_HOST_URL` and `SONAR_TOKEN` in the scanner environment. Do not put them in commands, tracked files or PR notes. Record the revision, baseline, gate result and checks not run.

Never post tokens, cookies, real project state, session exports, or unredacted logs. Report security issues privately via GitHub's **Report a vulnerability** option if available; otherwise request a private contact without posting details. No open-source license has been selected; ask the maintainer about reuse rights before redistribution.
