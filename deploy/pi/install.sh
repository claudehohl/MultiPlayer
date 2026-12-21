#!/bin/bash
# One-time setup of the Raspberry Pi, on a fresh Raspberry Pi OS Lite (64-bit).
#
# Normally run by tools\deploy-pi.ps1 -Install (or ./deploy.sh --install) from
# the development machine; running it by hand on the Pi works just as well:
#
#   sudo bash install.sh [--with-toolchain]
#
# The player is cross-built on the development machine (tools\build-linux.ps1
# -Arch arm64), so the Pi gets only what the finished binary needs at run time:
# X, GL, ALSA. --with-toolchain adds swap, Go and the -dev packages for
# building on the Pi itself (deploy.sh, deploy-pi.ps1 -BuildOnPi).
#
# Re-running it is harmless. Everything after this is a deploy.
set -euo pipefail

WITH_TOOLCHAIN=0
[ "${1:-}" = "--with-toolchain" ] && WITH_TOOLCHAIN=1

GO_VERSION=1.27.1

# 1 GB of RAM is not enough to compile Fyne: without swap the first build dies
# in the OOM killer. Raspberry Pi OS already has ~900 MB of zram, which costs
# no disk; 1 GB on top of it is enough for a -p 2 build and leaves an 8 GB
# card room for the toolchain. (Learned on GaGa WLED, same board class.)
SWAP_MB=1024

if [[ $EUID -ne 0 ]]; then
	echo "run with sudo" >&2
	exit 1
fi

# The Raspberry Pi Imager lets the account be called anything - never assume
# "pi". Take the invoking user, or the first real account.
SERVICE_USER="${SUDO_USER:-}"
if [ -z "$SERVICE_USER" ] || [ "$SERVICE_USER" = "root" ]; then
	SERVICE_USER="$(awk -F: '$3 >= 1000 && $3 < 65534 { print $1; exit }' /etc/passwd)"
fi
if [ -z "$SERVICE_USER" ] || ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
	echo "could not work out which account to install for - set SUDO_USER" >&2
	exit 1
fi
SERVICE_HOME="$(getent passwd "$SERVICE_USER" | cut -d: -f6)"
echo "==> setting up for user $SERVICE_USER ($SERVICE_HOME)"

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

echo "==> packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update
# A bare X server instead of a desktop. What the binary links to: GL (GLFW
# also links the Wayland client libraries, even for an X11 window), X11 and
# its extensions, xkbcommon, ALSA; and Mesa's drivers, which Raspberry Pi OS
# Lite lacks. libasound2 is libasound2t64 since Debian 13. avahi so the Pi is
# found as <hostname>.local. No pointer on the panel: X runs with -nocursor
# (multiplayer.service).
ALSA_LIB=libasound2
apt-cache show libasound2t64 >/dev/null 2>&1 && ALSA_LIB=libasound2t64
apt-get install -y --no-install-recommends \
	xserver-xorg xserver-xorg-legacy xinit x11-xserver-utils \
	libgl1 libegl1 libgles2 libgl1-mesa-dri libegl-mesa0 libglx-mesa0 \
	libx11-6 libxcursor1 libxrandr2 libxinerama1 libxi6 libxxf86vm1 \
	libxkbcommon0 libwayland-client0 libwayland-cursor0 libwayland-egl1 \
	"$ALSA_LIB" alsa-utils avahi-daemon ca-certificates curl

systemctl enable --now avahi-daemon

if [ "$WITH_TOOLCHAIN" = 1 ]; then
# The GL, X and Wayland headers because Fyne is compiled here; make, cmake and
# xz for building FFmpeg and libopusfile (deps/build.sh).
apt-get install -y --no-install-recommends \
	libgl1-mesa-dev xorg-dev libxkbcommon-dev \
	libwayland-dev libwayland-egl-backend-dev wayland-protocols libdecor-0-dev \
	libasound2-dev make cmake xz-utils gcc pkg-config git dphys-swapfile

echo "==> swap (${SWAP_MB} MB)"
if ! grep -q "^CONF_SWAPSIZE=${SWAP_MB}$" /etc/dphys-swapfile 2>/dev/null; then
	sed -i "s/^#\?CONF_SWAPSIZE=.*/CONF_SWAPSIZE=${SWAP_MB}/" /etc/dphys-swapfile
	if grep -q "^#\?CONF_MAXSWAP=" /etc/dphys-swapfile; then
		sed -i "s/^#\?CONF_MAXSWAP=.*/CONF_MAXSWAP=${SWAP_MB}/" /etc/dphys-swapfile
	else
		echo "CONF_MAXSWAP=${SWAP_MB}" >>/etc/dphys-swapfile
	fi
	dphys-swapfile swapoff || true
	dphys-swapfile setup
	dphys-swapfile swapon
fi
free -h | sed 's/^/    /'

echo "==> Go toolchain"
# The distribution's Go is too old for current Fyne.
if ! /usr/local/go/bin/go version 2>/dev/null | grep -q "go${GO_VERSION}"; then
	case "$(dpkg --print-architecture)" in
		arm64) GOARCH_TAR=arm64 ;;
		armhf) GOARCH_TAR=armv6l ;;
		*) echo "unexpected architecture: $(dpkg --print-architecture)" >&2; exit 1 ;;
	esac
	curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${GOARCH_TAR}.tar.gz" -o /tmp/go.tgz
	rm -rf /usr/local/go
	tar -C /usr/local -xzf /tmp/go.tgz
	rm -f /tmp/go.tgz
