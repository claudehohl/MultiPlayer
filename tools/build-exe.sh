#!/bin/sh
# Build dist/MultiPlayer.exe on the NixOS dev machine - the same exe as
# tools/build-exe.ps1 makes on Windows, cross-compiled with MinGW from
# nixpkgs. Run from anywhere; it enters a nix-shell itself:
#
#   tools/build-exe.sh
#   tools/build-exe.sh -console     # keeps a console window for the log
#
# Two steps:
#  1. FFmpeg and libopusfile for Windows into deps/out-windows, with MinGW's
#     gcc, through the cross hooks of deps/build.sh. Only once: the script
#     skips what is already there.
#  2. go build for windows/amd64 with the icon resource and -static, so
#     FFmpeg, opusfile and the MinGW runtime are inside the exe and it runs
#     on any Windows 10/11 PC with nothing installed.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T=x86_64-w64-mingw32

if ! command -v $T-gcc >/dev/null 2>&1; then
	# Quoted for the inner shell: the project path has a space in it.
	exec nix-shell -p go pkg-config cmake gnumake curl pkgsCross.mingwW64.buildPackages.gcc \
		--run "sh '$ROOT/tools/build-exe.sh' $*"
fi

GUI="-H windowsgui"
[ "${1:-}" = "-console" ] && GUI=""

OUT="$ROOT/deps/out-windows"
# --disable-autodetect would otherwise also drop FFmpeg's Windows threads,
# and without any thread implementation it decodes on one core - fine, but
# w32threads costs nothing.
FFMPEG_CROSS="--enable-cross-compile --target-os=mingw32 --arch=x86_64 --cross-prefix=$T- --cc=$T-gcc --ar=$T-ar --ranlib=$T-ranlib --nm=$T-nm --strip=true --enable-w32threads"
CMAKE_CROSS="-DCMAKE_SYSTEM_NAME=Windows -DCMAKE_SYSTEM_PROCESSOR=x86_64 -DCMAKE_C_COMPILER=$T-gcc -DCMAKE_CXX_COMPILER=$T-g++ -DCMAKE_AR=$(command -v $T-ar) -DCMAKE_RANLIB=$(command -v $T-ranlib) -DCMAKE_RC_COMPILER=$T-windres"
CC=$T-gcc
AR=$T-ar
export FFMPEG_CROSS CMAKE_CROSS CC AR
sh "$ROOT/deps/build.sh" "$OUT"
unset FFMPEG_CROSS CMAKE_CROSS AR

# The icon goes into the exe as a resource: windres makes a .syso object,
# which go build links in by itself. The _windows suffix keeps it out of
# every other build; it is ignored by git and removed again afterwards.
cd "$ROOT/cmd/multiplayer"
$T-windres -i multiplayer.rc -O coff -o multiplayer_windows.syso
trap 'rm -f "$ROOT/cmd/multiplayer/multiplayer_windows.syso"' EXIT

mkdir -p "$ROOT/.gotmp" "$ROOT/dist"
cd "$ROOT"
# With seconds, like tools/install-dev.sh: two test builds a minute apart
# must still be told apart by the self-update.
version=$(date +%Y-%m-%d.%H%M%S)
# The signing tool runs here, so it is built for this machine, not Windows.
# Its key ($MP_UPDATE_KEY, else ~/.config/multiplayer/update.key) gives the
# public half linked into the exe; without one the exe has self-update off.
rm -f "$ROOT/dist/MultiPlayer.exe.sig"
GOOS= GOARCH= CGO_ENABLED=0 GOTMPDIR="$ROOT/.gotmp" \
	go build -buildvcs=false -o "$ROOT/.gotmp/sign-update" ./tools/sign-update
pub=$("$ROOT/.gotmp/sign-update" -pub 2>/dev/null || true)
# nixpkgs' pkg-config wrapper replaces PKG_CONFIG_PATH with the variable
# named after the host platform whenever that one is set, as it is in a
# nix-shell with packages for two platforms: both get the path.
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=$T-gcc \
	PKG_CONFIG_PATH="$OUT/lib/pkgconfig" \
	PKG_CONFIG_PATH_x86_64_unknown_linux_gnu="$OUT/lib/pkgconfig" \
	GOTMPDIR="$ROOT/.gotmp" \
	go build -trimpath -buildvcs=false \
	-ldflags "$GUI -s -w -X main.version=$version -X multiplayer/internal/update.PubKey=$pub -extldflags=-static" \
	-o "$ROOT/dist/MultiPlayer.exe" ./cmd/multiplayer
echo "built $ROOT/dist/MultiPlayer.exe (version $version)"

# Signed for the self-update (internal/update), as tools/build-linux.sh
# signs the Linux programs: a Windows player takes a newer MultiPlayer.exe
# from another only with a signature made with the key.
if [ -n "$pub" ] && "$ROOT/.gotmp/sign-update" -arch windows-amd64 "$ROOT/dist/MultiPlayer.exe" "$version"; then
	:
else
	echo "warning: not signed (no key?) - self-update is off in this program" >&2
fi
