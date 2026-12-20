# Switchboard — setup guide

Single-binary, stdlib-only, OpenAI-compatible proxy (project Switchboard,
binary/service `switchboard`). Discovers local `*/v1/models`
endpoints, merges them into one catalog, routes each request by the `model` field
in the JSON body, and streams responses through untouched.

- Target: Alpine Linux, 1 GB RAM, OpenRC.
- Binary RSS: ~23 MB. Image: 16.2 MB.
- No config file. Flags + one env var.

---

## 1. What it does

```
client ──bearer──▶ switchboard :8080 ──▶ routed upstream
                        │                 ├─ local:1234    (LM Studio)
                        │                 ├─ local:18900   (OFM free models)
                        │                 ├─ local:51200   (tuxevil-rotator: Antigravity / Codex)
                        │                 └─ local:8788    (zen-proxy: free models)
                        └─ /v1/models merged from all
```

- Scans local listeners every 5 min for `/v1/models`.
- Merges catalogs; first upstream (lowest port) wins on duplicate model names.
- **Forwards catalog entries verbatim.** Only `id`, `object` and `owned_by` are
  rewritten; every other upstream field survives — `context_length`,
  `max_output_tokens`, `limit`, `modalities`, `capabilities`, `metadata`,
  `supports_images`, `supports_reasoning`, `meta`. Clients need these to size
  context windows and decide image support. Flattening them made every model
  look like a bare text endpoint with an unknown context length.
- Routes POST bodies by `model`, forwards bytes exactly, streams SSE unbuffered.
- Keeps `stream: true` responses alive: headers are committed and an empty-delta
  keepalive chunk is sent every 10s after 15s of upstream silence, so an idle
  nginx (60s), Cloudflare (100s) or client-side stream watchdog never cuts a
  long reasoning pause. (`: ping` comment only on `/v1/responses`.)
- Serves `/v1/models` locally; proxies everything else under `/v1/*`.
- Everything outside `/v1/*` returns an identical 404.

## 2. Files

| Path | Purpose |
|---|---|
| `/usr/local/bin/switchboard` | static binary (in image) |
| `/opt/switchboard/data/state.json` | API tokens, devices, providers, aliases, audit (0600) |
| `/var/log/switchboard/` | rotating logs, 100 MB cap, 3 backups |
| `/etc/init.d/switchboard` | OpenRC service |

## 3. Build (on a dev machine, not the 1 GB host)

```sh
cd /path/to/switchboard
podman build -t switchboard .
podman save localhost/switchboard:latest | gzip -1 > switchboard.tar.gz
scp switchboard.tar.gz root@host:/tmp/
```

`Containerfile`:

```dockerfile
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/switchboard/ ./cmd/switchboard/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/switchboard ./cmd/switchboard

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata
COPY --from=build /out/switchboard /usr/local/bin/switchboard
WORKDIR /app
EXPOSE 8080
ENTRYPOINT ["switchboard"]
CMD ["-listen", "0.0.0.0:8080"]
```

`ca-certificates` is required: the zen free-model list is fetched over HTTPS.
Without it zen fails closed and indexes 0 models.

## 4. Install on Alpine

```sh
apk add podman                       # v3.24 community, podman 5.8.9
# make sure the community repo is enabled in /etc/apk/repositories

podman load -i /tmp/switchboard.tar.gz
```

## 5. Client tokens

There is no token file. Client credentials are API tokens created in the
dashboard (`/dash` → Tokens): named, optionally expiring, revocable, with
requests / last-used tracking. They are stored as SHA-256 hashes in
`/app/data/state.json`; the plaintext is shown once.

- `-token-file <path>` still exists for file-based deployments. If the path is
  empty (default) or unreadable, the proxy runs on dashboard tokens only and
  logs it.
- When you switch a file-based deployment to dashboard tokens, the record
  mirrored from the old file is demoted to a normal token named `legacy`, so
  existing clients keep working and you can see/revoke them.
- `POST /token` (with `PROXY_SECRET`) returns the file token when one is
  configured; without a file it **mints a store token** and returns
  `{"token", "id", "expires_at"}`. Minted tokens expire after `-token-ttl`
  (default `720h` = 30 days) and are visible in the dashboard, where the expiry
  can be changed or cleared.

## 6. Run

```sh
podman run -d --name switchboard \
  --network=host \
  --memory=128m \
  -e PROXY_SECRET=password123 \
  -v /opt/switchboard/data:/app/data \
  -v /var/log/switchboard:/var/log/switchboard \
  switchboard
```

- `--network=host` is mandatory. Discovery parses `/proc/net/tcp`; in a private
  netns that file only lists the container's own ports.
- No SELinux on Alpine — no `:Z`.
- `PROXY_SECRET` enables `/token` and auth. Empty/unset = no auth at all.

## 7. OpenRC service

`/etc/init.d/switchboard`:

```sh
#!/sbin/openrc-run

name="switchboard"
description="OpenAI-compatible LLM proxy"

command="/usr/bin/podman"
command_args="run --rm --name ${RC_SVCNAME} --network=host --memory=128m -e PROXY_SECRET=password123 -v /etc/switchboard/data:/app/data -v /var/log/switchboard:/var/log/switchboard switchboard"
command_background=true
pidfile="/run/${RC_SVCNAME}.pid"
output_log="/var/log/switchboard/container.log"
error_log="/var/log/switchboard/container.log"

depend() {
    need net
    after firewall
}

start_pre() {
    checkpath --directory --mode 0750 /var/log/switchboard
    podman rm -f "${RC_SVCNAME}" >/dev/null 2>&1
}
```

```sh
chmod +x /etc/init.d/switchboard
rc-update add switchboard default
rc-service switchboard start
```

Foreground `podman run` + `--rm` so OpenRC supervises the real PID. Do not add `-d`.

## 7B. OpenRC service as a rootless user

Use this when the container must not run as root. Rootful is simpler; this path
has more moving parts because rootless podman needs a home directory, a runtime
dir, subuid ranges, and its own image storage.

### One-time host setup

```sh
apk add shadow-subids                 # provides newuidmap/newgidmap
adduser -D -s /bin/sh switchboard        # creates /home/switchboard, needed for storage
echo 'switchboard:100000:65536' >> /etc/subuid
echo 'switchboard:100000:65536' >> /etc/subgid
```

```sh
install -d -m 0750 -o switchboard -g switchboard /var/log/switchboard
install -d -m 0700 -o switchboard -g switchboard /run/switchboard
install -d -m 0700 -o switchboard -g switchboard /etc/switchboard/data

printf 'PROXY_SECRET=password123\n' > /etc/switchboard/env
chown switchboard:switchboard /etc/switchboard/env
chmod 600 /etc/switchboard/env
```

Load the image into the **service user's** storage (root's storage is invisible
to it):

```sh
su -s /bin/sh switchboard -c 'podman load -i /tmp/switchboard.tar.gz'
su -s /bin/sh switchboard -c 'podman images'
```

Smoke test before wiring the service:

```sh
su -s /bin/sh switchboard -c 'XDG_RUNTIME_DIR=/run/switchboard podman run --rm \
  --name switchboard-test --network=host --memory=128m \
  -e PROXY_SECRET=password123 \
  -v /etc/switchboard/data:/app/data \
  -v /var/log/switchboard:/var/log/switchboard \
  switchboard -listen 0.0.0.0:8090'
```

If it fails with a cgroup error, add `--cgroup-manager=cgroupfs --cgroups=disabled`.
There is no systemd session to delegate a cgroup subtree, so this is expected on
OpenRC.

