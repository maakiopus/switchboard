#!/bin/sh
# update-rotator — bring tuxevil-rotator to its latest published image digest.
# Pulls ghcr.io/tuxevil/tuxevil-rotator:latest as the podman user, rewrites the
# digest pin in the OpenRC unit, restarts, and proves /v1/models answers before
# keeping the new digest. A failed health check rewrites the previous digest
# back, restarts again, and re-proves (loudly) whether the rollback works.
#
# Run as root (edits the unit, restarts the service; podman work drops to the
# podman user). Called by llmstack-update; safe standalone.
#
#   update-rotator           update if a newer digest exists
#   update-rotator --check   report local vs latest digest only

. /usr/local/lib/llmstack/common.sh

UPDATER_NAME="rotator"
[ "${1:-}" = "--check" ] || trap 'code=$?; if [ "$code" -ne 0 ] && [ -z "${LLMSTACK_RUNNING:-}" ]; then notify_discord "${HOST_SHORT}: ${UPDATER_NAME} updater FAILED (exit ${code})"; fi' EXIT

SERVICE_USER="podman"
UNIT_FILE="/etc/init.d/tuxevil-rotator"
IMAGE_REPO="ghcr.io/tuxevil/tuxevil-rotator"
HEALTH_URL="http://127.0.0.1:51200/v1/models"
# Cold container starts on the vfs storage driver take ~35-45s (creating a
# fresh container copies the image layers, then the app boots). The health
# wait must comfortably outlast that or every update rolls back.
HEALTH_TRIES=90
LOCK_FILE="/run/rotator-update.lock"
# Optional supply-chain pin: if this file exists, it must contain the exact
# sha256 digest allowed to deploy; any other latest digest aborts before the
# unit is touched. Absent = track :latest unpinned (log warns).
PIN_FILE="/usr/local/lib/llmstack/rotator-pinned-digest"

for cmd in podman curl rc-service su flock sed python3; do
    command -v "$cmd" >/dev/null 2>&1 || { log "rotator: missing required command: $cmd"; exit 1; }
done
[ -s "$UNIT_FILE" ] || { log "rotator: missing unit $UNIT_FILE"; exit 1; }

podman_as() {
    ( cd / && su -s /bin/sh "$SERVICE_USER" -c "export HOME=/home/podman XDG_RUNTIME_DIR=/tmp/podman-rt; $1" )
}

# Current digest pin from the unit's IMAGE line (repo@sha256:<hex>).
current_digest() {
    img=$(sed -n 's/^IMAGE="\(.*\)"/\1/p' "$UNIT_FILE" | head -1)
    case "$img" in
        *"@sha256:"*) printf '%s' "${img##*@}" ;;
        *) printf '%s' "" ;;
    esac
}

short_digest() {
    printf '%.19s' "${1:-}"
}

# Latest published digest for linux/amd64 (falls back to the first manifest).
latest_digest() {
    podman_as "podman manifest inspect ${IMAGE_REPO}:latest" 2>/dev/null | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    sys.exit(1)
if isinstance(d, dict) and d.get("digest"):
    print(d["digest"]); sys.exit(0)
for m in d.get("manifests") or []:
    p = (m.get("platform") or {})
    if p.get("os") == "linux" and p.get("architecture") == "amd64" and m.get("digest"):
        print(m["digest"]); sys.exit(0)
for m in d.get("manifests") or []:
    if m.get("digest"):
        print(m["digest"]); sys.exit(0)
sys.exit(1)
'
}

is_digest() {
    [ "${#1}" -eq 71 ] && printf '%s' "$1" | grep -qE '^sha256:[0-9a-f]{64}$'
}

set_unit_image() {
    # $1 = repo@digest
    bak=$(mktemp /tmp/rotator-unit.XXXXXX) || { log "rotator: mktemp failed"; return 1; }
    cp "$UNIT_FILE" "$bak" || { rm -f "$bak"; return 1; }
    if sed -i "s|^IMAGE=.*|IMAGE=\"$1\"|" "$UNIT_FILE" 2>/dev/null && grep -q "^IMAGE=\"$1\"$" "$UNIT_FILE"; then
        rm -f "$bak"
        return 0
    fi
    cp "$bak" "$UNIT_FILE"
    rm -f "$bak"
    return 1
}

check_mode=0
[ "${1:-}" = "--check" ] && check_mode=1