fi
/usr/local/go/bin/go version | sed 's/^/    /'
fi

echo "==> groups"
# audio for the sound card, video for the backlight's brightness file, input
# to notice a touch while the panel is dark.
usermod -aG audio,video,input "$SERVICE_USER"

echo "==> directories"
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" /opt/multiplayer /opt/multiplayer/src
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" /var/lib/multiplayer
install -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0755 "$HERE/xinitrc" /opt/multiplayer/xinitrc
install -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0755 "$HERE/build.sh" /opt/multiplayer/build.sh

if [ -f /etc/systemd/system/justplay.service ]; then
	echo "==> move over from Just Play, the old name"
	# A Pi set up before the rename runs justplay.service from /opt/justplay
	# with /var/lib/justplay/justplay.db. Both services would want vt1 and
	# X :0, so the old one goes; the database (Walze, sources, settings, the
	# player's id) and the program come along, so the player is the same
	# one on the network and starts at once, before the next deploy. A
	# second run finds nothing to move.
	systemctl disable --now justplay 2>/dev/null || true
	for f in justplay.db justplay.db-wal justplay.db-shm; do
		if [ -f "/var/lib/justplay/$f" ] && [ ! -e "/var/lib/multiplayer/multiplayer${f#justplay}" ]; then
			mv "/var/lib/justplay/$f" "/var/lib/multiplayer/multiplayer${f#justplay}"
		fi
	done
	for f in crash.txt crash.txt.last; do
		[ -f "/var/lib/justplay/$f" ] && mv -f "/var/lib/justplay/$f" /var/lib/multiplayer/
	done
	chown -R "$SERVICE_USER:$SERVICE_USER" /var/lib/multiplayer
	if [ -f /opt/justplay/justplay ] && [ ! -e /opt/multiplayer/multiplayer ]; then
		install -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0755 /opt/justplay/justplay /opt/multiplayer/multiplayer
		[ -f /opt/justplay/justplay.sig ] &&
			install -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0644 /opt/justplay/justplay.sig /opt/multiplayer/multiplayer.sig
	fi
	rm -f /etc/systemd/system/justplay.service /etc/sudoers.d/justplay /etc/X11/xorg.conf.d/99-justplay-touch.conf
	rm -rf /opt/justplay
	rmdir /var/lib/justplay 2>/dev/null || true
	MOVED=1
fi

echo "==> allow the service user to start X"
# Only read by Xorg.wrap from xserver-xorg-legacy. Without that package this
# file does nothing and X dies with "Cannot open virtual console".
cat >/etc/X11/Xwrapper.config <<'EOF'
allowed_users=anybody
needs_root_rights=yes
EOF

echo "==> turn the touch 180 degrees"
# The panel hangs upside down and xinitrc turns the picture with xrandr. X
# does not turn the touch along with it: libinput's calibration matrix does
# (x' = 1 - x, y' = 1 - y). Read when X starts; the service restart at the end
# of every deploy takes care of that. Remove this file together with the
# xrandr line in xinitrc for a panel that hangs the right way up.
install -d /etc/X11/xorg.conf.d
cat >/etc/X11/xorg.conf.d/99-multiplayer-touch.conf <<'EOF'
Section "InputClass"
	Identifier "multiplayer touchscreen rotated 180"
	MatchIsTouchscreen "on"
	MatchDriver "libinput"
	Option "CalibrationMatrix" "-1 0 1 0 -1 1 0 0 1"
EndSection
EOF

echo "==> hand vt1 to the panel"
# A getty on the same terminal would fight the panel for it. Administration
# is over SSH.
systemctl disable --now getty@tty1 2>/dev/null || true

echo "==> allow restarting, stopping and starting the service without a password"
# stop and start too: a player that keeps crashing has to be held off while
# a fixed one is built.
cat >/etc/sudoers.d/multiplayer <<EOF
${SERVICE_USER} ALL=(root) NOPASSWD: /bin/systemctl restart multiplayer, /usr/bin/systemctl restart multiplayer, /bin/systemctl stop multiplayer, /usr/bin/systemctl stop multiplayer, /bin/systemctl start multiplayer, /usr/bin/systemctl start multiplayer
EOF
chmod 0440 /etc/sudoers.d/multiplayer
visudo -c -q -f /etc/sudoers.d/multiplayer

echo "==> systemd unit"
sed -e "s|__SERVICE_USER__|${SERVICE_USER}|g" \
    -e "s|__SERVICE_HOME__|${SERVICE_HOME}|g" \
    "$HERE/multiplayer.service" >/etc/systemd/system/multiplayer.service
chmod 0644 /etc/systemd/system/multiplayer.service
systemctl daemon-reload
systemctl enable multiplayer
# Moved over from Just Play: the player was running a moment ago.
[ "${MOVED:-0}" = 1 ] && [ -x /opt/multiplayer/multiplayer ] && systemctl start multiplayer

echo
echo "setup complete for ${SERVICE_USER} on $(hostname) ($(hostname -I | awk '{print $1}'))"
echo "sound cards:"
aplay -l 2>/dev/null | grep '^card' | sed 's/^/    /' || echo "    none found"