### `/etc/init.d/switchboard`

```sh
#!/sbin/openrc-run

name="switchboard"
description="OpenAI-compatible LLM proxy"

supervisor="supervise-daemon"
command="/usr/bin/podman"
command_args="run --rm --replace --name ${RC_SVCNAME} --network=host --memory=128m --env-file /etc/switchboard/env -v /etc/switchboard/data:/app/data -v /var/log/switchboard:/var/log/switchboard switchboard:latest"
command_user="switchboard:switchboard"
directory="/home/switchboard"
respawn_delay=5
respawn_max=0
output_log="/var/log/switchboard/container.log"
error_log="/var/log/switchboard/container.log"

export HOME="/home/switchboard"
export XDG_RUNTIME_DIR="/run/switchboard"

depend() {
    need net
    after firewall
}

start_pre() {
    mkdir -p /run/switchboard /var/log/switchboard
    chown switchboard:switchboard /run/switchboard /var/log/switchboard
    chmod 0700 /run/switchboard
    chmod 0750 /var/log/switchboard

}
```

```sh
chmod +x /etc/init.d/switchboard
rc-update add switchboard default
rc-service switchboard start
```

Notes:
- `supervisor="supervise-daemon"` is required for `command_user`. With plain
  `start-stop-daemon` + `command_background`, the privilege drop and pidfile
  handling are unreliable.
- Top-level `export` (not inside `start_pre`) — the supervisor forks the command
  from the script environment, so exports must be set before it starts.
- `XDG_RUNTIME_DIR` must exist and be owned by the user before podman starts;
  there is no logind on Alpine to create `/run/user/1000` automatically.
- `--replace` keeps restarts clean when supervise-daemon cycles the process.
- Logs land in `/var/log/switchboard` on the host (bind mount), owned by the service
  user, so `tail -f` needs no `podman exec`.

## 8. Verify

```sh
tail -f /var/log/switchboard/container.log
# discovered local:1234 addr=127.0.0.1:1234 models=6
# discovered zen:8788 addr=127.0.0.1:8788 models=9 free=9 total=86
# index: 46 models from 3 upstreams

T=<token created in the dashboard>
curl -s -H "Authorization: Bearer $T" localhost:8080/v1/models | jq '.data|length'
curl -s -X POST -H "Authorization: Bearer $T" localhost:8080/refresh | jq
curl -s -X POST -H "Authorization: Bearer $T" localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"<id from catalog>","messages":[{"role":"user","content":"hi"}],"stream":true}'
```

## 9. Client config

Point any OpenAI SDK at it:

```python
from openai import OpenAI
c = OpenAI(base_url="http://host:8080/v1", api_key="<token created in the dashboard>")
c.chat.completions.create(model="...", messages=[...])
```

The `model` string in the body selects the upstream. `/v1/models` lists the merged
catalog with `owned_by` set to the upstream that serves each model.

## 10. Auth model

| Action | Requirement |
|---|---|
| `POST /v1/*` | `Authorization: Bearer <token>` |
| `GET /v1/models` | bearer |
| `POST /refresh` | bearer |
| `POST /token` | multipart field **named** `PROXY_SECRET` with value `password`, or a header with that name and value `password` |

The client token is stripped before forwarding. Per-upstream credentials are
injected with `-upstream 'http://127.0.0.1:9993|sk-real-key'`.

Wrong secret → byte-identical 404. No hint the endpoint exists.

## 11. Flags

| Flag | Default | Notes |
|---|---|---|
| `-listen` | `0.0.0.0:8080` | |
| `-upstream` | — | repeatable, `url` or `url\|apikey`; takes priority over discovery |
| `-secret` | — | prefer `PROXY_SECRET` env |
| `-token-file` | — | optional file token; empty = dashboard-issued tokens only |
| `-token-ttl` | `720h` | expiry for tokens minted by `POST /token`, `0` = never |
| `-rotate-token` | false | needs a writable token file |
| `-discover` | true | |
| `-discover-interval` | `5m` | `0` = startup only |
| `-probe-timeout` | `5s` | per upstream port scan; a transient local stall used to drop an upstream's whole catalog for 5 min |
| `-upstream-timeout` | `12s` | catalog fetch for configured upstreams; a keyed gateway may mint a token before answering `/v1/models` |
| `-model-probe-timeout` | `45s` | per functional model check |
| `-model-probe-interval` | `6h` | scheduled model checks, `0` = manual only |
| `-model-probe-retry-interval` | `15m` | retry for failed or auto-hidden models, `0` = no retries |
| `-failover` | `true` | heuristic failover across candidates before committing a response; the dashboard Routing policy overrides once saved |
| `-failover-max-attempts` | `0` | max candidates tried per request, `0` = every option |
| `-failover-first-token-timeout` | `60s` | per-attempt budget for headers + first meaningful token, `0` = no limit |
| `-zen-models-url` | upstream GitHub raw URL | free-model allowlist |
| `-zen-ttl` | `10m` | |
| `-zen-upstream` | — | repeatable, `host:port` or URL; forces that upstream to zen and restricts it to the free list |
| `-peek-limit` | `2<<20` | body cap for model peek; at most 8 bodies are buffered at once; `0` disables |
| `-unknown-model` | `404` | or `default` = priority-1 upstream |
| `-aa-key` | — | Artificial Analysis API key; prefer `AA_API_KEY` env |
| `-aa-cache` | `/app/data/aa-cache.json` | dataset cache (mounted, survives restarts) |
| `-aa-ttl` | `24h` | dataset lifetime before a refetch |
| `-aa-budget` | `24` | hard cap on AA requests per 24h, `0` = unlimited |
| `-aa-alias` | — | repeatable `model-id=aa-slug` mapping for names the matcher cannot join |
| `-log-dir` | `/var/log/switchboard` | empty = stderr only |
| `-log-file` | `proxy.log` | |
| `-log-max-size` | `100` | MB, then rotate |
| `-log-max-backups` | `3` | newest kept |

`PROXY_UPSTREAMS` (env, not a flag) carries extra `url` or `url|key` specs,
whitespace-separated, exactly like repeated `-upstream`. It exists for upstream
keys that must not appear in `command_args`, which OpenRC evaluates (a `|` there
is a shell pipe). `AA_API_KEY` and `PROXY_AA_ALIASES` (whitespace-separated
`model-id=aa-slug` pairs) are read from the same env file.

## 12. Troubleshooting

| Symptom | Cause |
|---|---|
| `index: 0 models from 0 upstreams` | Container not using `--network=host` |
| `probe :PORT skipped: auth_required` | Upstream needs a key; add `-upstream url\|key` |
| zen shows `models=0` | Free list unreachable and no `.zen-models.json` cache (fail-closed) |
| zen upstream not tagged `zen:` | It doesn't advertise the `models[].description` marker; pin it with `-zen-upstream host:port` (fail-closed) |
| `token file ... unavailable` | no file token configured; create tokens in the dashboard |
| `Error: statfs ...: no such file` | Token file missing on host before `podman run` |
| 502 `upstream_unavailable` | Upstream died after discovery; wait for next scan or `POST /refresh` |
| 503 `upstream_failed` / `auto_route_failed` | Every candidate failed; the error names what was tried — see the Routing page's recent failovers and cooldowns |
| 504 / `ECONNRESET` mid-stream | A middlebox idled the stream; the proxy now pings every 10s, check nginx `proxy_read_timeout` |
| 404 for every model | Auth token mismatch, or model not in current snapshot |
| 508 `loop` | A proxy is chained to itself; run only one instance |

