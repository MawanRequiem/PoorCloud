# PoorCloud / LocalCloud

> **"The Minimalist Hypervisor"** — A lightweight desktop orchestrator that turns local dev servers into cloud-accessible endpoints.

## Status

🚧 **Active Development — Alpha** (v0.1.0-dev)

[![Build](https://github.com/MawanRequiem/PoorCloud/actions/workflows/build.yml/badge.svg)](https://github.com/MawanRequiem/PoorCloud/actions/workflows/build.yml)

## What It Does

LocalCloud is a Wails-based desktop app (Go + React/TypeScript) that lets you:

1. **Scan** any Node.js project folder — auto-detects framework (Next.js, Vite, Remix, CRA), dev command, and port
2. **Launch** dev servers with OS-level resource limits (RAM + CPU caps via cgroups on Linux, Job Objects on Windows)
3. **Expose** local servers to the internet via Cloudflare Tunnels (free `trycloudflare.com` domain or custom CNAME)
4. **Sync** environment variables to Vercel and trigger redeployments
5. **Monitor** live RAM/CPU usage with real-time charts and streaming logs
6. **Manage** multiple projects from a single dashboard with per-project isolation

## Support and limitations

See the [hosting guide](../README.md) and [execution checklist](../docs/flexible-hosting-execution-plan.md#20-execution-checklist-and-completion-accounting). R00–R09 have Linux evidence. R10 is partial. Windows execution and live provider acceptance remain pending. Select Recovery on project cards, then use Bring online or enable desktop login recovery. Quick Tunnel auto-deployment is opt-in per Vercel connection.

## Quick Start (Development)

```bash
# Prerequisites: Go 1.26.8+, Node.js 22+, Wails CLI v2.12
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0

# Linux: install system deps
sudo apt-get install libgtk-3-dev libwebkit2gtk-4.1-dev

# Run in dev mode (hot reload)
cd localcloud
wails dev -tags webkit2_41

# Build production binary
wails build -tags webkit2_41
```

## Tech Stack

- **Backend:** Go 1.26.8+ (stdlib-first — no ORM, no framework)
- **Frontend:** React 19, TypeScript, TailwindCSS v4, Recharts, Framer Motion, react-window
- **Desktop: **[Wails](https://wails.io/) v2.12 — Go ↔ React bindings via CGO/memory mapping, no HTTP server
- **Tunnels:** Cloudflare `cloudflared` CLI (ephemeral + permanent)
- **Secrets:** OS Keyring (DPAPI on Windows, Freedesktop Secret Service via D-Bus on Linux)

## Architecture

```
Dashboard (Landing)
├── Sidebar — project list + settings
├── Project Grid — cards with status, mini sparklines, health badges
│   └── Expanded Detail — full charts, log terminal, tunnel URL
├── AddProjectModal — DropZone → ControlPanel → Launching
├── SettingsPanel — default RAM/CPU/tunnel mode
└── OOMModal — crash recovery

Go Engine
├── engine/scanner/    — package.json parsing, framework detection
├── engine/process/    — dev server runner, OS limiters, monitor, logpipe
├── engine/tunnel/     — TunnelManager (per-project cloudflared instances)
├── engine/vercel/     — Vercel API (env upsert + redeploy)
├── engine/keyring/    — OS keyring (DPAPI + D-Bus)
├── engine/projects/   — ProjectRegistry (multi-project lifecycle)
└── engine/core/       — config, sysinfo, validation
```

## Test Project

A minimal test app is included at `test-note-app/` — a zero-dependency Node.js note-taking server on port 3000.

## License

Private development — not yet licensed.
