#!/bin/sh
# Build the Android package dist/MultiPlayer.apk (arm64) - the same program as on
# the desktop, packed by `fyne package`. Run from anywhere on the NixOS dev
# machine; it enters android.nix itself:
#
#   tools/build-android.sh
#
# Two steps:
#  1. FFmpeg and libopusfile for Android into deps/out-android, with the
#     NDK's clang, through the cross hooks of deps/build.sh. Only once: the
#     script skips what is already there.
#  2. fyne package in cmd/multiplayer (it reads FyneApp.toml there and raises
#     its Build number after every package, so the toml always holds the
#     next one).
#
# The app needs its own manifest (deploy/android/AndroidManifest.xml: the
# permission to install its updates). Fyne copies such a manifest as it is,
# so version and build number go in here, from FyneApp.toml, just before
# the package.
#
# The APK is signed with gomobile's test key, as Todo-Calendar's is.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

if [ -z "${ANDROID_NDK_HOME:-}" ]; then
	exec nix-shell "$ROOT/android.nix" --run "sh '$ROOT/tools/build-android.sh'"
fi

# API 21 is the lowest the NDK offers for arm64, and the level fyne package
# compiles the Go side with (it takes the first clang it finds from its
# minimum of 15 upwards). The libraries must not be newer than that.
API=21
BIN="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin"
CC="$BIN/aarch64-linux-android$API-clang"
AR="$BIN/llvm-ar"
RANLIB="$BIN/llvm-ranlib"
NM="$BIN/llvm-nm"
OUT="$ROOT/deps/out-android"

FFMPEG_CROSS="--enable-cross-compile --target-os=android --arch=aarch64 --cc=$CC --ar=$AR --ranlib=$RANLIB --nm=$NM --strip=true"
CMAKE_CROSS="-DCMAKE_TOOLCHAIN_FILE=$ANDROID_NDK_HOME/build/cmake/android.toolchain.cmake -DANDROID_ABI=arm64-v8a -DANDROID_PLATFORM=$API"
export FFMPEG_CROSS CMAKE_CROSS CC AR
sh "$ROOT/deps/build.sh" "$OUT"
unset CC AR

TOML="$ROOT/cmd/multiplayer/FyneApp.toml"
MANIFEST="$ROOT/cmd/multiplayer/AndroidManifest.xml"
VERSION=$(sed -n 's/^Version *= *"\(.*\)"/\1/p' "$TOML")
BUILD=$(sed -n 's/^Build *= *\([0-9]*\)/\1/p' "$TOML")
[ -n "$VERSION" ] && [ -n "$BUILD" ] || { echo "Version or Build missing in $TOML" >&2; exit 1; }
echo "== version $VERSION, build $BUILD"
trap 'rm -f "$MANIFEST"' EXIT
sed "s/@VERSION@/$VERSION/; s/@BUILD@/$BUILD/" "$ROOT/deploy/android/AndroidManifest.xml" > "$MANIFEST"

mkdir -p "$ROOT/.gotmp" "$ROOT/dist"
cd "$ROOT/cmd/multiplayer"
PKG_CONFIG_PATH="$OUT/lib/pkgconfig" GOTMPDIR="$ROOT/.gotmp" \
	fyne package -os android/arm64
mv "MultiPlayer.apk" "$ROOT/dist/MultiPlayer.apk"
echo "built $ROOT/dist/MultiPlayer.apk"
