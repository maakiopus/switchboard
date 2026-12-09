# Switchboard

Switchboard (binary and service name: `switchboard`) is a single-binary,
standard-library-only Go gateway that merges several local
OpenAI-compatible model providers into one endpoint — with heuristic failover
routing, Artificial Analysis rankings and auto-routes, scheduled model health
probes, and an authenticated operator dashboard. No dependencies, no cgo, no
build step for the UI (the dashboard page is embedded in the binary).

> **AI-use notice:** this codebase was written with AI coding assistants
> working under human direction and review. Treat it accordingly: read the
> code before deploying it, especially anywhere near authentication, tokens,
> or proxying, and do not expose an instance to a network you do not trust
> until you have reviewed its configuration and secret handling yourself.
> The author provides it **as is, without warranty of any kind** (see
> `LICENSE`); you are responsible for your own deployment, credentials, and
> compliance with your providers' terms (including free-tier limits).

## Features

- **Unified `/v1` endpoint** — `/v1/models`, chat completions, completions,
  responses and embeddings over providers discovered by local port scan and
  explicitly configured upstreams (`url|key` specs, keyed gateways supported).
- **Heuristic failover routing** — explicit model requests fail over across
  every provider serving that id; `auto:<category>` requests walk ranked
  candidates (above cutoff → below cutoff → unscored). Candidates are ordered
  by learned per-(provider, model) health: cooldowns (Retry-After aware,
  classified by cause), recent probe evidence, smoothed success rate and EWMA
  latency, then AA score / operator provider order. Failover happens only
  before a response commits (pre-first-token for streams); client-shaped
  400/422s pass through untouched. A request fails only when every option has.
- **Rankings & auto-routes** — Artificial Analysis boards (API + leaderboard
  scrape) with per-category `auto:<category>` virtual models and minimum-score
  cutoffs that act as preferences, not walls.
- **Functional probes** — scheduled (and manual, per-model / per-provider)
  real "hi" checks with auto-hide/restore and a live SSE probe feed.
- **Dashboard** (`/dash/`) — provider cards (merge order, visibility, checks,
  dashboard-port override), model ledger, tokens, aliases, rankings with
  per-model health state, devices, audit events with Discord mirroring, and a
  Routing page explaining candidate order. Auth: master password → Discord
  approval → fingerprint-bound remembered device (`SETUP.md` §15E).
- **Embedded provider dashboards** — each provider's own web UI opens in an
  iframe through the proxy (`/dash/provider-dash/<addr>/…`), with passthrough
  provider login. See `provider_dash.go`.
- **Zen free-model gating** — zen-classified upstreams are restricted to the
  free-model list (`-zen-upstream`); works with
  [12errh/zen-proxy](https://github.com/12errh/zen-proxy) (Bun required).

## Quick start

Requires Go (see `go.mod`). Build and run locally:

```sh
go build -o switchboard ./cmd/switchboard
PROXY_SECRET=change-me ./switchboard -listen 127.0.0.1:8080 -discover=false
```

Minimal useful flags (full table in `SETUP.md` §11):

| Flag / env | Purpose |
|---|---|
| `-listen` | bind address (default `0.0.0.0:8080`) |
| `-upstream` / `PROXY_UPSTREAMS` | explicit upstreams, repeatable `url` or `url\|key` (env: whitespace-separated) |
| `-secret` / `PROXY_SECRET` | token-mint secret; without it the proxy refuses to start unless `-allow-anonymous` |
| `-token-file` | optional bootstrap token file; empty = dashboard-issued tokens only |
| `-dash-password` / `DASH_PASSWORD` | enables the dashboard |
| `-aa-key` / `AA_API_KEY` | enables `/v1/rankings` |
| `-failover`, `-failover-max-attempts`, `-failover-first-token-timeout` | heuristic routing defaults (dashboard Routing policy overrides once saved) |
| `-model-probe-interval`, `-model-probe-retry-interval` | scheduled functional checks |

Secrets belong in an env file (0600), never in flags visible in process lists
where avoidable — see `SETUP.md`.

## Deployment

The reference deployment (rootless Podman, OpenRC, vfs storage quirks,
image-only updates, edge nginx) is documented in
[`SETUP.md`](SETUP.md) (§15–§16) and [`docs/deployment-status.md`](docs/deployment-status.md)
(current snapshot + redeploy runbooks). Design system:
[`DESIGN.md`](DESIGN.md); product notes: [`PRODUCT.md`](PRODUCT.md).

## Credits & notices

- Dashboard UI patterns (Dashboard Shell, Status Bars, confirm dialogs) are
  ported in vanilla form from [ObsidianUI](https://www.obsidianui.dev)
  (MIT-licensed); no code is copied from it and it is not a runtime dependency.
- Rankings data: Artificial Analysis. Provider gateways (OFM, GPT-Load,
  zen-proxy and others) are separate projects and are not included here.

## License

Copyright (C) 2026 Hemanth.

This program is free software: you can redistribute it and/or modify it under
the terms of the GNU General Public License as published by the Free Software
Foundation, either version 3 of the License, or (at your option) any later
version. See [`LICENSE`](LICENSE) for the full text.