cur=$(current_digest)
latest=$(latest_digest) || latest=""
is_digest "$latest" || latest=""
if [ -z "$latest" ]; then
    log "rotator: cannot resolve latest digest for ${IMAGE_REPO}:latest"
    exit 1
fi

if [ "$check_mode" = 1 ]; then
    if [ -n "$cur" ] && [ "$cur" = "$latest" ]; then
        log "rotator: $(short_digest "$cur") (up to date)"
    else
        log "rotator: $(short_digest "${cur:-unpinned}") -> $(short_digest "$latest") (update available)"
    fi
    exit 0
fi

if [ -s "$PIN_FILE" ]; then
    pin=$(tr -d '[:space:]' < "$PIN_FILE")
    is_digest "$pin" || { log "rotator: invalid pin in $PIN_FILE, aborting"; exit 1; }
    if [ "$latest" != "$pin" ]; then
        log "rotator: latest $(short_digest "$latest") != pinned $(short_digest "$pin"), aborting before unit edit"
        exit 1
    fi
else
    log "rotator: warning: no pin at $PIN_FILE — tracking :latest unpinned"
fi

if [ -n "$cur" ] && [ "$cur" = "$latest" ]; then
    log "rotator: $(short_digest "$cur") (up to date)"
    exit 0
fi

exec 8>"$LOCK_FILE"
flock -w 30 8 || { log "rotator: another update is already running"; exit 1; }

# Resolve the rollback ref BEFORE pulling :latest (pulling overwrites the
# tag locally, so a tag-pinned unit would otherwise roll back to the bad
# image). Abort if the current IMAGE line cannot be resolved to a digest.
prev_raw=$(sed -n 's/^IMAGE="\(.*\)"/\1/p' "$UNIT_FILE" | head -1)
case "$prev_raw" in
    "${IMAGE_REPO}@sha256:"*)
        is_digest "${prev_raw##*@}" || { log "rotator: malformed digest in IMAGE ($prev_raw), aborting before pull"; exit 1; }
        ;;
    "${IMAGE_REPO}":*)
        printf '%s' "${prev_raw##*:}" | grep -qE '^[A-Za-z0-9._-]+$' || { log "rotator: malformed tag in IMAGE ($prev_raw), aborting before pull"; exit 1; }
        ;;
    *) log "rotator: unparseable IMAGE in $UNIT_FILE ($prev_raw), aborting before pull"; exit 1 ;;
esac
prev_digest=$(podman_as "podman image inspect --format '{{.Digest}}' $prev_raw" 2>/dev/null | tr -d '[:space:]')
is_digest "$prev_digest" || { log "rotator: cannot resolve digest of current image $prev_raw (pulled locally?), aborting before pull"; exit 1; }
prev_image="${IMAGE_REPO}@${prev_digest}"

log "rotator: pulling ${IMAGE_REPO}:latest"
podman_as "podman pull ${IMAGE_REPO}:latest" >/dev/null 2>&1 || { log "rotator: pull failed"; exit 1; }
# The pulled tag must actually carry the resolved digest (guards a raced tag move).
pulled=$(podman_as "podman image inspect --format '{{.Digest}}' ${IMAGE_REPO}:latest" 2>/dev/null | tr -d '[:space:]')
[ "$pulled" = "$latest" ] || { log "rotator: pulled digest $pulled != resolved $latest, aborting"; exit 1; }

log "rotator: $(short_digest "${cur:-none}") -> $(short_digest "$latest")"
set_unit_image "${IMAGE_REPO}@${latest}" || { log "rotator: cannot rewrite IMAGE in $UNIT_FILE"; exit 1; }

rollback() {
    log "rotator: health check failed on $(short_digest "$latest") — rolling back to ${prev_image}"
    set_unit_image "$prev_image" || { log "rotator: ROLLBACK EDIT FAILED — unit still points at the bad digest"; return 1; }
    restart_service tuxevil-rotator || { log "rotator: rollback restart failed"; return 1; }
    if wait_http "$HEALTH_URL" "$HEALTH_TRIES" '"id":'; then
        log "rotator: rollback healthy on $(short_digest "$prev_digest")"
    else
        log "rotator: ROLLBACK ALSO UNHEALTHY on ${prev_image} — manual intervention needed"
    fi
    return 1
}

restart_service tuxevil-rotator || { rollback; exit 1; }
wait_http "$HEALTH_URL" "$HEALTH_TRIES" '"id":' || { rollback; exit 1; }

log "rotator: updated to $(short_digest "$latest"), healthy at $HEALTH_URL"
exit 0
