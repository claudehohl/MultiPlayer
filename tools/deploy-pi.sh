#!/bin/sh
# Put the Pi's program on one Pi from the NixOS dev machine: what
# tools\deploy-pi.ps1 does on Windows (without -Install and -BuildOnPi).
#
#   tools/deploy-pi.sh [HOST]            build, copy, restart (HOST: multiplayer.local)
#   SKIP_BUILD=1 tools/deploy-pi.sh HOST send dist/multiplayer-linux-arm64 as it is
#   PI_USER=pi tools/deploy-pi.sh HOST   another account (default administrator)
#   SSH_EXTRA="-i KEY -o IdentitiesOnly=yes" tools/deploy-pi.sh HOST
#                                        more ssh options, such as another key
#
# One Pi is enough: with its signature (made by build-linux.sh) it passes the
# program on, and the other players take it once nothing has played on them
# for a few minutes (internal/update, self.go). Changes to deploy/pi/xinitrc
# travel only this way, never by the self-update.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HOST="${1:-multiplayer.local}"
USER_="${PI_USER:-administrator}"
TARGET="$USER_@$HOST"
BIN="$ROOT/dist/multiplayer-linux-arm64"
SSH_OPTS="-o StrictHostKeyChecking=accept-new -o LogLevel=ERROR -o ConnectTimeout=10 ${SSH_EXTRA:-}"
ID=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')

if [ "${SKIP_BUILD:-0}" != 1 ]; then
	echo "==> cross-building for the Pi"
	sh "$ROOT/tools/build-pi.sh"
fi
[ -f "$BIN" ] || { echo "$BIN does not exist - run without SKIP_BUILD" >&2; exit 1; }

# Only a signature made for this very build: an older one would not match.
SIG=
if [ -f "$BIN.sig" ] && [ ! "$BIN.sig" -ot "$BIN" ]; then
	SIG="$BIN.sig"
else
	echo "warning: no signature for this build - the Pi will not pass it on to the others" >&2
fi

echo "==> copying to $HOST"
# shellcheck disable=SC2086
scp $SSH_OPTS "$BIN" "$TARGET:/tmp/multiplayer-$ID"
# shellcheck disable=SC2086
scp $SSH_OPTS "$ROOT/deploy/pi/xinitrc" "$TARGET:/tmp/xinitrc-$ID"
SIG_STEP=
if [ -n "$SIG" ]; then
	# shellcheck disable=SC2086
	scp $SSH_OPTS "$SIG" "$TARGET:/tmp/multiplayer-$ID.sig"
	SIG_STEP=" && install -m 0644 /tmp/multiplayer-$ID.sig /opt/multiplayer/multiplayer.sig"
fi

# As in deploy-pi.ps1: renamed into place, under the lock a player's own
# update takes too; a program put here by hand is on no trial.
STEPS="install -m 0755 /tmp/xinitrc-$ID /opt/multiplayer/xinitrc \
 && install -m 0755 /tmp/multiplayer-$ID /opt/multiplayer/multiplayer.new \
 && rm -f /opt/multiplayer/multiplayer.sig /opt/multiplayer/trial \
 && mv -f /opt/multiplayer/multiplayer.new /opt/multiplayer/multiplayer$SIG_STEP \
 && rm -f /tmp/multiplayer-$ID /tmp/xinitrc-$ID /tmp/multiplayer-$ID.sig \
 && sudo systemctl restart multiplayer \
 && sleep 2 && systemctl is-active --quiet multiplayer \
 || { journalctl -u multiplayer -n 30 --no-pager >&2; exit 1; }"
echo "==> installing and restarting"
# shellcheck disable=SC2086
ssh $SSH_OPTS "$TARGET" "flock /opt/multiplayer/.deploy.lock sh -c '$STEPS'"
echo "done - multiplayer runs on $HOST"
