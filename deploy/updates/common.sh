#!/bin/sh
# Shared helpers for the llm stack update scripts.
# Installed at /usr/local/lib/llmstack/common.sh

UPDATE_LOG="/var/log/llmstack-update.log"
DISCORD_WEBHOOK_FILE="/etc/llmstack/discord-webhook"

# cron gives a minimal PATH; sbin holds rc-service.
PATH="/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin"
export PATH

HOST_SHORT="$(hostname -s 2>/dev/null || hostname 2>/dev/null || printf 'unknown')"

log() {
    printf '%s %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*"
}

short_sha() {
    printf '%.8s' "${1:-}"
}

# retry <attempts> <delay_sec> <cmd...>
retry() {
    attempts="$1"
    delay="$2"
    shift 2
    n=1
    while :; do
        if "$@"; then
            return 0
        fi
        if [ "$n" -ge "$attempts" ]; then
            return 1
        fi
        n=$((n + 1))
        sleep "$delay"
    done
}

# Resolve switchboard's reachable base URL.
# Honors SWITCHBOARD_URL, otherwise inspects -listen in /etc/init.d/switchboard or
# /etc/conf.d/switchboard, mapping wildcard binds (0.0.0.0, [::], :port) to 127.0.0.1.
switchboard_base_url() {
    if [ -n "${SWITCHBOARD_URL:-}" ]; then
        printf '%s\n' "${SWITCHBOARD_URL%/}"
        return 0
    fi
    listen=$(sed -nE 's/^[^#]*-listen[= ]+([^[:space:]"]+).*/\1/p' \
        /etc/init.d/switchboard /etc/conf.d/switchboard 2>/dev/null | tr -d "'" | tail -n 1)
    case "$listen" in
        "")         addr="127.0.0.1:8080" ;;
        :*)         addr="127.0.0.1${listen}" ;;
        0.0.0.0:*)  addr="127.0.0.1:${listen#0.0.0.0:}" ;;
        \[::\]:*)   addr="127.0.0.1:${listen#\[::\]:}" ;;
        *)          addr="$listen" ;;
    esac
    printf 'http://%s\n' "$addr"
}

# wait_http <url> <tries> [<grep-pattern>] [<header>]
# The optional header is for keyed endpoints: curl without Authorization gets
# a 401 and curl -f turns that into a failed health check.
wait_http() {
    url="$1"
    tries="${2:-15}"
    pattern="${3:-}"
    header="${4:-}"
    # Secrets travel via a 0600 header file, never curl argv (world-readable
    # in /proc/<root-pid>/cmdline while curl runs).
    hdrfile=""
    if [ -n "$header" ]; then
        hdrfile=$(mktemp /tmp/llmstack-hdr.XXXXXX) || hdrfile="/tmp/llmstack-hdr.$$"
        chmod 0600 "$hdrfile" 2>/dev/null
        printf '%s\n' "$header" > "$hdrfile"
    fi
    i=0
    while [ "$i" -lt "$tries" ]; do
        if [ -n "$hdrfile" ]; then
            body=$(curl -fsS -m 4 -H @"$hdrfile" "$url" 2>/dev/null) || body=""
        else
            body=$(curl -fsS -m 4 "$url" 2>/dev/null) || body=""
        fi
        if [ -n "$body" ]; then
            if [ -z "$pattern" ] || printf '%s' "$body" | grep -q "$pattern"; then
                [ -n "$hdrfile" ] && rm -f "$hdrfile"
                return 0
            fi
        fi
        i=$((i + 1))
        sleep 1
    done
    [ -n "$hdrfile" ] && rm -f "$hdrfile"
    return 1
}

# Restart an OpenRC unit and confirm it reports started.
# Close lock FDs (8, 9) so background daemons never inherit an updater flock.
restart_service() {
    svc="$1"
    out=$(mktemp /tmp/llmstack-rc.XXXXXX) || out="/tmp/llmstack-rc.$$"
    if ! rc-service "$svc" restart >"$out" 2>&1 8>&- 9>&-; then
        tail -n 5 "$out"
        rm -f "$out"
        return 1
    fi
    rm -f "$out"
    i=0
    while [ "$i" -lt 15 ]; do
        rc-service "$svc" status >/dev/null 2>&1 && return 0
        i=$((i + 1))
        sleep 1
    done
    return 1
}

# ─── failure notifications ────────────────────────────────────────────────────
# Discord webhook is a secret; keep it in /etc/llmstack/discord-webhook (0600)
# or pass LLMSTACK_DISCORD_WEBHOOK. Missing/empty URL silently disables sends.
discord_webhook_url() {
    if [ -n "${LLMSTACK_DISCORD_WEBHOOK:-}" ]; then
        printf '%s' "$LLMSTACK_DISCORD_WEBHOOK"
        return 0
    fi
    [ -s "$DISCORD_WEBHOOK_FILE" ] || return 1
    head -1 "$DISCORD_WEBHOOK_FILE"
}

# notify_discord <text> — best effort, never fails the caller. Discord caps a
# message at 2000 chars, so the body is truncated before JSON encoding.
notify_discord() {
    url=$(discord_webhook_url) || return 0
    text="$*"
    [ -n "$text" ] || return 0
    if command -v python3 >/dev/null 2>&1; then
        payload=$(LLM_NOTIFY_TEXT="$text" python3 -c \
            'import json, os; print(json.dumps({"content": os.environ.get("LLM_NOTIFY_TEXT", "")[:1800], "allowed_mentions": {"parse": []}}))')
    elif command -v jq >/dev/null 2>&1; then
        payload=$(printf '%s' "$text" | head -c 1800 | jq -Rs '{content: ., allowed_mentions: {parse: []}}')
    else
        escaped=$(printf '%s' "$text" | head -c 1800 | tr -d '\r' | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\n' ' ')
        payload=$(printf '{"content":"%s","allowed_mentions":{"parse":[]}}' "$escaped")
    fi
    [ -n "$payload" ] || return 0
    # The webhook URL is itself a secret: pass it via a 0600 curl config
    # file, never argv (visible in /proc/<pid>/cmdline).
    cfg=$(mktemp /tmp/llmstack-curl.XXXXXX) || cfg="/tmp/llmstack-curl.$$"
    chmod 0600 "$cfg" 2>/dev/null
    printf 'url = "%s"\n' "$url" > "$cfg"
    code=$(curl -s -o /dev/null -w '%{http_code}' -m 15 -X POST \
        -H 'Content-Type: application/json' --data "$payload" --config "$cfg" 2>/dev/null) || code="000"
    rm -f "$cfg"
    [ -n "${LLMSTACK_NOTIFY_DEBUG:-}" ] && printf 'notify: HTTP %s\n' "$code" >&2
    case "$code" in 2*) return 0 ;; *) log "notify: webhook returned ${code}"; return 0 ;; esac
}
