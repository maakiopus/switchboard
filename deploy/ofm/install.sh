#!/bin/sh
# install.sh — deploy the Our Free Model (dsh-our-free-model) standalone gateway
# as the dmons user and wire it into switchboard as an explicit upstream.
#
# Run as root on the stack host: doas sh /tmp/deploy/ofm/install.sh
set -eu

SRC="$(cd "$(dirname "$0")" && pwd)"
APP=/opt/ofm
REPO="$APP/repo"
DATA="$APP/data"
KEY_FILE="$APP/ofm.key"
U=dmons
GIT_URL="https://github.com/Ebony-Vinyl/dsh-our-free-model.git"

install -d -o "$U" -g "$U" -m 0755 "$APP"
install -d -o "$U" -g "$U" -m 0700 "$DATA"
install -d -o "$U" -g "$U" -m 0750 /var/log/ofm

if [ ! -d "$REPO/.git" ]; then
    echo "cloning $GIT_URL"
    ( cd / && su -s /bin/sh "$U" -c \
        "export HOME=/home/$U; GIT_TERMINAL_PROMPT=0 git clone --depth 1 '$GIT_URL' '$REPO'" )
fi

# Pre-seed a stable API key: the service preserves an existing forwardKey, so
# switchboard's upstream argument never churns across restarts or updates.
if [ ! -s "$DATA/settings.json" ]; then
    key=$(su -s /bin/sh "$U" -c \
        "node -e \"process.stdout.write('ofm-' + require('crypto').randomBytes(24).toString('base64url'))\"")
    printf '{\n  "forwardKey": "%s"\n}\n' "$key" > "$DATA/settings.json"
    echo "seeded $DATA/settings.json"
fi
chown "$U:$U" "$DATA/settings.json"
chmod 0600 "$DATA/settings.json"
# Mirror the key where the root-run sync helper can read it.
su -s /bin/sh "$U" -c "node -e \"const s=require('$DATA/settings.json');process.stdout.write(s.forwardKey)\"" > "$KEY_FILE"
chown "$U:$U" "$KEY_FILE"
chmod 0600 "$KEY_FILE"

# The OpenCode free lane is gated under Node ("Free usage limit reached") and
# needs Bun. Alpine has no bun package, so install a pinned upstream binary.
BUN_VERSION="bun-v1.4.4"
if [ ! -x "$APP/bin/bun" ]; then
    install -d -o "$U" -g "$U" -m 0755 "$APP/bin"
    tmp=$(mktemp -d)
    curl -fsSL -m 300 -o "$tmp/bun.zip" \
        "https://github.com/oven-sh/bun/releases/download/${BUN_VERSION}/bun-linux-x64-musl.zip"
    unzip -o -q "$tmp/bun.zip" -d "$tmp"
    install -o "$U" -g "$U" -m 0755 "$tmp/bun-linux-x64-musl/bun" "$APP/bin/bun"
    rm -rf "$tmp"
fi
su -s /bin/sh "$U" -c "'$APP/bin/bun' --version" >/dev/null

echo "installing node dependencies (npm ci)"
# The lockfile carries some registry.npmmirror.com tarball URLs; npm 12 refuses
# "remote" tarballs outright. Rewriting every resolved host to the configured
# registry makes the install reproducible regardless of where it was packed.
( cd / && su -s /bin/sh "$U" -c "export HOME=/home/$U; cd '$REPO' && npm ci --no-audit --no-fund --replace-registry-host=always --registry=https://registry.npmjs.org/" ) || {
    echo "npm ci failed" >&2
    exit 1
}

install -o root -g root -m 0755 "$SRC/ofm.openrc" /etc/init.d/ofm
install -o root -g root -m 0755 "$SRC/ofm-sync-upstream" /usr/local/sbin/ofm-sync-upstream

rc-update add ofm default >/dev/null 2>&1 || true
rc-service ofm restart || rc-service ofm start

echo "waiting for /health"
i=0
while [ "$i" -lt 90 ]; do
    body=$(curl -fsS -m 3 http://127.0.0.1:18900/health 2>/dev/null) || body=""
    [ -n "$body" ] && break
    i=$((i + 1)); sleep 2
done
if [ -z "${body:-}" ]; then
    echo "gateway did not become healthy; see /var/log/ofm/service.log" >&2
    exit 1
fi
echo "health: $body"

# Point switchboard at it and restart so the model index picks it up.
/usr/local/sbin/ofm-sync-upstream --restart || true
listen=$(sed -nE 's/^[^#]*-listen[= ]+([^[:space:]"]+).*/\1/p' \
    /etc/init.d/switchboard /etc/conf.d/switchboard 2>/dev/null | tr -d "'" | tail -n 1)
case "$listen" in
    "")         proxy_addr="127.0.0.1:8080" ;;
    :*)         proxy_addr="127.0.0.1${listen}" ;;
    0.0.0.0:*)  proxy_addr="127.0.0.1:${listen#0.0.0.0:}" ;;
    \[::\]:*)   proxy_addr="127.0.0.1:${listen#\[::\]:}" ;;
    *)          proxy_addr="$listen" ;;
esac
SECRET=$(sed -n 's/^PROXY_SECRET=//p' /opt/switchboard/env 2>/dev/null | head -1)
if [ -n "$SECRET" ]; then
    # Header via a 0600 file, never argv (visible in /proc while curl runs).
    hdr=$(mktemp /tmp/ofm-hdr.XXXXXX) || hdr="/tmp/ofm-hdr.$$"
    chmod 0600 "$hdr" 2>/dev/null
    printf '%s: password\n' "$SECRET" > "$hdr"
    curl -fsS -m 30 -X POST -H @"$hdr" "http://${proxy_addr}/refresh" >/dev/null 2>&1 || true
    rm -f "$hdr"
else
    curl -fsS -m 30 -X POST "http://${proxy_addr}/refresh" >/dev/null 2>&1 || true
fi
echo "deployed"