## 13. Security notes

- The proxy refuses to start without `PROXY_SECRET`/`-secret` unless
  `-allow-anonymous` is passed: an unset env file must not silently open the
  proxy on `0.0.0.0:8080`.
- Dashboard mutations are same-origin only: `Sec-Fetch-Site` must be
  `same-origin`/`none`, a present `Origin` must match the request host, and a
  request body must be `application/json`. Log-out clears the remembered-browser
  cookie as well as the session, so the next person needs password + approval.
- `clientIP` trusts `X-Real-IP`/`X-Forwarded-For` only when the peer is loopback
  (nginx on this host); elsewhere `RemoteAddr` is used, so the login rate limit
  cannot be dodged by rotating headers.
- Rotating the token file retires every previous bootstrap record (revoked), so
  an old leaked file token can never stay valid.
- `-peek-limit` defaults to 2 MiB and at most 8 request bodies are buffered at
  once; beyond that a request is proxied unpeeked rather than queued in memory.


- Listen on `0.0.0.0` only if the network is trusted, or bind `127.0.0.1`.
- Token is 256 bits from `crypto/rand`, compared with constant time.
- Authorization headers are never logged.
- `/token` failure path costs a fixed 40 ms and reveals nothing.
- Logs hold model names, paths, status codes — no payloads, no keys.

## 13b. Known limits (accepted)

A full review of every flow and endpoint in November 2026 produced these open,
deliberately accepted limits. They are bounded risks for a single-operator
deployment, not silent gaps:

- **No per-token stream concurrency cap.** `WriteTimeout` is 0 so SSE is never
  cut; a client that opens streams and reads nothing keeps its goroutine and
  upstream connection until the upstream ends. Mitigated by "one operator, one
  client" in practice; a shared deployment needs a per-token cap.
- **`/refresh` and `/v1/rankings/refresh` accept any valid bearer token.** They
  are used by `llmstack-update`; the AA budget and single-flight guards bound the
  damage, but a client token can force a discovery pass.
- **Body peek is bounded, not universal.** Bodies over `-peek-limit`, non-JSON
  content types, or more than 8 concurrent buffers are proxied unpeeked, so
  hidden-model enforcement, `auto:<category>` resolution, and heuristic
  failover are best-effort there (the proxy cannot replay a body it did not see).
- **State flush is periodic (15s).** There is no shutdown flush, so a container
  killed mid-window can lose the last few seconds of tokens/devices; a failed
  write now retries instead of dropping the batch.
- **`DISCORD_ALLOWED_USERS` unset is fail-open** with a startup warning: anyone
  in the 2FA channel can approve. Set it to the operator's id for a hard second
  factor.
- **`/llm/dash` auth uses nginx `proxy_cookie_path /dash /llm/dash`.** Another
  mount prefix must rewrite the cookie path too.

## 14. Zen upstream (free models)

OpenCode's free tier is gated: the gateway answers `403 FreeTierError` unless the
request looks like a real OpenCode session. The gate requires the header pair
`x-opencode-session` + `x-opencode-session-id` (same value, id shaped like
`ses_` + 12 hex + base62), a `User-Agent` of `opencode/<version>`, and the base
`https://opencode.ai/inference/v1`. The retired `/zen/v1` path is rejected.

So a plain catalog proxy in front of Zen is not enough — it must also mint that
session identity. `12errh/zen-proxy` does this:

```sh
# host: bun >= 1.2 (node only with a BYOK key), no dependencies
tar -xf https://codeload.github.com/12errh/zen-proxy/tar.gz/refs/heads/main
HOST=127.0.0.1 PORT=8788 ZEN_PROXY_CONFIG=/data/zen-proxy.json bun zen-proxy.mjs
```

Bun is not optional. The free-tier gate fingerprints the TLS/HTTP stack: the
exact bytes that stream `200` under Bun get `429 FreeUsageLimitError` from
Node's `fetch`, same second, same session, identical headers and body. Under
Node the app still boots and its `/v1/models` and `/health` answer, but every
chat call is gated — which looks like "the endpoint is broken".

It serves only free models from its own `models.json`, so `/v1/models` returns
the free subset directly.

Container layout (see `deploy/zen-node/`):

| Item | Value |
|---|---|
| Image | `FROM oven/bun:1-alpine`, `apk add ca-certificates curl tzdata`, tarball fetched at build time |
| Entrypoint | `bun /app/zen-proxy.mjs` |
| Env | `HOST=127.0.0.1 PORT=8788 ZEN_PROXY_CONFIG=/data/zen-proxy.json` |
| Volume | `/opt/zen-proxy/data:/data` (config + pinned model list) |
| Log | `/var/log/zen-proxy/container.log` |

Wire it into this proxy explicitly, so classification never depends on a
description string:

```sh
proxy -zen-upstream http://127.0.0.1:8788
```

`/health` returns `{"ok":true,...}`; `POST /api/sync` re-runs model discovery.

## 15. Reference deployment

The reference deployment runs the stack on one Alpine host — rootless podman
(`vfs` storage, `crun` 1.30.1 pinned — see the podman quirks in
`AGENTS.md` §11), OpenRC — with an optional second edge host running
nginx + TLS that proxies `/llm/` directly to the stack's private listener.
There is no host-to-host SSH; deployments are admin-mediated. With a
default-deny firewall, carry exactly one rule for the hop:

```sh
ufw allow from <edge-ip> to any port 8080 proto tcp   # on the stack host
```

| App | User | Path | Port | Unit | Log |
|---|---|---|---|---|---|
| switchboard | `podman` | `/opt/switchboard` | `<private-ip>:8080` | `switchboard` | `/var/log/switchboard/container.log` |
| gpt-load (DEPRECATED 2026-12-21, stopped) | `podman` | `/opt/gpt-load` | `127.0.0.1:18902` (example) | `gpt-load` | `/var/log/gpt-load/container.log` |
| tuxevil-rotator | `podman` | `/opt/tuxevil-rotator` | `127.0.0.1:51200` (example) | `tuxevil-rotator` | `/var/log/tuxevil-rotator/container.log` |
| ofm (dsh-our-free-model) | service user | `/opt/ofm` | `127.0.0.1:18900` (example) | `ofm` | `/var/log/ofm/service.log` |
| zen-proxy | `podman` | `/opt/zen-proxy` | `127.0.0.1:8788` (example) | `zen-proxy` | `/var/log/zen-proxy/container.log` |

Rules:

- Provider ports stay loopback; 8080 binds the private interface only.
  Public access is the edge nginx; the stack firewall allows 8080 only from
  the edge host.
- Secrets live in `/opt/<app>/env` (0600) — never in `/etc`.
- Rebuild images as the `podman` user: `su -s /bin/sh podman -c 'export
  HOME=/home/podman XDG_RUNTIME_DIR=/tmp/podman-rt; podman build ...'`
  (on hosts where building works at all — see the quirks in `AGENTS.md` §11).

## 15B. gpt-load (multi-provider credential pools) — DEPRECATED

> **Deprecated 2026-12-21.** gpt-load was removed from the stack: the
> service is stopped and deleted from the boot runlevel, and the switchboard
> upstream line no longer includes it. Its data (`/opt/gpt-load`) is kept for
> rollback. The tuxevil-rotator (§15 table) now serves the migrated
> Antigravity and Codex accounts. The notes below describe the old setup and
> the rollback path.

