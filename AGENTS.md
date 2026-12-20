# AGENTS.md — Switchboard (binary/service: `switchboard`)

Working notes for anyone (human or agent) continuing this project.
Read this first, then `SETUP.md` (operator manual) and `DESIGN.md` (UI system).

---

## 1. What this is

`switchboard` is one Go standard-library binary that merges several local
OpenAI-compatible gateways into a single endpoint, adds an operator dashboard,
and publishes Artificial Analysis rankings. No dependencies, no build step for
the UI (the page is a Go raw string), one container, single host.

Reference deployment: stack host (Alpine, rootless podman, OpenRC) plus an
optional edge host (nginx + TLS) reverse-proxying `/llm/` to the stack's
private listener — see §11.

Mental model:

- **Catalog** = union of `/v1/models` from every probed upstream, first provider
  wins a duplicate id, minus hidden providers/models.
- **Tokens** authenticate clients; **devices** authenticate the dashboard.
- **Rankings** join the catalog against AA data (API + website scrape).
- **Probes** are real "hi" requests that decide whether a model is healthy.
- **Auto routes** (`auto:<category>`) resolve a category to a healthy model at
  request time, with failover.

## 2. File map

| File | Responsibility |
|---|---|
| `cmd/switchboard/main.go` | flags/env, routing, auth, SSE keepalive, body peek/rewrite, upstream discovery, reverse proxies, `buildIndex` (catalog build), inference paths |
| `cmd/switchboard/state.go` | persistent store: tokens, devices, provider prefs, model prefs, aliases, auto routes, probes, events, counters; atomic flush |
| `cmd/switchboard/dashauth.go` | dashboard auth: password → Discord approval → device fingerprint → session; cookies; rate limits |
| `cmd/switchboard/discord.go` | Discord REST + hand-rolled RFC 6455 gateway client (login buttons, audit log) |
| `cmd/switchboard/dashboard.go` | JSON API under `/dash/api/*` (auth, overview, providers, models, tokens, aliases, autoroutes, probe, rankings, devices, events, refresh, settings) |
| `cmd/switchboard/dashboard_ui.go` | the whole SPA (HTML/CSS/vanilla JS raw string), served at `/dash/`; derives its mount path from `location.pathname` |
| `cmd/switchboard/rankings.go` | AA dataset fetch/cache, website scrape, boards, matching, `?include_auto`, `?min_score`, `/v1/rankings/scores` |
| `cmd/switchboard/autoroute.go` | per-category route config, candidate ordering, `auto:<cat>` model ids, `/v1/rankings/route` |
| `cmd/switchboard/autoroute_forward.go` | auto-route inference wrapper (route checks, tier expansion to (model, provider) candidates), stream copy, failure evidence |
| `cmd/switchboard/provider_dash.go` | embedded provider dashboards: `/dash/provider-dash/<addr>/…` reverse proxy (dash-auth, passthrough provider login, cookie stripping), HTML/JS absolute-path rewriting to the `/llm/dash/provider-dash/…` prefix, frame-blocker stripping; per-provider dashboard port override (`providerPref.DashboardPort`, 0 = API port, no probing) |
| `cmd/switchboard/routing.go` | heuristic attempt engine: candidate ordering (explicit: cooldown → evidence → success rate → EWMA latency → score/provider; auto routes smart-first within tier — see autoroute.go), pre-commit failover for explicit same-id and auto routes, failure classification + cooldowns, in-memory per-(provider, model) health, `/dash/api/routing` |
| `cmd/switchboard/probe.go` | scheduler, probe execution, auto-hide/restore, per-provider opt-out, real-request evidence |
| `*_test.go` | unit/integration tests; run them all |
| `Containerfile` | two-stage build; **explicit COPY list** — see gotchas |
| `deploy/` | per-service installers, OpenRC units, updater scripts for the stack host (`updates/` = live `llmstack-update`/`update-ofm`/`common.sh` synced from the host; `zen/`+`zen-node/` = zen-proxy (current: `zen-node/`), `ofm/` = OFM unit/sync) |
| `SETUP.md` / `DESIGN.md` / `PRODUCT.md` | operator manual / UI world / product truth |

