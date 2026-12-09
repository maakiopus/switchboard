#!/bin/sh
# install.sh — install the switchboard/ofm updaters and arm the daily check.
# Codex/Antigravity/Gemini credentials live in gpt-load (pinned image, no
# auto-updater); rotator/codex-lb were removed 2026-11-14.
#
# Run on the stack host as root from the staged dir:
#   sh /tmp/deploy/updates/install.sh
set -eu

SRC="$(cd "$(dirname "$0")" && pwd)"

install -d -m 0755 /usr/local/lib/llmstack /usr/local/sbin /etc/llmstack
install -o root -g root -m 0644 "$SRC/common.sh" /usr/local/lib/llmstack/common.sh
install -o root -g root -m 0755 "$SRC/update-ofm.sh" /usr/local/sbin/update-ofm
install -o root -g root -m 0755 "$SRC/llmstack-update" /usr/local/sbin/llmstack-update

# Daily check at 04:17. BusyBox crond reads /etc/crontabs/root.
CRON_LINE="17 4 * * * /usr/local/sbin/llmstack-update >> /var/log/llmstack-update.log 2>&1"
grep -qF "llmstack-update" /etc/crontabs/root 2>/dev/null || {
    printf '%s\n' "$CRON_LINE" >> /etc/crontabs/root
    echo "cron: added daily 04:17 update"
}

echo "install: ofm updater + cron armed; switchboard and gpt-load are image-only"
