#!/bin/sh
# update-ofm — track upstream main for the Our Free Model standalone gateway.
# Shallow git checkout: fetch the tip, reinstall dependencies when lockfiles
# change (preserving node_modules for instant offline rollback), restart, then
# prove /health and an authenticated /v1/models before keeping the new commit.
#
# Run as root (restarts the OpenRC unit; git/npm work drops to dmons).

. /usr/local/lib/llmstack/common.sh

UPDATER_NAME="ofm"
# Standalone failures ping Discord; when llmstack-update calls us it emits one
# message itself (LLMSTACK_RUNNING=1), so skip the duplicate.
trap 'code=$?; if [ "$code" -ne 0 ] && [ -z "${LLMSTACK_RUNNING:-}" ]; then notify_discord "${HOST_SHORT}: ${UPDATER_NAME} updater FAILED (exit ${code})"; fi' EXIT

SERVICE_USER="dmons"
SERVICE_HOME="/home/dmons"
APP_DIR="/opt/ofm"
REPO_DIR="$APP_DIR/repo"
BAK_MODULES="$APP_DIR/node_modules.bak"
KEY_FILE="$APP_DIR/ofm.key"
SERVICE_LOG="/var/log/ofm/service.log"
LOCK_FILE="/run/ofm-update.lock"
HEALTH="http://127.0.0.1:18900/health"
MODELS="http://127.0.0.1:18900/v1/models"
NPM_REGISTRY="https://registry.npmjs.org/"
# Optional supply-chain pin: if this file exists, it must contain the exact
# 40-hex commit allowed to deploy; any other tip aborts before reset/npm.
# Absent = track upstream main unpinned (log warns). Bump by updating the pin
# deliberately after reviewing the new commit.
PIN_FILE="/usr/local/lib/llmstack/ofm-pinned-sha"

# Pre-flight checks before taking locks or mutating state.
for cmd in git node npm curl rc-service su flock cp; do
    command -v "$cmd" >/dev/null 2>&1 || { log "ofm: missing required command: $cmd"; exit 1; }
done
id "$SERVICE_USER" >/dev/null 2>&1 || { log "ofm: missing user: $SERVICE_USER"; exit 1; }
[ -d "$REPO_DIR/.git" ] || { log "ofm: missing git repo at $REPO_DIR"; exit 1; }
[ -s "$KEY_FILE" ] || { log "ofm: missing API key at $KEY_FILE"; exit 1; }

exec 8>"$LOCK_FILE"
flock -w 30 8 || { log "ofm: another update is already running"; exit 1; }

dmons_sh() {
    ( cd / && su -s /bin/sh "$SERVICE_USER" -c "export HOME='$SERVICE_HOME'; $1" )
}

is_sha40() {
    case "$1" in
        [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f])
            return 0
            ;;
        *)
            return 1
            ;;
    esac
}

run_fetch() {
    out=$(mktemp /tmp/ofm-fetch.XXXXXX) || out="/tmp/ofm-fetch.$$"
    if dmons_sh "GIT_TERMINAL_PROMPT=0 git -C '$REPO_DIR' fetch --depth 1 origin main" >"$out" 2>&1; then
        rm -f "$out"
        return 0
    fi
    cat "$out" >&2
    rm -f "$out"
    return 1
}

run_npm_ci() {
    out=$(mktemp /tmp/ofm-npm.XXXXXX) || out="/tmp/ofm-npm.$$"
    # The lockfile carries registry.npmmirror.com tarball URLs; npm 12 rejects
    # "remote" tarballs. Rewriting resolved hosts keeps installs reproducible.
    if dmons_sh "cd '$REPO_DIR' && npm ci --no-audit --no-fund --replace-registry-host=always --registry='$NPM_REGISTRY'" >"$out" 2>&1; then
        rm -f "$out"
        return 0
    fi
    tail -n 20 "$out" >&2
    rm -f "$out"
    return 1
}

restore_modules_backup() {
    [ -d "$BAK_MODULES" ] || return 0
    rm -rf "$REPO_DIR/node_modules"
    mv "$BAK_MODULES" "$REPO_DIR/node_modules"
}