`gpt-load` is an external multi-credential gateway (image pinned in its
unit). Create groups for the pools you need (e.g. Codex, Antigravity, Gemini
AI Studio keys) and add accounts/keys in its UI; switchboard consumes them
through one AccessKey.

Migration note: the Antigravity and Codex subscription accounts were
migrated to **tuxevil-rotator** (`127.0.0.1:51200`, `/opt/tuxevil-rotator`,
unit `deploy/stack/tuxevil-rotator.openrc`; install
`deploy/stack/tuxevil-rotator.env.example` as `/opt/tuxevil-rotator/env` (0600
podman) before first activating the unit) by decrypting gpt-load's
credential store (PBKDF2 + HMAC domain key + AES-256-GCM, hex) and importing
refresh tokens into the rotator. `ofm-sync-upstream` now emits only the
rotator upstream (the gpt-load line was dropped on 2026-12-21). gpt-load had
stayed wired for Codex luna/sol dispatch and its Gemini API-key group; its
Antigravity pool was dead (TOS suspensions) and sank via failed evidence. To
revert gpt-load: re-enable its unit (`rc-update add gpt-load default &&
rc-service gpt-load start`) and restore the gpt-load block in
`ofm-sync-upstream` (the host keeps the pre-removal copy at
`/usr/local/sbin/ofm-sync-upstream.bak-20261221`), then re-run the sync.
Rotator runs file-mode (no Postgres): virtual keys are unenforced, so the
port must stay loopback-only.

Access: the UI is loopback-only — `ssh -L 18902:127.0.0.1:18902 <stack-host>`,
login key from `/opt/gpt-load/env` (`AUTH_KEY`). Switchboard used an
AccessKey stored at `/opt/gpt-load/access-key` (0600); the sync script no
longer reads it.

Notes:

- The management API needs `Authorization: Bearer <AUTH_KEY>` plus an
  `Idempotency-Key` UUID v4 for mutations.
- Do not put `allowed_cidrs` on AccessKeys used over loopback: the host-side
  peer appears as the host's private IP, not `127.0.0.1`.
- Back up `data/gpt-load.db` **with** `data/encryption.key`; the key decrypts
  every stored credential.
- Image updates are manual: pull the new tag, edit `IMAGE` in
  `/etc/init.d/gpt-load`, `rc-service gpt-load restart`.
- The old AccessKey rollback no longer applies: removing
  `/opt/gpt-load/access-key` and re-running `ofm-sync-upstream --restart`
  changes nothing since 2026-12-21 (the upstream line is OFM +
  tuxevil-rotator + zen-proxy).

## 15C. OFM standalone gateway (dsh-our-free-model)

`Ebony-Vinyl/dsh-our-free-model` ships a standalone mode that exposes an
OpenAI-compatible API without DSH. We run it as `dmons` from a git checkout and
feed it to switchboard as an explicit upstream, so its free models join the same
catalog instead of opening a second public surface.

| Item | Value |
|---|---|
| Repo checkout | `/opt/ofm/repo` (shallow clone, `main`) |
| Data dir | `/opt/ofm/data` (own `settings.json`, credentials, stats) |
| API | `http://127.0.0.1:18900` — `/v1/models`, `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/health` |
| Auth | bearer `forwardKey` from `/opt/ofm/data/settings.json` |
| Management | `/` + `/api/management/*`, **loopback only** (reach it over an SSH tunnel) |
| LAN relay | not enabled; switchboard dials loopback |

Rules:

- **The API key is pre-seeded**, not generated on first boot: `install.sh` writes
  `settings.json` with a stable `ofm-<base64url>` key, and the service preserves
  an existing `forwardKey`. That keeps the upstream spec
  constant across restarts and updates.
- **`ofm.key` is the mirror** of that key at `/opt/ofm/ofm.key` (0600, `dmons`);
  `/usr/local/sbin/ofm-sync-upstream` keeps switchboard's env file in sync with it.
- **The upstream spec lives in `/opt/switchboard/env`, not `command_args`:**
  `PROXY_UPSTREAMS=http://127.0.0.1:18900|<key>`. OpenRC evaluates
  `command_args`, so a `|` there becomes a shell pipe and the key is silently
  dropped (the podman command line shows `-upstream http://127.0.0.1:18900`
  with no key). The proxy reads `PROXY_UPSTREAMS` as extra `url|key` specs; an
  env file value is parsed literally, so no escaping is needed.
- Nothing new is exposed: the gateway binds loopback, so there is no firewall
  change and no new public port.
- Repo size is ~150 MB and the standalone artifact is not published on npm —
  running from the checkout is the supported form.
- Upstreams are OpenCode's key-free gateway (`opencode.ai/inference/v1`, bearer
  `public`) and Kilo's public gateway; account channels need logins and are not
  configured here.
- **OpenCode's free lane needs Bun.** Under Node it answers
  `429 Free usage limit reached`; the lane fingerprints the transport, the same
  way zen-proxy does. Alpine has no `bun` package, so `install.sh` drops a pinned
  `bun-linux-x64-musl` binary at `/opt/ofm/bin/bun` and the unit sets
  `OUR_FREE_MODEL_BUN`. Kilo's lane works without it. The upstream free quota
  can still return 429 for every client (zen-proxy included) when exhausted.
- `update-ofm` shallow-fetches `main`, reinstalls dependencies, restarts, then
  checks `/health` and an authenticated `/v1/models`; failure rolls the checkout
  back to the previous commit and re-runs `npm ci`.

## 15D. Rankings (Artificial Analysis)

`GET /v1/rankings` joins the proxy's own merged catalog against the Artificial
Analysis data API and publishes ranked leaderboards, so "which model behind this
proxy is best at X" is a query instead of a guess.

| Endpoint | Auth | Result |
|---|---|---|
| `GET /v1/rankings` | bearer | all boards, 10 entries each |
| `GET /v1/rankings?category=coding&limit=5` | bearer | one board, custom depth |
| `GET /v1/rankings?format=markdown` | bearer | same payload as tables |
| `GET /v1/rankings?debug=1` | bearer | adds `unmatched_models` |
| `GET /v1/rankings?include_auto=1` | bearer | adds the computed `auto-*` boards |
| `GET /v1/rankings?min_score=45` | bearer | drops entries below the cutoff, re-ranks |
| `GET /v1/rankings/scores?model=<id>` | bearer | one model's score + rank per board |
| `POST /v1/rankings/refresh` | bearer | force a refetch (costs 4 requests) |

Boards: `intelligence`, `coding`, `agentic`, `finance`, `strategy`, `legal`,
`healthcare`, `engineering`, `economics`, plus derived `value` (Intelligence per
USD of cost per index task), `speed` (median output tok/s), `latency` (median
time to first answer token) and `cheapest` (3:1 blended USD/Mtok). Every
per-benchmark score that is available (FrontierCode 2.0, Terminal-Bench 4.0,
Terminal-Bench-Science, AutomationBench-AA, ITBench-AA, GPQA Diamond, HLE
Diamond, LiveCodeBench, ...) becomes its own board automatically, coding and
agentic benchmarks first.

`coding` and `agentic` are computed from those per-benchmark scores using AA's
own v5 weights, rescaled to a 0-100 capability index:

- coding = FrontierCode 2.0 (60%) + Terminal-Bench 4.0 (40%)
- agentic = AutomationBench-AA (40%) + Terminal-Bench-Science (40%) +
  ITBench-AA (20%)

### Auto routes

