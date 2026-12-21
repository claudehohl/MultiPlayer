#!/bin/sh
# Builds the player for this NixOS machine and puts it into ~/go/bin, stamped
# and signed: the other Linux desktops running from there (the laptop) take
# it from this one over the network and use it from their next start
# (internal/update, self.go). The running player here offers it from its
# next beacon, without a restart.
#
# The stamp carries the seconds: several builds a minute while working must
# still be newer one after the other.
#
# The signing key is read by tools/sign-update ($MP_UPDATE_KEY, else
# ~/.config/multiplayer/update.key); its public half is linked in. Without
# a key the program is installed unsigned, with self-update off.
#
#   tools/install-dev.sh            build, sign, install
#   BIN=/some/dir tools/install-dev.sh
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BIN=${BIN:-$HOME/go/bin}
version=$(date +%Y-%m-%d.%H%M%S)
case $(uname -m) in
x86_64) arch=linux-amd64 ;;
aarch64) arch=linux-arm64 ;;
*) echo "unknown machine $(uname -m)" >&2; exit 1 ;;
esac
export ROOT version arch

cd "$ROOT"
mkdir -p .gotmp bin "$BIN"
rm -f bin/multiplayer.sig
# Quoted for the space in a project's path.
nix-shell --run '
	set -e
	export GOTMPDIR="$ROOT/.gotmp" PKG_CONFIG_PATH="$ROOT/deps/out/lib/pkgconfig:$PKG_CONFIG_PATH"
	go build -o bin/sign-update ./tools/sign-update
	pub=$(bin/sign-update -pub 2>/dev/null || true)
	[ -n "$pub" ] || echo "warning: no signing key - installed unsigned, with self-update off" >&2
	go build -ldflags "-X main.version=$version -X multiplayer/internal/update.PubKey=$pub" -o bin/multiplayer ./cmd/multiplayer
	[ -z "$pub" ] || bin/sign-update -arch "$arch" bin/multiplayer "$version"
'

# Under the lock the player takes when it installs a program it fetched:
# never both at once. Each file through a new one renamed into place - a
# running player holds the old program ("Text file busy" for cp onto it),
# and keeps running it.
(
	flock 9
	cp bin/multiplayer "$BIN/.multiplayer.tmp"
	mv -f "$BIN/.multiplayer.tmp" "$BIN/multiplayer"
	if [ -f bin/multiplayer.sig ]; then
		cp bin/multiplayer.sig "$BIN/.multiplayer.sig.tmp"
		mv -f "$BIN/.multiplayer.sig.tmp" "$BIN/multiplayer.sig"
	else
		rm -f "$BIN/multiplayer.sig"
	fi
) 9>"$BIN/.deploy.lock"
echo "installed $BIN/multiplayer (version $version)"
