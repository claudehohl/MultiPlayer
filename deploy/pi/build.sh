#!/bin/sh
# Build multiplayer from the sources deploy.sh just pushed, then restart it.
#
# Runs on the Raspberry Pi. Fyne needs cgo, so the binary is built here rather
# than cross-compiled; the Go build cache stays warm on the Pi, which is what
# makes every deploy after the first one quick.
set -eu

SRC=/opt/multiplayer/src
DEST=/opt/multiplayer

export PATH="$PATH:/usr/local/go/bin"
[ -n "${HOME:-}" ] || export HOME="$(getent passwd "$(id -u)" | cut -d: -f6)"

cd "$SRC"

# Versions are pinned in go.mod and go.sum; this only fetches what is missing.
go mod download

# On a 1 GB board the compiler runs itself into swap with full parallelism.
MEM_KB=$(awk '/^MemTotal:/ {print $2}' /proc/meminfo)
if [ "$MEM_KB" -lt 1572864 ]; then
	PARALLEL=2
	echo "only $((MEM_KB / 1024)) MB of RAM - building with -p ${PARALLEL}"
else
	PARALLEL=$(nproc)
fi

# FFmpeg and libopusfile are linked statically (deps/build.sh). The first
# run builds them, which takes a while on a Pi; later runs find them done.
DEPS="${DEST}/deps"
JOBS="$PARALLEL" sh "$SRC/deps/build.sh" "$DEPS"
export PKG_CONFIG_PATH="${DEPS}/lib/pkgconfig"

VERSION="$(date +%Y%m%d-%H%M%S)"

echo "building multiplayer ${VERSION} ..."
# -tags gles: the Pi's GPU speaks OpenGL ES, not desktop OpenGL.
# No signing key on the Pi and no build stamp: a program built here takes
# no part in the self-update (internal/update).
go build -tags gles -p "$PARALLEL" \
	-ldflags "-s -w -X main.version=${VERSION}" \
	-o "${DEST}/multiplayer.new" ./cmd/multiplayer

# Rename rather than overwrite: the running binary is swapped out without a
# half-written file ever being on disk.
mv -f "${DEST}/multiplayer.new" "${DEST}/multiplayer"

echo "restarting service ..."
sudo systemctl restart multiplayer

sleep 2
if systemctl is-active --quiet multiplayer; then
	echo "multiplayer ${VERSION} is running"
	exit 0
fi

echo "service did not come up - last log lines:" >&2
journalctl -u multiplayer -n 30 --no-pager >&2
exit 1
