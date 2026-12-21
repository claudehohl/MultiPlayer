#!/bin/sh
# Push the sources to the Raspberry Pi and build them there.
#
#   ./deploy.sh [user@]host            build and restart
#   ./deploy.sh --install [user@]host  one-time setup of a fresh Pi first
#
# The host is whatever ssh reaches: an address, or <hostname>.local once
# avahi runs on the Pi. The first build takes a while - Fyne's C parts are
# compiled on the Pi - every later one is quick.
set -eu

INSTALL=0
if [ "${1:-}" = "--install" ]; then
	INSTALL=1
	shift
fi
HOST="${1:?usage: ./deploy.sh [--install] [user@]host}"

cd "$(dirname "$0")"

if [ "$INSTALL" = 1 ]; then
	echo "==> setting up $HOST"
	tar -czf - deploy/pi | ssh "$HOST" 'rm -rf /tmp/multiplayer-setup && mkdir -p /tmp/multiplayer-setup && tar -C /tmp/multiplayer-setup -xzf -'
	# -t: sudo may want a password. --with-toolchain: this script builds on
	# the Pi (tools\deploy-pi.ps1 cross-builds and needs none of that).
	ssh -t "$HOST" 'sudo bash /tmp/multiplayer-setup/deploy/pi/install.sh --with-toolchain'
fi

echo "==> copying sources to $HOST"
tar -czf - cmd internal deps go.mod go.sum |
	ssh "$HOST" 'rm -rf /opt/multiplayer/src/* && tar -C /opt/multiplayer/src -xzf -'

# The X session and the build script change with the player (xinitrc names
# its flags), so they go along every time, not only with --install. Both
# belong to the service user, like /opt/multiplayer itself. The systemd unit
# needs root and still only changes with --install.
echo "==> copying xinitrc and build.sh to $HOST"
tar -C deploy/pi -czf - xinitrc build.sh |
	ssh "$HOST" 'tar -C /opt/multiplayer -xzf - && chmod 0755 /opt/multiplayer/xinitrc /opt/multiplayer/build.sh'

echo "==> building on $HOST"
ssh "$HOST" /opt/multiplayer/build.sh