Any higher-is-better board can route itself. The Routing page lists enabled
routes on top (switch, minimum score, resolved target), keeps paused routes in a
strip below, and offers a picker to add any other board. The AA boards live on
the same page behind the small **View AA rankings** button (opened lazily;
old `#rankings` links land there with boards open). Enabling a route makes
the proxy serve the virtual model id `auto:<category>`, resolved at request time
to the best served model whose score on that board clears the bar. Inference
then walks the whole candidate list — models above the bar first, then scored
models below it, then served models AA has not scored — and only fails when
every served model has failed. A fallback is flagged in the route API and the
dashboard instead of hiding as a score-shaped 503. The seven
computed capability boards keep short ids (`coding`, `agentic`, `reasoning`,
`knowledge`, `science`, `tools`, `vision`); every other board uses its own key
(`intelligence`, `finance`, `legal`, `frontiercode-2-0`, `speed`, `value`, …).
The cutoff is in the board's units (index/score are 0-100); lower-is-better
boards (latency, cheapest) are not routable, because a "minimum" would invert
them.

| Endpoint | Auth | Result |
|---|---|---|
| `GET /v1/rankings/route?category=coding` | bearer | enabled flag, min score and the model it resolves to |
| `GET /v1/models` | bearer | enabled routes listed as `auto:coding`, `auto:agentic`, … |
| `GET /dash/api/autoroutes` | cookie | `routes` = configured routes (enabled first, paused after) with their target; `available` = every routable board with label/unit/group |
| `PUT /dash/api/autoroutes` | cookie | `{"category":"coding","enabled":true,"min_score":35}` → one updated row; `category` is any higher-is-better board (`coding`, `agentic`, `intelligence`, `finance`, `frontiercode-2-0`, `speed`, …) |
| `DELETE /dash/api/autoroutes/<category>` | cookie | forget a configured route |

An inference request with `"model":"auto:coding"` is rewritten to a real model
and proxied through the shared heuristic attempt engine (`routing.go`). The
same engine serves explicit model ids: a known model fails over across every
provider serving that id (same model only — never a substitute model), while
auto routes walk (model, provider) candidates in tiers — above the cutoff,
then scored below it, then unscored served models. Within a tier, auto-route
models order smart-first: cooled-down last, recently-failed evidence sunk,
then AA score descending, smoothed success rate, EWMA latency, and provider
(merge) order — an unproven smart model beats a proven mediocre one, and
failover absorbs attempts that turn out dead. (Explicit same-model requests
keep health-first provider ordering; score is identical there.) Every
candidate's row on the Routing page shows that reasoning.

Failover happens only before the response is committed to the client:
transport errors, recordable non-2xx answers, empty streams, and streams with
no meaningful token inside `-failover-first-token-timeout` abandon the
candidate and try the next. Once a meaningful token has been sent (or a
non-stream body fully buffered), the answer is committed and a mid-stream
break is recorded for the next request instead. Client-shaped `400`/`422`
answers about the caller's body are returned verbatim at once and recorded
nowhere; model-specific refusals (unknown model, plan gate, unsupported) fail
over and cool the candidate down. Cooldowns classify by cause: quota honours
`Retry-After` (capped at 24h, else 30s doubling to 15m), auth 5m doubling to
30m, model-gone 15m doubling to 1h, transient/timeout 10s doubling to 5m.
Cooled candidates are deprioritised, never excluded: when every option is
cooled the request still tries them. The request fails only when every
candidate has failed (a 503 naming what was tried), the caller disconnects, or
the operator disabled failover / capped attempts on the Routing page. There is
no speculative parallel hedging — candidates are tried in order, so a request
never spends quota twice.

Limits, all deliberate: only higher-is-better boards can be routed; a disabled
route is invisible and unresolvable; explicit requests never substitute a
different model id; failover needs a peeked JSON body (see §13b); per-candidate
health is learned in memory this run and re-seeded from probe records after a
restart, while the saved Routing policy (`state.json` `routing`) persists.

Resolved targets are not cached: a request re-reads the board, probe state,
and learned health, so a new AA fetch, a newly hidden model, a fresh failure,
or a policy save takes effect on the next call.

| Endpoint | Auth | Result |
|---|---|---|
| `GET /dash/api/routing` | cookie | effective policy + source, failover counters, per-route candidate order, same-id duplicate providers, every candidate's health (state, latency, success rate, cooldown, last-30 outcome strip), recent failover events |
| `PUT /dash/api/routing` | cookie | `{"enabled":true,"max_attempts":0,"first_token_timeout_ms":60000}` → saved policy (dashboard values override the flags from then on) |

### Computed boards (`auto-*`)

AA stopped publishing several headline indices, and one benchmark alone is a
noisy signal. The ranker therefore derives seven composites from whatever
per-benchmark scores the website scrape provides, each weighted toward the
benchmarks that define the capability:

| Board | Composition |
|---|---|
| `auto-coding` | FrontierCode 2.0 (50%), Terminal-Bench 4.0 (30%), LiveCodeBench (20%) |
| `auto-agentic` | AutomationBench-AA (40%), Terminal-Bench-Science (30%), ITBench-AA (30%) |
| `auto-reasoning` | GPQA Diamond (40%), HLE Diamond (35%), CritPt v2 hard (25%) |
| `auto-knowledge` | AA-Omniscience accuracy (50%), HLE (30%), non-hallucination (20%) |
| `auto-science` | Terminal-Bench-Science (40%), CritPt v2 hard (35%), SciCode (25%) |
| `auto-tools` | ITBench-AA (50%), tau2-bench (30%), IFBench (20%) |
| `auto-vision` | MMMU-Pro (60%), VIALS-AA (40%) |

Weights renormalise over the benchmarks a model actually has, and a model with
none of them simply stays off that board. They are **off by default** — the API
only returns them with `include_auto=1` and the dashboard has a *Computed
boards* switch — so a derived score is never mistaken for an official AA index.
The same page offers a **min score** cutoff that drops entries below it and
re-ranks what is left.

### Quota discipline

The free AA key allows 100 requests per 24h and the whole dataset is 4 pages.
So: fetched at most once per `-aa-ttl` (24h), persisted to
`/app/data/aa-cache.json` (host `/opt/switchboard/data`) so restarts do not re-spend
quota, and capped by `-aa-budget` (24). A failed fetch serves the stale cache and
adds a `warnings` entry; the budget counter is persisted with the dataset.

### Two sources, one dataset

The free API tier does not publish the per-benchmark scores (and after AA v5 it
returns `artificial_analysis_coding_index` / `artificial_analysis_agentic_index`
as null for every model). The public leaderboard page does, in its React Server
Component payload, so the ranker reads both:

| Source | Cost | Refresh | Provides |
|---|---|---|---|
| `/api/v2/language/models/free` (x-api-key) | 4 of the 100/24h requests | `-aa-ttl`, 24h | catalog, intelligence/finance/strategy/legal/healthcare/engineering/economics, pricing, speed |
| `https://artificialanalysis.ai/leaderboards/models` (no key) | free | `-aa-ttl`, 24h, independent | 380+ models with FrontierCode, Terminal-Bench, GPQA, HLE, LiveCodeBench, AA-Briefcase, MMLU-Pro, ... |

The scrape is persisted next to the API cache (`scraped` block in
`aa-cache.json`) and only re-read every TTL, so the site sees one request per
day. A failed scrape keeps the previous scores; a failed API fetch keeps the
previous dataset. Fractional scores are scaled to 0-100 index points, Elo values
pass through unchanged.