| `.impeccable/` | design context, surface brief, review captures |

## 3. Build, test, run

```sh
GOCACHE=/tmp/go-cache go build ./...
GOCACHE=/tmp/go-cache go vet ./...
GOCACHE=/tmp/go-cache go test ./...        # add -race for concurrency work
gofmt -l .                                 # must be empty
```

`GOCACHE` is required in the sandboxed dev environment; the default cache is
read-only there. The binary is static (`CGO_ENABLED=0`), stdlib only — do not
add dependencies.

Run locally (no podman needed for UI work):

```sh
./switchboard -listen 127.0.0.1:8080 -secret test -dash-password test -state-file /tmp/state.json
```

For dashboard UI work, serve a stub instead of the real backend (see §9).

## 4. Runtime configuration

Flags (env equivalents in `SETUP.md` §11):

- Listener/upstreams: `-listen`, `-upstream` (repeatable, `url|key`),
  `-discover`, `-discover-interval`, `-probe-timeout`, `-zen-*`.
- Tokens: `-secret`/`PROXY_SECRET`, `-token-file` (empty by default; dashboard
  tokens only), `-rotate-token`, `-token-ttl` (mint TTL, default 720h).
- Models: `-peek-limit` (2 MiB), `-unknown-model` (404|default),
  `-model-probe-interval` (6h), `-model-probe-retry-interval` (15m),
  `-model-probe-timeout` (45s).
- Routing: `-failover` (true), `-failover-max-attempts` (0 = all),
  `-failover-first-token-timeout` (60s); seed defaults only — a saved dashboard
  Routing policy (`state.json` `routing`) overrides them.
- Rankings: `-aa-key`, `-aa-cache`, `-aa-ttl`, `-aa-budget`, `-aa-alias`.
- Dashboard: `-dash-password`, `-state-file`, `-discord-*`, `-log-*`.
- Safety: `-allow-anonymous` (required to run with no secret).

Deployment secrets live in `/opt/switchboard/env` (0600, podman). Never print them.

## 5. HTTP surface

Proxy (bearer token unless noted):

| Path | Notes |
|---|---|
| `/healthz` | public `{"models":N,"ok":true}` |
| `/token` | mint, needs `PROXY_SECRET` header/multipart; 30d default TTL |
| `/refresh` | re-discover + re-index |
| `/v1/models`, `/v1/models/{id}` | catalog; `auto:<cat>` entries appear for enabled routes |
| `/v1/chat/completions`, `/v1/completions`, `/v1/responses`, `/v1/embeddings` | inference paths; routed by `model` |
| `/v1/rankings` | boards; `category`, `limit`, `debug`, `format=markdown`, `include_auto=1`, `min_score=N` |
| `/v1/rankings/scores?model=` | one model's score+rank per board |
| `/v1/rankings/route?category=` | auto-route resolution (enabled, min score, model) |
| anything else under `/v1/*` | forwarded to the first upstream |

Dashboard (`/dash/`, cookie auth): `/dash/api/{login,session,logout,overview,
providers,routing,models,tokens,aliases,autoroutes,probe,probes/live,rankings,devices,
events,refresh,settings}`. Mutations must be `application/json` and same-origin.
Provider dashboards embed via `/dash/provider-dash/<addr>/…` (also
`/llm/dash/provider-dash/…` for direct :8080 access): session-authenticated
reverse proxy with body/cookie rewriting, passthrough provider credentials —
see `provider_dash.go`.

`/dash/api/probes/live` is an SSE feed (`probefeed.go`): the prober publishes
`sweep-start` / `probe` / `sweep-end` events through a non-blocking hub, and the
page renders them in a fixed "live probe feed" panel (progress bar, ok/failed
counters, click a row to filter Models, auto-hide 9 s after a sweep, paused on
hover). Slow subscribers drop events, never block the sweep.

