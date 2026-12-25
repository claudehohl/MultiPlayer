#!/bin/sh
# Build dist/MultiPlayer-mac.zip: MultiPlayer.app with one universal program
# that runs on Intel and Apple Silicon Macs alike. Runs on a Mac of either
# kind; there is no way to build it on Linux without Apple's SDK, which may
# only be used on Apple hardware. Without a Mac of your own,
# .github/workflows/macos.yml runs this script on one of GitHub's.
#
#   tools/build-mac.sh
#
# Needs the Xcode Command Line Tools (xcode-select --install), Go, cmake and
# pkg-config (brew install go cmake pkgconf).
#
# Three steps:
#  1. FFmpeg and libopusfile, once per architecture, into deps/mac-arm64 and
#     deps/mac-amd64. Apple's clang builds for both from either Mac
#     (-arch), so both go through the cross hooks of deps/build.sh, side by
#     side. Only once: the script skips what is already there.
#  2. go build for darwin/arm64 and darwin/amd64, also side by side, and
#     lipo joins the two into one program.
#  3. The bundle: Info.plist, the icon, an ad-hoc signature, zipped with
#     ditto (zip would drop what the bundle needs).
#
# Not signed with an Apple Developer ID and not notarized: macOS refuses
# the first start of the downloaded app. See docs/building.md for how to let
# it run anyway.
#
# The update signing key is not linked in, so the self-update is off (it
# is off on macOS by default too, see -self-update in main.go): it would
# replace the program inside the bundle, which breaks the bundle's
# signature, and a Mac then refuses to start it.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

[ "$(uname -s)" = Darwin ] || { echo "tools/build-mac.sh runs on macOS only" >&2; exit 1; }
for t in go cmake pkg-config clang lipo codesign sips iconutil ditto; do
	command -v $t >/dev/null 2>&1 || { echo "$t is missing (see the top of this script)" >&2; exit 1; }
done

# The oldest macOS the program starts on. Go 1.26 needs macOS 12 Monterey
# itself, so going lower gains nothing. clang, CMake and Go's linker all
# read this variable, so the C libraries and the program agree.
MIN=12.0
export MACOSX_DEPLOYMENT_TARGET=$MIN

# Two library builds side by side, each with its own two chains: half the
# cores each.
cores=$(sysctl -n hw.ncpu)
JOBS=$((cores / 2 > 0 ? cores / 2 : 1))
export JOBS

# deps GOARCH CLANGARCH FFMPEGARCH: the C libraries for one architecture.
# --disable-asm: FFmpeg's assembly would need its own assembler flags when
# cross-compiling, and audio decodes fast enough without it (the Linux
# builds go without x86 assembly as well). Each -arch word goes as its own
# --extra-cflags, because the flags are split into words.
deps() {
	FFMPEG_CROSS="--enable-cross-compile --target-os=darwin --arch=$3 --disable-asm
		--extra-cflags=-arch --extra-cflags=$2 --extra-ldflags=-arch --extra-ldflags=$2"
	CMAKE_CROSS="-DCMAKE_OSX_ARCHITECTURES=$2 -DCMAKE_OSX_DEPLOYMENT_TARGET=$MIN"
	CC_FLAGS="-arch $2"
	FFMPEG_CROSS="$FFMPEG_CROSS" CMAKE_CROSS="$CMAKE_CROSS" CC_FLAGS="$CC_FLAGS" \
		sh "$ROOT/deps/build.sh" "$ROOT/deps/mac-$1"
}

echo "== C libraries"
deps arm64 arm64 aarch64 &
A=$!
deps amd64 x86_64 x86_64 &
I=$!
fail=0
wait $A || fail=1
wait $I || fail=1
[ $fail = 0 ] || { echo "a library build failed, see deps/mac-*/src/*.log" >&2; exit 1; }

# The release number for the bundle (Finder shows it); the program itself
# carries the date stamp of its build, as on Linux and Windows.
toml="$ROOT/cmd/multiplayer/FyneApp.toml"
release=$(sed -n 's/^Version = "\(.*\)"/\1/p' "$toml")
build=$(sed -n 's/^Build = \([0-9]*\)/\1/p' "$toml")
version=$(date +%Y-%m-%d.%H%M%S)

# goprog GOARCH CLANGARCH: the program for one architecture. Go splits CC
# into words, so the -arch goes with it.
goprog() {
	GOOS=darwin GOARCH=$1 CGO_ENABLED=1 CC="clang -arch $2" \
		PKG_CONFIG_PATH="$ROOT/deps/mac-$1/lib/pkgconfig" \
		GOTMPDIR="$ROOT/.gotmp" \
		go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.version=$version" \
		-o "$ROOT/.gotmp/multiplayer-darwin-$1" ./cmd/multiplayer
}

echo "== program $version"
mkdir -p "$ROOT/.gotmp" "$ROOT/dist"
cd "$ROOT"
goprog arm64 arm64 &
A=$!
goprog amd64 x86_64 &
I=$!
fail=0
wait $A || fail=1
wait $I || fail=1
[ $fail = 0 ] || exit 1

echo "== MultiPlayer.app"
APP="$ROOT/dist/MultiPlayer.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
lipo -create -output "$APP/Contents/MacOS/multiplayer" \
	"$ROOT/.gotmp/multiplayer-darwin-arm64" "$ROOT/.gotmp/multiplayer-darwin-amd64"
rm -f "$ROOT/.gotmp/multiplayer-darwin-arm64" "$ROOT/.gotmp/multiplayer-darwin-amd64"

# The icon: an .icns from Icon.png (512x512) at the sizes the Finder asks
# for. 1024 (512@2x) is left out: it would only be the 512 blown up.
set_dir="$ROOT/.gotmp/icon.iconset"
rm -rf "$set_dir"
mkdir -p "$set_dir"
for s in 16 32 128 256 512; do
	sips -z $s $s "$ROOT/cmd/multiplayer/Icon.png" --out "$set_dir/icon_${s}x${s}.png" >/dev/null
	[ $s = 512 ] || sips -z $((s * 2)) $((s * 2)) "$ROOT/cmd/multiplayer/Icon.png" \
		--out "$set_dir/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns -o "$APP/Contents/Resources/icon.icns" "$set_dir"
rm -rf "$set_dir"

# NSLocalNetworkUsageDescription: since macOS 15 a program has to ask before
# it talks to other machines on the local network, and the players find
# each other there (multicast on UDP 47100, HTTP between them). The text is
# what the question shows.
cat >"$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>MultiPlayer</string>
	<key>CFBundleDisplayName</key>
	<string>MultiPlayer</string>
	<key>CFBundleIdentifier</key>
	<string>ch.multiplayer</string>
	<key>CFBundleExecutable</key>
	<string>multiplayer</string>
	<key>CFBundleIconFile</key>
	<string>icon</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>$release</string>
	<key>CFBundleVersion</key>
	<string>$build</string>
	<key>LSMinimumSystemVersion</key>
	<string>$MIN</string>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.music</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSLocalNetworkUsageDescription</key>
	<string>MultiPlayer finds the other players on this network and plays music together with them.</string>
</dict>
</plist>
PLIST

# Ad-hoc ("-"): no certificate, but Apple Silicon starts no program without
# any signature, and the bundle is signed as a whole after the Info.plist
# and icon are in it.
codesign --force --sign - "$APP"

ZIP="$ROOT/dist/MultiPlayer-mac.zip"
rm -f "$ZIP"
ditto -c -k --keepParent "$APP" "$ZIP"
echo "built $ZIP (version $version, release $release build $build, macOS $MIN or later)"
lipo -archs "$APP/Contents/MacOS/multiplayer"
