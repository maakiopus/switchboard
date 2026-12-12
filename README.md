<p align="center"><img src="assets/logo.png" alt="Switchboard logo" width="160" height="160"></p>

# Switchboard

Switchboard merges several local OpenAI-compatible providers into a single
endpoint. One Go binary, standard library only; the dashboard is embedded
in it, so there is no build step and no runtime dependency to install.

> [!WARNING]
> **This codebase was written with AI coding assistants**, under human
> direction and review. Read it before deploying — particularly the auth,
> token and proxying paths — and do not expose an instance to a network you
> do not trust until you have reviewed its configuration and secret handling
> yourself. It is provided **as is, without warranty** (see `LICENSE`); your
> deployment, credentials and compliance with your providers' terms are your
> responsibility.

## What it does

- Serves `/v1/models`, chat completions, completions, responses and
  embeddings over providers found by local port scan or configured
  explicitly (`url|key` upstream specs).
- Routes around failures before they reach the client: explicit requests
  fail over across providers serving the same model id, ordered by learned
  per-provider health — cooldowns, probe evidence, success rate, latency.
  `auto:<category>` requests walk ranked candidates smart-first within each
  tier (above the cutoff, then scored below it, then unscored): cooled and
  recently-failed models sink, then AA score decides, so an unproven smart
  model beats a proven mediocre one and failover absorbs dead attempts.
  Client errors (400/422 about your request body) pass through untouched.
- Publishes Artificial Analysis rankings and resolves `auto:<category>` to
  the smartest available model above your cutoff (falling back below it, then to
  unscored models, rather than failing on a score).
- Probes models functionally on a schedule (and on demand, per model or per
  provider), auto-hiding failures and restoring recoveries.
- Runs an operator dashboard at `/dash/`: providers, models, tokens,
  aliases, rankings, devices, routing policy and audit log. Sign-in is
  master password → Discord approval → fingerprint-bound device (`SETUP.md` §15E).
- Embeds each provider's own dashboard in an iframe through the proxy
  (`/dash/provider-dash/<addr>/…`, passthrough login) — see `provider_dash.go`.
- Gates zen-classified upstreams to the free-model list (`-zen-upstream`),
  e.g. [12errh/zen-proxy](https://github.com/12errh/zen-proxy) (requires Bun).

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