## 6. Auth

- **API tokens**: `llmp_<40 hex>`, stored SHA-256; shown once; expiry/revoke
  editable. Bootstrap file token is mirrored into the store as `legacy`.
- **Dashboard**: password → pending login (5 min) → Discord bot message with
  Approve/Deny → approval mints a device bound to a browser fingerprint
  (`X-Dash-FP`, SHA-256 of UA/locale/platform/screen/TZ/DPR) + 12h session.
  Cookies: `dash_s` (session) and `dash_d` (device), `HttpOnly`,
  `SameSite=Strict`, `Secure` behind TLS, `Path=/dash` (nginx rewrites to
  `/llm/dash`). Log-out clears both.
- Numeric limits: login attempts 8/10 min, 3 pending per IP. `clientIP` trusts
  forwarding headers only from loopback (nginx on the host).

## 7. State file (`/app/data/state.json`, host `/opt/switchboard/data`)

```jsonc
{
  "version": 1,
  "tokens":   [{ "id","name","prefix","hash","created_at","expires_at","revoked","last_used","requests","last_ip" }],
  "devices":  [{ "id","name","fingerprint","secret_hash","created_at","last_seen","last_ip","ua" }],
  "providers": { "127.0.0.1:51200": { "hidden": false, "order": 1, "no_probe": false, "label": "tuxevil" } },
  "models":   { "<model id>": { "hidden": true, "reason": "manual|auto" } },
  "aliases":  { "<model id>": "<aa-slug>" },
  "auto_routes": { "coding": { "enabled": true, "min_score": 10 } },
  "probes":   { "<model id>": { "at","ok","ms","status","error","streak","checks" } },
  "events":   [{ "ts","kind","message" }],
  "requests_total": 0, "requests_day": { "YYYY-MM-DD": 0 }
}
```

Files are written atomically (temp + rename); failed writes retry. The catalog
itself is NOT persisted — it is probed on start and every 5 min.

## 8. Catalog & routing

- Discovery probes local ports (plus `-upstream` and zen) in parallel; names are
  addresses, `origin` is `configured` / `discovered` / `zen`. Configured
  upstreams get `-upstream-timeout` (default 12 s) instead of the 5 s port-scan
  budget: a keyed gateway like perchai-2api may mint/refresh a session before it
  answers `/v1/models`, and too tight a budget drops its whole catalog ("silent").
- `buildIndex` merges: provider order, hidden providers dropped, hidden models
  dropped, first provider wins a duplicate id. `snap.all` keeps everything for
  the UI.
- Hidden is by model id (all providers); a hidden model is absent from
  `/v1/models`, routing, rankings and auto routes.