Checked against the live endpoints on 2026-11-07:

- Free API payload: 726 models, 4 pages; `tier: free`, `intelligence_index_version: 5`.
- `artificial_analysis_coding_index` and `artificial_analysis_agentic_index` are
  **null for every model** in the API — AA v5 dropped both headline indices.
- GPQA Diamond is not in the API v2 evaluation set (the website still reports
  it), so `?category=gpqa` returns a 400 pointing at `gpqa-diamond` boards that
  the scrape populates.
- `/api/v2/language/models`, `/language/models/{slug}` return
  `403 {"error":"Language models list requires a Pro subscription"}`.

A Pro key changes nothing in the code: its extra keys merge on top of the scrape.

### Model matching

The catalog id is normalised (lowercase, `-` for every separator, decimals kept
as `-`: `deepseek-v4.1-flash-free` -> `deepseek-v4-1-flash-free`), then resolved
in this order:

1. `-aa-alias` / `PROXY_AA_ALIASES` / dashboard alias — an operator override
   always wins.
2. Exact AA slug (`claude-sonnet-4-6`).
3. Shared model family: trailing variant and date tokens are stripped from both
   sides (`-reasoning`, `-thinking`, `-non-reasoning`, `-high/-medium/-low/-max/
   -xhigh/-adaptive`, `-1017`, `-featherlight` lane tokens), and the candidate
   must agree on the reasoning variant.

Variant agreement is a hard rule, not a tie-break: a reasoning catalog id
(`-thinking`, `-reasoning`, effort suffix) is never ranked with AA's
non-reasoning sibling, and vice versa. AA encodes the variant in the display
name, e.g. `Claude Opus 4.6 (Non-reasoning, High)` versus `Claude Opus 4.6 (Max)`,
so `claude-opus-4-6-thinking` resolves to `claude-opus-4-6-adaptive`, not to the
non-reasoning base. Contradicting candidates are dropped, and an id with no
compatible entry is reported under `?debug=1` — a wrong ranking is worse than a
missing one, so no fuzzy scoring is attempted.

### Deployment

```sh
# /opt/switchboard/env (0600, owned by podman)
AA_API_KEY=aa_xxxxxxxx
PROXY_AA_ALIASES=beam-free=reflection-beam reflection/beam-free=reflection-beam
```

The unit mounts `/opt/switchboard/data` at `/app/data` for the cache. Nothing else
changes: no new port, no firewall rule, no dashboard.

```sh
tok=<token created in the dashboard>
curl -s -H "Authorization: Bearer $tok" http://127.0.0.1:8080/v1/rankings?limit=3 | jq .
curl -s -H "Authorization: Bearer $tok" "http://127.0.0.1:8080/v1/rankings?category=engineering&format=markdown"
curl -s http://127.0.0.1:8080/healthz
```

## 15E. Management dashboard (`/dash`)

An authenticated web UI for the proxy itself: traffic per API token, token
creation/expiry/revocation, provider ordering and hiding, Artificial Analysis
alias editing, rankings, remembered browsers and an audit log. It is served by
the same binary at `/llm/dash/` (your TLS edge proxies it there; the old
`/dash/` URLs 301 there).

Design system for the UI: [DESIGN.md](DESIGN.md) (tokens + rules) with
[PRODUCT.md](PRODUCT.md); review captures live in `.impeccable/review/`.

### Auth flow

1. `POST /dash/api/login` with the master password (env `DASH_PASSWORD`).
   The password alone creates nothing: it creates a 5-minute pending login.