healthy() {
    key=$(cat "$KEY_FILE" 2>/dev/null || true)
    wait_http "$HEALTH" 60 '"ok":true' || return 1
    [ -n "$key" ] || return 1
    # /v1/models is keyed: without the header it answers 401 and the update
    # would look unhealthy even though the service is fine.
    wait_http "$MODELS" 30 '"id"' "Authorization: Bearer $key" || return 1
}

# Recover from an interrupted prior run if node_modules was left missing.
if [ ! -d "$REPO_DIR/node_modules" ] && [ -d "$BAK_MODULES" ]; then
    mv "$BAK_MODULES" "$REPO_DIR/node_modules"
    log "ofm: restored node_modules from interrupted run"
fi

old=$(dmons_sh "git -C '$REPO_DIR' rev-parse HEAD" 2>/dev/null || true)
is_sha40 "$old" || { log "ofm: cannot read valid HEAD"; exit 1; }

if ! retry 3 5 run_fetch; then
    log "ofm: fetch failed, keeping $(short_sha "$old")"
    exit 1
fi

new=$(dmons_sh "git -C '$REPO_DIR' rev-parse FETCH_HEAD" 2>/dev/null || true)
is_sha40 "$new" || { log "ofm: cannot read valid FETCH_HEAD"; exit 1; }

if [ -s "$PIN_FILE" ]; then
    pin=$(tr -d '[:space:]' < "$PIN_FILE")
    is_sha40 "$pin" || { log "ofm: invalid pin in $PIN_FILE, aborting"; exit 1; }
    if [ "$new" != "$pin" ]; then
        log "ofm: upstream tip $(short_sha "$new") != pinned $(short_sha "$pin"), aborting before reset"
        exit 1
    fi
else
    log "ofm: warning: no pin at $PIN_FILE — trusting upstream main unpinned"
fi

if [ "$old" = "$new" ]; then
    log "ofm: up to date ($(short_sha "$new"))"
    exit 0
fi

log "ofm: $(short_sha "$old") -> $(short_sha "$new")"

need_npm=0
if [ ! -f "$REPO_DIR/node_modules/.package-lock.json" ]; then
    need_npm=1
elif ! dmons_sh "git -C '$REPO_DIR' diff --quiet '$old' '$new' -- package.json package-lock.json"; then
    need_npm=1
fi

if [ "$need_npm" = 1 ] && [ -d "$REPO_DIR/node_modules" ]; then
    rm -rf "$BAK_MODULES"
    if ! dmons_sh "cp -al '$REPO_DIR/node_modules' '$BAK_MODULES'"; then
        log "ofm: failed to back up node_modules, aborting before reset"
        exit 1
    fi
fi

if ! dmons_sh "git -C '$REPO_DIR' reset --hard '$new' -q"; then
    log "ofm: reset failed, keeping current checkout"
    rm -rf "$BAK_MODULES"
    exit 1
fi

if [ "$need_npm" = 1 ]; then
    if ! retry 2 5 run_npm_ci; then
        log "ofm: npm ci failed, rolling back to $(short_sha "$old")"
        dmons_sh "git -C '$REPO_DIR' reset --hard '$old' -q" || true
        restore_modules_backup
        exit 1
    fi
    log "ofm: npm ci ok"
fi

if restart_service ofm && healthy; then
    log "ofm: healthy at $(short_sha "$new")"
    rm -rf "$BAK_MODULES"
    # The API key is stable, but a rotation elsewhere must still reach switchboard.
    /usr/local/sbin/ofm-sync-upstream --restart 8>&- 9>&- || log "ofm: warning: ofm-sync-upstream failed"
    exit 0
fi

log "ofm: unhealthy after restart, rolling back to $(short_sha "$old")"
[ -f "$SERVICE_LOG" ] && tail -n 10 "$SERVICE_LOG"
dmons_sh "git -C '$REPO_DIR' reset --hard '$old' -q" || true
restore_modules_backup

if restart_service ofm && healthy; then
    log "ofm: rollback healthy"
else
    log "ofm: rollback ALSO unhealthy, manual attention needed"
fi
exit 1
