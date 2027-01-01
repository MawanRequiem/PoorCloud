# PoorCloud

PoorCloud (desktop app: LocalCloud) helps you host web apps on your own computer. It started with a problem after power cuts: restarting a local API, opening another Cloudflare Quick Tunnel, and giving a Vercel frontend the new API URL meant repeating the same terminal steps every time.

**Alpha. No domain purchase required.** Choose projects once and click **Bring online** after an outage. Optionally start them at desktop login and redeploy a Git-linked Vercel frontend when Cloudflare assigns a new URL. Both options are off by default.

**Start privately.** Choose **Add project**, select a trusted folder, then review the commands, ports and resource limits. **Save only** runs nothing. **Start locally** runs the selected services without opening a tunnel. Use **Stop** to end a project. Publishing and automatic deployment are separate choices.

This guide describes the [development panel](https://github.com/MawanRequiem/PoorCloud/tree/develop). The default `main` branch does not include it yet. See the [implementation checklist](https://github.com/MawanRequiem/PoorCloud/issues/3) and [release evidence](docs/flexible-hosting-acceptance.md) before relying on a specific platform or provider.

## Choose a hosting setup

| Setup | What works today |
| --- | --- |
| Local API, frontend on Vercel | Publish the API through a temporary `https://…trycloudflare.com` address. Update a Vercel environment variable and redeploy manually or automatically. |
| Frontend and API on your computer | Start paired services privately through a local gateway. Serve a static build or start a frontend process. Local hosting does not require Vercel. |
| Local only | Start a development server, inspect logs and resource usage, and stop it without exposing it publicly. |

The computer must be on and connected for remote access. Closing the window can leave services running in the tray. Use Quit to stop managed services. A temporary URL is not authentication. Never expose an unprotected admin panel, debug server, or private data.

## Run from source

Use Go 1.26.8 or newer, Node.js 22 with npm, Git, and Wails v2.12. On Ubuntu 24.04, install native dependencies first:

```sh
sudo apt-get update
sudo apt-get install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

```sh
git clone --branch develop https://github.com/MawanRequiem/PoorCloud.git
cd PoorCloud/localcloud
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0
export PATH="$(go env GOPATH)/bin:$PATH"
wails doctor
npm --prefix frontend ci
wails dev -tags webkit2_41
```

For a Linux build, run `wails build -tags webkit2_41` from `localcloud`. On Windows, install WebView2, make sure the Go binary directory is on `PATH`, and use `wails dev` or `wails build` without the Linux tag.

On Linux without usable cgroups, install `taskset` and `prlimit` in `/usr/bin` or `/bin` for fallback limits. PoorCloud does not search `PATH` for these tools. CPU affinity and address-space limits are partial substitutes for cgroup quotas.

For a local smoke test, run `node test-note-app/server.js` from the repository root and open [localhost:3000](http://localhost:3000). Stop it with Ctrl+C before using the same port in PoorCloud. This tests the sample server, not the tunnel or Vercel.

Managed runtimes: Node.js 20.18.0 and 22.17.1, Bun 1.1.29, Python 3.12.7, and Go 1.23.1 for Linux x64/arm64 and Windows x64. On Linux, managed Node.js, Bun, and Python require glibc. Bun on x64 requires AVX2.

FrankenPHP 1.12.7 (PHP 8.5.11) is managed on Linux x64 only, for classic projects and prepared Laravel projects using their public root. macOS managed runtimes and managed PHP on Windows are not supported; no universal framework support is implied. Choose a system or managed runtime per service; PoorCloud does not change global `PATH`.

## Connect a local API to Vercel

1. Make the frontend read its API base URL from a variable such as `VITE_API_URL` or `NEXT_PUBLIC_API_URL`. Use the exact key your app reads. Only put public information in browser-visible variables.
2. Add the trusted backend project, check its command and port, and start it. Verify that it responds locally. Install or select `cloudflared` for publishing.
3. Publish through a Quick Tunnel. Wait for public readiness and check the new HTTPS URL. If the browser calls the API directly, allow the intended frontend origin in the API's CORS settings.
4. In the frontend connection, select or create a Vercel connection. Enter the Git-linked project ID, team ID if applicable, and variable name. Start with **Preview** and an explicit Git branch. **Production** uses the linked production branch.
5. For automatic recovery, enable **Automatically update the URL and redeploy** before saving and deploying. This authorizes future deployments to the selected target without another prompt, including production. Leave it unchecked for manual sync. PoorCloud checks the endpoint and Git link, updates the scoped variable if needed, verifies the value, then requests a deployment. Existing browser bundles still contain the old URL until rebuilt and reloaded.
6. Wait for `READY`. Open the new deployment and check the browser's Network panel for a successful request to the new hostname.

## Recover after a power cut

1. On the dashboard, set **Startup priority** to anything other than **Off** for each project to restore. This choice is saved in your desktop profile. Batch selection is temporary. Choose only trusted projects: recovery runs configured commands and can publish services.
2. Open PoorCloud and click **Bring online**. Stopped projects start with saved publishing settings. Running projects keep their processes; missing publications can retry. Check partially running services individually. Local-only projects stay private.
3. Optional: enable **Start selected projects at desktop login** from a built executable in a stable location. Linux uses XDG autostart; Windows uses the current user's Run key. This is not a boot service. Disable the option before moving or deleting the executable. Ordinary manual launches still wait for the button.

Automatic Vercel sync follows the **frontend connection**, independently of the recovery checkboxes. It applies to verified Quick Tunnels, not named tunnels or static uploads. A successful deployment for the same URL and configuration is skipped. To opt out, uncheck automatic deployment in the connection and choose **Disable automatic deployment without redeploying**.

**Interrupted deployment:** If a previous deployment has an unknown outcome, check Vercel before trying again. A request may have succeeded even if the response was lost.

**Troubleshooting:** If connection storage fails on Linux, check that your desktop Secret Service is running and unlocked. If sync rejects the endpoint, check public HTTPS reachability and service health; `localhost` is not reachable from Vercel. If the variable changed but the site did not, check the deployment status, target, branch, and frontend variable name. Never paste tokens into issues or commit them.

## How it works

[Wails startup](localcloud/main.go) loads saved projects and binds the [React/TypeScript desktop UI](localcloud/frontend/src) to Go. The [project registry](localcloud/engine/projects) coordinates [processes](localcloud/engine/process), [gateway routing](localcloud/engine/gateway), and [tunnel readiness](localcloud/engine/tunnel). The [deployment bridge](localcloud/app_frontend.go) retrieves credentials from the OS keyring and calls the [Vercel client](localcloud/engine/vercel/sync.go). No separate database server is required.

See the [release acceptance report](docs/flexible-hosting-acceptance.md) for Windows and Linux desktop checks, package rehearsals and remaining [release gates](docs/flexible-hosting-execution-plan.md#20-execution-checklist-and-completion-accounting). Local tests do not verify live Cloudflare or Vercel deployments.

## Contribute

[Report a bug or propose a feature](https://github.com/MawanRequiem/PoorCloud/issues/new/choose), or follow the [contribution guide](CONTRIBUTING.md) for setup, checks, and pull requests. No open-source license has been selected yet.