- `auto:<category>` is resolved in `autoroute_forward.go`: within a tier,
  models order smart-first (cooldown last, recently-failed sunk, then AA
  score → smoothed success rate → EWMA latency → provider order,
  `sortRouteEntries` in `autoroute.go`); per-model providers keep the
  health-first order, and the request walks **every** candidate (each
  model's providers together):
  above the cutoff first, then scored below it, then unscored served models.
  Explicit model ids fail over only across providers serving the same id —
  never a substitute model. Failover happens only pre-commit (transport error,
  recordable non-2xx, or no meaningful token inside the first-token budget);
  client-shaped 400/422 bodies pass through verbatim and are recorded nowhere.
  All-fail (or an empty catalog) = 503 naming what was tried; there is no
  attempt cap unless the Routing policy sets one. A cancelled caller stops
  the walk.
- Route categories are dynamic (`gateway.routeCategories`): the seven curated
  computed boards keep short ids (`coding`…`vision`), and every other
  higher-is-better board key in the live dataset (`intelligence`, `finance`,
  `frontiercode-2-0`, `speed`, `value`, …) is routable by its own key. The
  dashboard lists configured routes (enabled first, paused after), offers an
  add-route picker built from `available`, and supports Pause (keeps the cutoff)
  and Forget (`DELETE /dash/api/autoroutes/<category>`). Cutoffs are validated
  against the board's unit: 0-100 for `index`/`score`/`%`, larger for others;
  lower-is-better boards are excluded because a minimum would invert them.

## 9. Dashboard UI conventions

- The page is one Go raw string; strict CSP (inline style/script only, no
  external assets). Vanilla JS, `textContent` only (no `innerHTML`).
- World: ObsidianUI Dashboard Shell dark port — `#161616` ground, surface
  controls, 6–12px radii, dot+word state marks, catno namespaces
  U/P/C/T/M/N/B/A. Premade patterns (shell, status strips, confirm dialog)
  are ported to vanilla CSS/JS in the same string, never React/external
  assets. See `DESIGN.md`.
- Mount path: `MOUNT` is derived from `location.pathname`, so the same HTML
  works at `/dash` and `/llm/dash`.
- Wide tables stack under 700px; tables that repeat per group use fixed column
  grids; the Providers page is single-column provider rows (secondary label/
  dashboard-port options behind a per-row gear) instead of a table; the spine
  is sticky with its own scrolling nav and a resizable width (`--sbw`,
  persisted); the tooltip is a fixed
  layer (`#tip`), never a clipped pseudo-element.
- Updates should patch in place (`paintProbes`, `paintBoards`) rather than
  re-render the route.
- UI QA harness: serve a stub (`python3 -m http.server` + JSON fixtures or a
  tiny handler), drive it with Playwright (`npx @playwright/cli@latest`), assert
  no horizontal overflow at 1440/390 and capture to `.impeccable/review/`.

## 10. Rankings pipeline

- Two sources, both cached in `aa-cache.json`: the free AA API (4 pages, quota)
  and the public leaderboard page (RSC payload, no quota, own TTL/backoff).
- Scrape is single-flight with a 5-minute failure backoff; hydration builds a
  copy of the dataset and swaps the pointer (handlers read it lock-free).
- Boards: AA indices + per-benchmark boards + computed `auto-*` boards
  (coding/agentic/reasoning/knowledge/science/tools/vision). Computed boards
  are off by default (`include_auto=1`).
- Matching: normalize → exact slug → family key; variant class comes from AA
  display names; a reasoning id never maps to AA's non-reasoning sibling.
- `min_score` filters before truncation so counts/ranks describe the whole board.

## 11. Deployment runbook (reference shape)

The reference deployment splits two roles across two Alpine hosts (they may
also be one host): the **stack host** runs switchboard and its providers under
rootless Podman + OpenRC; an optional **edge host** runs nginx + TLS and
reverse-proxies `/llm/` to the stack host's private listener. Keep the stack
listener bound to a private interface only, and firewall it to the edge host.

Example edge script (edge host):

```sh
ufw allow from <edge-ip> to any port 8080 proto tcp   # on the stack host
```

| Piece | Location | Listen |
|---|---|---|
| switchboard | `/opt/switchboard` (sources, env, data), image-only (no build host); upstreams = OFM `:18900` + tuxevil-rotator `:51200` + zen-proxy `:8788` (zen-gated) | private IP `:8080` |
| tuxevil-rotator | `/opt/tuxevil-rotator` (data/accounts.json holds migrated Codex+Antigravity refresh tokens, 0600), image digest-pinned in unit; file mode (no Postgres, virtual keys unenforced, must stay loopback) | `127.0.0.1:51200` |
| ofm | `/opt/ofm` (git checkout + node_modules + `bin/bun`) | `127.0.0.1:18900` |
| gpt-load (DEPRECATED 2026-12-21: stopped, removed from runlevel; data kept) | `/opt/gpt-load` (env, `data/gpt-load.db` + `encryption.key`), image pinned in unit; retained for Codex luna/sol + Gemini keys after the account migration to tuxevil-rotator (its Antigravity pool is TOS-dead) | `127.0.0.1:18902` |
| zen-proxy | `/opt/zen-proxy` (data: `zen-proxy.json`), image built off-host from `12errh/zen-proxy` main (Bun required — the Zen gateway fingerprints the TLS stack); wired as a zen-gated explicit upstream (`-zen-upstream`, keyless `PROXY_UPSTREAMS` spec kept by `ofm-sync-upstream`); no auto-updater | `127.0.0.1:8788` |
| logs | `/var/log/{switchboard,ofm,gpt-load,zen-proxy,tuxevil-rotator}` | |
| updates | updater scripts + `llmstack-update`, cron `17 4 * * *`, webhook `/etc/llmstack/discord-webhook` | |

Unit templates live in `deploy/stack/` (switchboard's is generic — add your
private bind as a `-listen` flag on the server copy only).

Podman quirks on the reference stack host (cost an hour, remember them):

- Rootless storage must be **vfs** (`~/.config/containers/storage.conf` for
  the service users): the kernel has no `fuse`, so overlay/fuse-overlayfs
  cannot mount.
- The `cgroups` OpenRC service must be enabled at boot; without it podman 6
  cannot create cgroups.
- `crun` **1.30.1** is pinned on purpose on the reference host. Alpine edge
  ships 1.31, which refuses `--memory` when it cannot create a cgroup
  (`cannot set limits without cgroups`); 1.30.1 tolerates the same situation.
- `--userns=keep-id:uid=1000,gid=1000` keeps the mapped container user matching
  the service user that owns the data dirs (adjust uids to your images).
- Provider ports stay loopback; only switchboard's listener binds the private
  interface.
- **Never delete `/tmp/podman-rt` on the stack host.** Rootless podman's
  runroot is pinned there even though the units export `/run/<service>`;
  deleting it orphans running containers (conmon/pasta keep the ports), and
  `--replace` cannot see them, so a restart dies with
  `address already in use`. Recover by stopping the unit, killing the stale
  `proxy`/`pasta` PIDs, then starting.
- **The stack host cannot `podman build`** (no fuse; buildah mounts the build
  context with native overlay and fails `userxattr: no such device`).
  Switchboard is image-only: build the image on a machine with overlay
  storage (or assemble it manually — see `SETUP.md` §16), `podman load` it on
  the stack host, then restart the unit.

**gpt-load (deprecated 2026-12-21, removed from the stack):** the multi-credential gateway owns provider pools (e.g. Codex,
Antigravity, Gemini AI Studio — create groups as needed). Its Antigravity
and Codex **subscription accounts were migrated to tuxevil-rotator**
(decrypt `credentials.data` with PBKDF2/HMAC-domain AES-256-GCM per
`internal/platform/encryption` upstream, import refresh tokens via the
rotator CLI); `ofm-sync-upstream` now emits only the rotator upstream (the
gpt-load line was dropped on 2026-12-21, when gpt-load was removed from the
stack). gpt-load had stayed wired for Codex models the rotator did not
dispatch yet (luna/sol) and Gemini keys; its Antigravity pool was TOS-dead
(appeal page shows
“active” — the suspension is service-scoped and reproduces in any client). Its
data, including the AccessKey at `/opt/gpt-load/access-key` (0600), is kept
at `/opt/gpt-load` for rollback; the `PROXY_UPSTREAMS` line no longer includes
`http://127.0.0.1:18902|<key>`.
The management/login key lives in `/opt/gpt-load/env` (`AUTH_KEY`); the UI is
loopback-only — reach it via `ssh -L 18902:127.0.0.1:18902 <stack-host>` or the
Switchboard dashboard's embedded provider view. The image tag is pinned; bump
it by hand (`podman pull ghcr.io/tbphp/gpt-load:<tag>` + edit the unit) and
back up `data/gpt-load.db` **with** `data/encryption.key` — losing the key
makes all stored credentials unreadable. gpt-load's own `AUTH_KEY` mutation
API requires `Authorization: Bearer <AUTH_KEY>` and an `Idempotency-Key`
UUID v4; AccessKeys with `allowed_cidrs` see the container host's private IP,
not 127.0.0.1, so leave CIDRs unset for loopback use.

The edge nginx routes everything under `/llm` to the stack host: `/llm` →
`/llm/dash/`, `/llm/dash/` → `/dash/`, `/llm/v1/...` → `/v1/...`,
`proxy_cookie_path /dash /llm/dash`, SSE-friendly timeouts. Old `/dash` 301s
to `/llm/dash/`. Switchboard trusts `PROXY_TRUSTED_PROXIES=<edge-ip>` and
reads the last `X-Forwarded-For` hop.

Deploying switchboard is manual: build the image somewhere with overlay
storage, transfer it, `podman load`, `rc-service switchboard restart`, then
check the health endpoint on its bind address. The source tree lives in
`/opt/switchboard` for reference; nothing builds it on the stack host.

**Rollback:** keep the previous image tagged (e.g. `:rollback` or
`pre-<change>`) and the previous unit intact. Retag, restart, re-verify.
Provider accounts migrated into a gateway do not roll back — they live in
that gateway's data from then on.

Deploy loop (admin-mediated, no host-to-host SSH). After every deploy, sync
any changed unit/updater copies back into `deploy/`:

```sh
tar -cf - cmd go.mod Containerfile SETUP.md AGENTS.md DESIGN.md PRODUCT.md README.md \
  | ssh <stack-host> 'sudo -n tar -C /opt/switchboard -xf -'
# build the image on a machine with overlay storage, then:
podman save localhost/switchboard:latest | ssh <stack-host> 'sudo -n -u podman env HOME=/home/podman XDG_RUNTIME_DIR=/tmp/podman-rt podman load'
ssh <stack-host> 'sudo -n rc-service switchboard restart'
```

**Updater rules:**

- A health probe for a keyed endpoint must send `Authorization: Bearer <key>`.
  An unauthenticated probe reports a healthy service as broken, rolls it
  back, and declares the rollback unhealthy too.
- Never read a child's exit status with `code=$?` after `if cmd; then ... fi`:
  the compound status is 0 when the condition fails. Run the command, capture
  `$?` immediately, then branch.
- Rollback must restart and re-run the same health check, and say so loudly
  when the old build also fails.
- Only `update-ofm` and `update-rotator` run from `llmstack-update`
  (rotator: digest pull + unit rewrite + restart + health check, opt-in pin
  at `/usr/local/lib/llmstack/rotator-pinned-digest`); switchboard and
  zen-proxy are image-only and updated by hand (gpt-load was removed from the
  stack on 2026-12-21).

Verify a deploy: local `/healthz` model count, `podman logs` shows `listening` +
`discord bot connected`, and the edge health URL returns the same count.

**Catalog scope:** `ofm`, `tuxevil-rotator` and `zen-proxy` (zen-gated to the free
list) are the wired upstreams in the reference deployment (gpt-load was removed
2026-12-21, data kept at `/opt/gpt-load`); other providers
are discovered by port scan or added via `PROXY_UPSTREAMS`. `perchai-2api`
is an optional sibling integration (disabled by default — see §13).

## 12. Known limits (accepted)

Written up in `SETUP.md` §13b: no per-token stream cap, `/refresh` by any
bearer, best-effort body peek (unpeeked bodies bypass hidden-model and
`auto:<cat>` resolution), 15 s state flush with no shutdown flush, fail-open
Discord allowlist unless configured, cookie path tied to the nginx rewrite.

## 13. perchai-2api integration notes

Perch AI can be exposed through the separate `perchai-2api` project
(github.com/ZYHUO/perchai-2api) as another loopback provider. It is not
bundled here; these are the integration facts that matter if you wire one in:

- **The gate fingerprints the User-Agent.** Requests must send exactly
  `perchai-cli/<version>`; extra suffixes get `403 perch_surface_required`,
  and old versions are rejected (the version must stay current — the npm
  dist-tag `registry.npmjs.org/perchai-cli/latest` is the public source).
- **Turn-ticket minting is slow** (tens of seconds from some hosts); budget
  ~45s or probes report `turn_ticket_unavailable`.
- **Plan selection is separate from signup:** a fresh account needs a plan
  picked (Starter via a Supabase RPC) before tickets carry a plan and work.
- **Treat the integration as fragile and account-risky:** unofficial-client
  use has been observed to get accounts banned (`banned` /
  `401 not_authenticated` on every terminal-session endpoint). Use throwaway
  accounts, expect breakage, and keep the provider hidden in switchboard
  (`hidden` + `no_probe` provider prefs) until it demonstrably works.
- Local patches that proved necessary in one deployment: exact CLI
  User-Agent, sticky per-key account rotation with cooldowns fed by real
  chat outcomes, a per-account model gate learned from provider refusals,
  and a local plan gate (`PERCH_PLAN`) that fast-fails blocked models.

## 14. Debugging cheatsheet

```sh
# container state / logs
sudo -n podman ps --format '{{.Names}} {{.Status}}'
sudo -n podman logs --tail 50 switchboard
sudo -n tail -50 /var/log/switchboard/container.log

# state without secrets
sudo -n python3 -c 'import json;d=json.load(open("/opt/switchboard/data/state.json"));print(len(d["tokens"]),len(d["devices"]),len(d.get("models",{})))'

# catalog / health
curl -s http://127.0.0.1:8080/healthz
curl -s https://<edge-host>/llm/healthz

# rankings (needs a token)
curl -s -H "Authorization: Bearer $TOK" 'http://127.0.0.1:8080/v1/rankings?include_auto=1&min_score=40'

# probes (dashboard API; cookie + X-Dash-FP)
curl -s -H "Cookie: dash_d=…" -H "X-Dash-FP: …" http://127.0.0.1:8080/dash/api/models

# perch ticket (exact CLI UA!)
curl -s -X POST https://app.perchai.app/api/perch-terminal/turn-ticket \
  -H "Authorization: Bearer $PERCH_TOKEN" -H 'User-Agent: perchai-cli/2.4.126' \
  -H 'x-perch-locale: en' -H 'Content-Type: application/json' \
  -d '{"surface":"cli","profile":"standard"}'
```

## 15. Conventions

- Guard clauses, early returns, no nested pyramids; single-responsibility files;
  stdlib only; terse factual logs and audit text.
- Never print secrets (tokens, bot token, AA key, `PROXY_SECRET`, perch keys);
  rotate the bootstrap token by replacing the token file.
- Tests come with behaviour changes; `go test -race` for concurrency work.
- Any new `.go` file must be added to the `COPY` line in `Containerfile` or the
  server build fails with undefined symbols (happened twice).
- Keep `SETUP.md` (operator truth) and `DESIGN.md` (UI world) in step with code;
  `PRODUCT.md` describes the operator and the deployment, not features.

## 16. Open work

1. Perch is **blocked by account bans**, not by the proxy: the surface gate and
   plan gate are known, but all three accounts answer `banned` /
   `401 not_authenticated`. Revisit only with a fresh account used through the
   official client; the provider is hidden meanwhile.
2. Plan auto-selection endpoint is known:
   `POST /rest/v1/rpc/perch_ai_select_starter_with_data_notice` with
   `{"p_notice_version":"2026-09-13"}` — implement it behind a config flag when
   accounts exist again (it respects server-side bans).
3. Consider a real UA source if Perch adds a version endpoint (currently npm).
4. Image/embeddings remain unsupported (no upstream serves them); optional
   routing pass-through for `/v1/images/generations` documented in the session
   notes.
5. Optional: prune `auto` hide prefs/probe rows for models that vanish upstream.
