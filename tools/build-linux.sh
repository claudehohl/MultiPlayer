#!/bin/sh
# Build dist/multiplayer-linux-ARCH on the NixOS dev machine - what
# tools\build-linux.ps1 -Arch ARCH does on Windows, with the same pieces: Zig
# as the C cross compiler (through tools/zigcc), a Debian sysroot
# (tools/linux-sysroot.sh), FFmpeg and opusfile cross-built by deps/build.sh.
# Run from anywhere; it enters a nix-shell:
#
#   tools/build-linux.sh          # amd64: Linux desktops, glibc 2.31 and newer
#   tools/build-linux.sh arm64    # the Raspberry Pi (-tags gles); build-pi.sh
#
# Even amd64 goes through Zig and a sysroot rather than nixpkgs' own gcc: a
# binary linked here would ask for the Nix store's loader and glibc, and run
# on no other machine.
#
# Everything it keeps lies in deps/linux-ARCH (ignored by git):
#   bin/      zigcc, zigar, zigranlib
#   sysroot/  Debian headers and libraries for X11, Wayland, GL, ALSA
#   deps/     the static FFmpeg and opusfile
#   pc/       stub .pc files for what cgo asks of the sysroot
#   zig/      Zig's cache
# so only the first build is slow.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ARCH="${1:-amd64}"
case "$ARCH" in
	amd64) CPU=x86_64 TAGS= ;;
	arm64) CPU=aarch64 TAGS=gles ;; # the Pi has GLES, not desktop GL
	*) echo "usage: $0 [amd64|arm64]" >&2; exit 2 ;;
esac

if ! command -v zig >/dev/null 2>&1; then
	exec nix-shell -p go zig llvm pkg-config cmake gnumake curl xz \
		--run "sh '$ROOT/tools/build-linux.sh' $ARCH"
fi

W="$ROOT/deps/linux-$ARCH"
mkdir -p "$W/bin" "$W/pc" "$W/zig" "$ROOT/.gotmp" "$ROOT/dist"
export MP_ARCH=$ARCH ZIG="$(command -v zig)"
# Zig's cache would go to ~/.cache, where this machine forbids executing.
export ZIG_GLOBAL_CACHE_DIR="$W/zig" ZIG_LOCAL_CACHE_DIR="$W/zig"
export GOTMPDIR="$ROOT/.gotmp"

echo "==> zigcc"
(cd "$ROOT" && go build -buildvcs=false -o "$W/bin/zigcc" ./tools/zigcc)
cp "$W/bin/zigcc" "$W/bin/zigar"
cp "$W/bin/zigcc" "$W/bin/zigranlib"
# Called by bare name from the PATH: the project path has a space, which
# FFmpeg's configure cannot take in --cc.
PATH="$W/bin:$PATH"

# cgo asks pkg-config for ALSA, GL and Wayland; Debian's own .pc files name
# /usr paths that are not here, and zigcc already searches the sysroot, so
# only the link flags need answering (as in build-linux.ps1).
for p in alsa:asound gl:GL egl:EGL wayland-client:wayland-client \
	wayland-cursor:wayland-cursor wayland-egl:wayland-egl xkbcommon:xkbcommon; do
	printf 'Name: %s\nDescription: %s\nVersion: 1.0\nLibs: -l%s\nCflags:\n' \
		"${p%%:*}" "${p%%:*}" "${p#*:}" >"$W/pc/${p%%:*}.pc"
done

echo "==> sysroot"
sh "$ROOT/tools/linux-sysroot.sh" "$W/sysroot"

echo "==> FFmpeg and libopusfile (the first build takes several minutes)"
# --nm=true: FFmpeg only uses nm to guess symbol prefixes, which Linux needs
# no guess for. STATIC_LIBRARY: CMake's test programs would need a linked
# libc for the target, and only compiling is what matters. CMake's archiver
# is nixpkgs' llvm-ar (what `zig ar` is too): CMake writes CMAKE_AR into its
# rules unquoted, so a path under the project would break at the space, and
# a bare name it resolves against the build directory.
FFMPEG_CROSS="--enable-cross-compile --arch=$CPU --target-os=linux --cc=zigcc --ar=zigar --ranlib=zigranlib --nm=true --strip=true"
CMAKE_CROSS="-DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=$CPU -DCMAKE_C_COMPILER=zigcc -DCMAKE_CXX_COMPILER=zigcc -DCMAKE_AR=$(command -v llvm-ar) -DCMAKE_RANLIB=$(command -v llvm-ranlib) -DCMAKE_TRY_COMPILE_TARGET_TYPE=STATIC_LIBRARY"
CC=zigcc AR=zigar FFMPEG_CROSS="$FFMPEG_CROSS" CMAKE_CROSS="$CMAKE_CROSS" \
	sh "$ROOT/deps/build.sh" "$W/deps"

echo "==> multiplayer for linux/$ARCH"
# Only our own .pc files: PKG_CONFIG_LIBDIR replaces the default search path.
# nixpkgs' pkg-config wrapper swaps PKG_CONFIG_PATH for its platform
# variable, so that one is emptied too.
version=$(date +%Y-%m-%d.%H%M)
cd "$ROOT"
# The signing tool runs here, so it is built for this machine. Its key
# ($MP_UPDATE_KEY, else ~/.config/multiplayer/update.key) gives the public
# half linked into the program; without one the program has self-update off.
rm -f "$ROOT/dist/multiplayer-linux-$ARCH.sig"
CGO_ENABLED=0 go build -buildvcs=false -o "$W/bin/sign-update" ./tools/sign-update
pub=$("$W/bin/sign-update" -pub 2>/dev/null || true)
GOOS=linux GOARCH=$ARCH CGO_ENABLED=1 CC=zigcc \
	PKG_CONFIG_LIBDIR="$W/deps/lib/pkgconfig:$W/pc" PKG_CONFIG_PATH= \
	PKG_CONFIG_PATH_x86_64_unknown_linux_gnu= \
	go build -tags "$TAGS" -trimpath -buildvcs=false \
	-ldflags "-s -w -X main.version=$version -X multiplayer/internal/update.PubKey=$pub" \
	-o "$ROOT/dist/multiplayer-linux-$ARCH" ./cmd/multiplayer
echo "built $ROOT/dist/multiplayer-linux-$ARCH (version $version)"

# Signed for the self-update (internal/update): a player passes a program
# on to the others, and takes one from them, only with a signature made
# with the key. Without it the program still runs and deploys; it only
# takes no part in updates.
if [ -n "$pub" ] && "$W/bin/sign-update" "$ROOT/dist/multiplayer-linux-$ARCH" "$version"; then
	:
else
	echo "warning: not signed (no key?) - self-update is off in this program" >&2
fi