2. The Discord bot posts a prompt to the 2FA channel with **Approve**/**Deny**
   buttons and a short code, including the client IP, browser label and UA.
3. The dashboard polls `GET /dash/api/login?id=...`. Approval (an
   `INTERACTION_CREATE` over the bot gateway) mints:
   - a **device**: permanent browser credential, bound to a client-side
     fingerprint (SHA-256 over UA, language, platform, screen, timezone, DPR);
   - a 12h **session** cookie.
4. Later visits present the device cookie plus the same fingerprint and skip
   2FA. A stolen cookie without the fingerprint is rejected. Devices can be
   revoked from the UI or by deleting `state.json`.

Cookies are `HttpOnly`, `SameSite=Strict`, `Secure` behind TLS, scoped to
`/dash`. Login attempts are rate limited per IP (8 / 10 min, 3 pending).
Passwords and tokens are compared in constant time; API tokens are stored as
SHA-256 hashes.

### API tokens

The file-mounted bootstrap token is mirrored into the store as a protected
record while a token file is configured; with no file it is demoted to a normal
`legacy` token you can rename, revoke or delete. New tokens look like
`llmp_<40 hex>`, are shown once, can expire and can be revoked. Creation offers
presets (1 / 7 / 30 / 90 / 365 days, never, 30 days default), every token's
expiry can be changed later (0 days clears it), and the table shows an
`expired` badge once the date passes. Per token the UI shows requests, last
used and last IP.

### Providers

Every probed upstream can be hidden (dropped from `/v1/models` and routing) and
reordered (routing priority and catalog order). Preferences persist in
`state.json`; `POST /refresh` and the nightly update re-apply them.

Each provider also carries a **Checks** switch, on the Providers page and beside
the provider's name in the Models ledger (same preference, both write
`no_probe`). Turning it off excludes that provider's models from scheduled
functional probes (`-model-probe-interval` and
the retry cadence) and from the bulk **Probe all**; a manual per-model `Probe`
and the per-provider `Probe` button beside each provider still work regardless
of the switch, because the operator asking is not the scheduler guessing
(`POST /dash/api/probe` with `{"provider":"addr:port"}` checks that provider's
non-manually-hidden models now). Useful for a paid provider where
a 16-token "hi" costs real money, or one whose gateway rate-limits probes.
`PUT /dash/api/providers` takes `{"order":[],"hidden":[],"no_probe":["addr:port"]}`
(plus optional `"dashboard_ports":{"addr:port":8788}`). The Models page polls while
a sweep runs and repaints probe cells, the State column, stats, the Hide-failed
button and every Probe button's enabled state live as results land, with a full
repaint on completion — Probe-all results need no manual reload.

Each provider also carries a **Dashboard** button, with the dashboard-port
override behind a gear icon beside it (highlighted when an override is set;
the stats strip always shows the resolved port). The button opens the
provider's own web dashboard in an iframe, proxied through switchboard at
`/dash/provider-dash/<addr>/…` behind dashboard auth. There is no port
probing: the dashboard port defaults to the provider's API port (ofm,
zen-proxy and tuxevil-rotator all serve their UI there) and the gear field overrides
it (`dashboard_port` pref, `0` = auto). Sign-in inside the frame is
passthrough — the provider UI asks for its own credentials; switchboard forwards
the provider's `Authorization`/cookies (stripping only its own dash cookies,
re-scoping provider `Set-Cookie` paths onto the proxy prefix) and never
injects the upstream API key. Provider SPAs that hardcode `/assets/…` and
`/api/…` get those literals (and Vite's `"/" + dep` preload base) rewritten
to the proxy prefix, a history shim strips/re-adds the prefix for client
routers, frame blockers are stripped, and rewritten bodies are `no-store`
so stale rewrites can't pin in browser cache. Client-side SPA routing by
absolute pushState and websocket URLs can still break under the subpath; use
**Open in new tab** on the modal for a full-page proxied view when that happens.

Providers are named by their address and carry an **origin** word instead of a
prefix: `configured` (declared in `PROXY_UPSTREAMS`/`-upstream`, needed when the
gateway demands an API key the port scan cannot guess — that is why
`127.0.0.1:18900`/ofm shows up as configured even though discovery also sees
its port), `discovered` (found by the local port scan) and `zen free list` (a
zen gateway, restricted to the free-model list). Prefs are keyed by address, so
renaming never disturbs them.

### Models

The Models screen is one ruled table per provider: the model id, its AA slug and
where that slug came from (`auto`, `env`, `override`), a served/hidden state and
a visibility switch. Preferences are keyed by model id in `state.json`
(`models.<id>.hidden` and `models.<id>.reason`) so they survive discovery and
restarts. The reason is `manual` or `auto`; older state with `"auto": true`
loads as reason `auto`.

| Endpoint | Auth | Result |
|---|---|---|
| `GET /dash/api/models` | cookie | groups per provider, plus `total` and `hidden`; each model carries `hidden_reason` and `auto_hidden` |
| `PUT /dash/api/models` | cookie | `{"models":["id"],"hidden":true}` |

Hiding a model removes it from `/v1/models`, from routing (404) and from the
rankings boards; the row stays in the ledger, hollow-marked, until shown again.
Hiding is by model id, so a model present on two providers is hidden on both.
Hiding a provider still wins: its models are unserved regardless of their own
switch, and the row says `provider hidden`.

`PUT /dash/api/models` takes `{"models":["id"],"hidden":true,"auto":true}`. The
`auto` flag marks a hide the proxy may undo by itself — the dashboard's
**Hide failed (n)** action and a failing probe set it. The rules:

- A failed probe hides a model that is shown with reason `auto` (audited as
  `hid N model(s) after a failed check (auto)`).
- A model hidden with reason `auto` returns only after **two consecutive**
  passing checks (audited as `unhid N model(s) after two passing checks`). A
  model that keeps failing stays hidden.
- A manual hide (the row switch, or the API without `auto`) is sticky: probes
  never bring it back. Hiding an already auto-hidden model explicitly changes
  the reason to `manual`, so nothing can resurrect it behind your back.

The ledger says `hidden · auto` for the reversible case and `hidden` for the
manual one, so the two are never confused.

Quota answers are not failures. A `401/402/403/429`, or an error naming a quota,
rate limit or credit, means the provider account ran out — the model never had a
chance to answer — so those are retried aggressively and **never** auto-hide the
catalog. Models already hidden that way come back on the next sweep instead of
waiting for two passes.

### Model checks

A model can look healthy while its provider is broken: the upstream still lists
it and authentication still passes. The Models screen therefore carries a
**Probe** action per row and **Probe all** for the served catalog. A probe sends
one minimal chat completion (`{"messages":[{"role":"user","content":"hi"}],
"max_tokens":16}`) straight to the provider that serves the id, then records
`ok`/`failed`, latency, HTTP status and the provider's error text.

| Endpoint | Auth | Result |
|---|---|---|
| `POST /dash/api/probe` | cookie | `{"models":["id"]}`, empty list = every served model; returns 202 |
| `GET /dash/api/probes/live` | cookie | SSE stream of the running sweep: `sweep-start`, `probe` (model, ok, ms, status, error, done/total), `sweep-end`, 15 s pings; the dashboard shows it as the live probe feed |
| `/dash/provider-dash/<addr>/…` | cookie | reverse proxy to that provider's dashboard (see Providers); also served under the `/llm/dash/provider-dash/…` prefix for direct :8080 access |

Checks run in the background (4 at a time) and the ledger polls until the sweep
finishes. Results persist per model id in `state.json` (`probes`), including the
consecutive-OK `streak` and a `checks` counter, and render as `ok 1.2s, 4m ago`,
`failed 24m ago` or `never`. Hovering (or focusing) a probe cell shows the last
outcome with its check count, e.g. `HTTP 429: … · 7 checks`.

Real traffic counts as evidence too: every served inference request records its
outcome against the model — a 2xx keeps the streak, an error marks it failed —
so a model that starts failing between scheduled sweeps is deprioritised by the
auto routes immediately. Scheduled checks, manual probes and real requests all
increment the same `checks` counter.

The scheduler ticks every minute and probes the models that are due: a model
never checked is due at once, and otherwise its last check must be older than
its interval. Served models use `-model-probe-interval` (default `6h`); models
whose last check failed or that are auto-hidden use
`-model-probe-retry-interval` (default `15m`), so a failed model is retried and
can earn its two passes without operator action. `0` disables retries (failed
models fall back to the normal interval); `-model-probe-interval 0` disables
scheduled checks entirely. A manual sweep and a scheduled one never overlap. A
per-check timeout is set by `-model-probe-timeout` (default `45s`).

### Artificial Analysis aliases

`-aa-alias`/`PROXY_AA_ALIASES` stay supported, and the dashboard can add or
replace mappings at runtime (stored in `state.json`, store wins over env). The
alias screen lists matched models, unmatched models and all AA candidate slugs.
Every matched row carries an **Override** action, so an automatically detected
mapping can be corrected without deleting anything first; a stored override is
marked `override`, shows **Remove**, and the edit dialog offers **Clear override**
to fall back to automatic matching.

### Rankings boards

Each board row carries a **State** column sourced from the same learned
routing health as the Routing page (dot + word — `healthy`, `failed`,
`cooldown …`, `unknown` — plus EWMA latency; older payloads without health
show `—`). The **Hide disabled (n)** toggle in the Boards header filters out
`failed`/`cooldown` rows from the current board (count is of the board's
rows after any route cutoff; the button disables itself at zero). It affects
board rows only — paused auto-routes always stay listed in their strip. Board
entries expose the same fields on the API as `state`, `latency_ms` and
`cooldown_ms`.

### Discord bot

One bot does both jobs: audit logging to `DISCORD_LOG_CHANNEL` and login
approvals in `DISCORD_2FA_CHANNEL` (defaults to the log channel). It uses REST
for messages and a small RFC 6455 client (stdlib) for the gateway, because
button clicks only arrive as gateway interactions. `DISCORD_ALLOWED_USERS`
(comma-separated ids) restricts who may approve; empty means anyone in the
private channel.

| Env | Meaning |
|---|---|
| `DASH_PASSWORD` | master password, required to enable the dashboard |
| `DISCORD_BOT_TOKEN` | bot token |
| `DISCORD_LOG_CHANNEL` | audit channel id |
| `DISCORD_2FA_CHANNEL` | login prompt channel id (default: log channel) |
| `DISCORD_ALLOWED_USERS` | approver allowlist; unset means anyone in the 2FA channel may approve (the bot logs a warning at startup) |

### Persistent state

`/app/data/state.json` (host `/opt/switchboard/data`), mode 0600, written
atomically every 15s when dirty and on demand. The AA dataset cache lives beside
it. Both survive container replacement, which is why the unit mounts
`${APP_DIR}/data`.

### Endpoints

| Endpoint | Auth | Purpose |
|---|---|---|
| `GET /dash/` | public page | single-page app |
| `POST /dash/api/login` | password | start 2FA |
| `GET /dash/api/login?id=` | pending login | poll / finish |
| `GET /dash/api/session` | cookie | who am I |
| `POST /dash/api/logout` | cookie | end session |
| `GET /dash/api/overview` | cookie | services, traffic, cache, bot |
| `GET/PUT /dash/api/providers` | cookie | order + hidden |
| `GET/POST /dash/api/tokens`, `POST /dash/api/tokens/{id}/revoke\|expire`, `DELETE /dash/api/tokens/{id}` | cookie | token management |
| `GET/POST/DELETE /dash/api/aliases` | cookie | AA alias CRUD |
| `GET /dash/api/rankings` | cookie | same payload as `/v1/rankings` |
| `GET /dash/api/events`, `GET /dash/api/devices`, `DELETE /dash/api/devices/{id}` | cookie | audit + remembered browsers |
| `POST /dash/api/refresh` | cookie | `{"target":"catalog"\|"aa"}` |
| `GET /dash/api/settings` | cookie | masked configuration |

### nginx

Everything the proxy serves lives under `/llm`: the API (`/llm/v1/...`), the
dashboard (`/llm/dash/`), token minting (`/llm/token`), refresh
(`/llm/refresh`) and health (`/llm/healthz`). `/llm` itself redirects to the
dashboard, and the old `/dash` paths 301 to their new home so bookmarks keep
working.

```nginx
# /llm is the proxy's front door.
location = /llm { return 302 /llm/dash/; }
location = /llm/ { return 302 /llm/dash/; }
location = /llm/dash { return 301 /llm/dash/; }

location /llm/ {
    proxy_pass http://127.0.0.1:8080/;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;

    # The binary issues cookies for /dash; the browser sits at /llm/dash.
    proxy_cookie_path /dash /llm/dash;

    # SSE: pass bytes straight through, never idle-close a slow model.
    proxy_buffering off;
    proxy_request_buffering off;
    proxy_cache off;
    gzip off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    send_timeout 3600s;
    add_header X-Accel-Buffering no always;
}

# Old paths keep working.
location = /dash { return 301 /llm/dash/; }
location /dash/ { return 301 /llm/dash/; }
```

One `location /llm/` is enough because the prefix maps path-for-path: nginx
strips `/llm` and the binary still sees `/v1/...` and `/dash/...`. The page
derives its own base path from `location.pathname`, so the same HTML works at
`/dash/` (direct) and `/llm/dash/` (behind nginx) without a rebuild.

Because the cookie path changes with the move, every trusted browser signs in
once more after switching: password → Discord approval → remembered again.

## 16. Updates

Only ofm (git sha) and tuxevil-rotator (image digest, optional pin file) auto-update
now. switchboard is image-only and bumped by hand; gpt-load was removed from the
stack on 2026-12-21 (see §15B). There is no build
host and no cross-host SSH.

| Component | Update source | How |
|---|---|---|
| ofm | `Ebony-Vinyl/dsh-our-free-model` `main` | `/usr/local/sbin/update-ofm` (git sha compare + `npm ci`) |
| switchboard | image | build off-host, `podman load`, `rc-service switchboard restart` |
| gpt-load (DEPRECATED, removed 2026-12-21) | `ghcr.io/tbphp/gpt-load:<tag>` | no longer deployed; data kept at `/opt/gpt-load` |
| tuxevil-rotator | `ghcr.io/tuxevil/tuxevil-rotator` (digest-pinned) | `/usr/local/sbin/update-rotator` via `llmstack-update` (opt-in pin at `/usr/local/lib/llmstack/rotator-pinned-digest`) |
| zen-proxy | `12errh/zen-proxy` `main` | manual: rebuild the image off-host from upstream `main` (`deploy/zen-node/`), `podman load`, `rc-service zen-proxy restart`; no auto-updater |

`update-ofm` runs from the daily cron entry through `llmstack-update`.
They are idempotent, compare before acting, and never leave the unit down:

1. Capture the current image id or commit.
2. Fetch what upstream has now.
3. Unchanged → log and exit 0. Changed → tag the old image `:rollback` (ofm:
   keep the previous build), apply.
4. Restart the unit, then poll the health URL with the right key.
5. Unhealthy → roll back and say so loudly.

```sh
doas /usr/local/sbin/update-ofm
doas /usr/local/sbin/llmstack-update          # all, then POST /refresh
doas /usr/local/sbin/llmstack-update --check  # show what is deployed
```

`llmstack-update` finishes by calling `POST /refresh` with the proxy token so
the index picks up renamed or removed models immediately; without it the next
5-minute scan does the same thing.

### Failure notifications

Updater failures are posted to a Discord webhook. The URL is a secret and lives
outside the repo at `/etc/llmstack/discord-webhook` (0600, root), or in
`LLMSTACK_DISCORD_WEBHOOK`; with neither set, notifications are silently
disabled.

- `llmstack-update` runs each updater with its output captured. A failing one
  posts one message: component, exit code, and the last 15 lines of output. The
  remaining updaters still run, and a failed index refresh posts its own
  message.
- Updaters called directly post a one-line failure via an `EXIT` trap. That
  trap is suppressed when `LLMSTACK_RUNNING=1`, which `llmstack-update` exports.
- Delivery is best effort and cannot fail the update: the HTTP code is logged
  only with `LLMSTACK_NOTIFY_DEBUG=1`.
- Verify without breaking anything:
  `doas /usr/local/sbin/llmstack-update --notify-test`.

Cron:

```
17 4 * * * /usr/local/sbin/llmstack-update >> /var/log/llmstack-update.log 2>&1
```

Disable with `sed -i '/llmstack-update/d' /etc/crontabs/root`.

### Health-probe rules (learned the hard way)

- A keyed endpoint needs `Authorization: Bearer <key>`; an unauthenticated
  probe reports a healthy service as broken.
- Capture a child's exit status immediately (`code=$?`); after an `if cmd;
  then ... fi` the compound status is 0 on failure and hides the real code.
- Rollback must restart and re-run the same health check, and report when the
  old build also fails.

### gpt-load updates (deprecated)

gpt-load is no longer part of the stack (removed 2026-12-21). The notes below
are historical.
The image tag is pinned on purpose (2.0 RC); `update-gpt-load` does not exist.
To bump: check the release notes, `podman pull ghcr.io/tbphp/gpt-load:<new-tag>`,
edit `IMAGE=` in `/etc/init.d/gpt-load`, then `rc-service gpt-load restart` and
confirm `curl -s http://127.0.0.1:18902/health`. Back up `data/gpt-load.db` and
`data/encryption.key` first.

### zen-proxy (reinstalled 2026-12-09)

`12errh/zen-proxy` runs on the stack host as a Bun container on `127.0.0.1:8788`
(unit `/etc/init.d/zen-proxy`, image `localhost/zen-proxy:latest` built
off-host from upstream `main` — the stack host cannot build — data in
`/opt/zen-proxy/data`). Bun is mandatory: the Zen gateway fingerprints the
TLS stack and 429s Node's fetch. switchboard wires it as a zen-gated explicit
upstream (`-zen-upstream http://127.0.0.1:8788` plus a keyless
`PROXY_UPSTREAMS` spec kept by `ofm-sync-upstream`). All 11 free ids currently
duplicate OFM's catalogue, so it adds same-id failover and its own dashboard
(Providers → Dashboard) rather than new served models. No auto-updater:
rebuild the image off-host from upstream `main`, `podman load`, restart the
unit. Layout/source container build: `deploy/zen-node/`.

### Removed services

codex-lb was removed (2026-11-14); its unit, data, image and updater are
gone. tuxevil-rotator was also removed then, but **reinstalled 2026-12-12**:
the Codex and Antigravity subscription accounts were migrated back from
gpt-load (decrypt-and-import, §15B note) and it served them alongside
gpt-load. gpt-load was later deprecated and removed from the stack
(2026-12-21); the rotator is now the only account gateway.
perchai-2api remains installed but disabled.
