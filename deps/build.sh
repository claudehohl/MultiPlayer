#!/bin/sh
# Build the C libraries multiplayer links statically: FFmpeg (m4a: AAC, ALAC;
# ape, wma, mpc, aiff, tta, webm, mka) and libopusfile with libopus and libogg
# (.opus).
#
#   deps/build.sh PREFIX
#
# The binary then needs nothing from the system but GL, X11 and ALSA, which
# every desktop and the Pi have anyway. Each library is built with only what
# the player uses - FFmpeg with a handful of demuxers and decoders - so the static
# archives stay small and the build short.
#
# Runs only what is missing: a library whose .pc file is already in PREFIX is
# skipped. Point the Go build at the result with
#   PKG_CONFIG_PATH=PREFIX/lib/pkgconfig
# The two chains (FFmpeg, and ogg -> opus -> opusfile) build in parallel.
set -eu

PREFIX="$(mkdir -p "${1:?usage: deps/build.sh PREFIX}" && cd "$1" && pwd)"
WORK="$PREFIX/src"
# macOS has no nproc; tools/build-mac.sh runs this script there with the
# system's BSD tools, so everything below avoids GNU-only flags.
JOBS="${JOBS:-$(nproc 2>/dev/null || sysctl -n hw.ncpu)}"
# Cross-compiling (tools/build-linux.ps1 builds for Linux on Windows): the
# extra FFmpeg configure flags and CMake flags that name the target and its
# compiler. Empty for a native build. Split into words on purpose.
FFMPEG_CROSS="${FFMPEG_CROSS:-}"
CMAKE_CROSS="${CMAKE_CROSS:-}"
# Extra compiler flags for the files compiled by hand (opusfile), such as
# the target architecture of a Mac build. Split into words on purpose.
CC_FLAGS="${CC_FLAGS:-}"
# configure runs its test programs from TMPDIR; some systems forbid that in
# /tmp.
export TMPDIR="$WORK/tmp"
mkdir -p "$TMPDIR"

# Pinned versions. The checksums were taken from the downloads on 2026-09-25.
FFMPEG=ffmpeg-7.1.1
FFMPEG_SHA=733984395e0dbbe5c046abda2dc49a5544e7e0e1e2366bba849222ae9e3a03b1
OGG=libogg-1.3.5
OGG_SHA=c4d91be36fc8e54deae7575241e03f4211eb102afb3fc0775fbbc1b740016705
OPUS=opus-1.5.2
OPUS_SHA=65c1d2f78b9f2fb20082c38cbe47c951ad5839345876e46941612ee87f9a7ce1
OPUSFILE=opusfile-0.12
OPUSFILE_SHA=118d8601c12dd6a44f52423e68ca9083cc9f2bfe72da7a8c1acb22a80ae3550b

export PKG_CONFIG_PATH="$PREFIX/lib/pkgconfig"

# fetch URL SHA: download into WORK, check it and unpack it.
fetch() {
	file="$WORK/$(basename "$1")"
	[ -f "$file" ] || curl -fsSL -o "$file" "$1"
	# macOS has shasum instead of sha256sum.
	if command -v sha256sum >/dev/null 2>&1; then
		echo "$2  $file" | sha256sum -c --quiet -
	else
		echo "$2  $file" | shasum -a 256 -c - >/dev/null
	fi
	tar -C "$WORK" -xf "$file"
}

have() { [ -f "$PREFIX/lib/pkgconfig/$1.pc" ]; }

# cmake_lib DIR FLAGS...: configure, build and install a CMake project.
# CMake rather than the autotools the tarballs also carry: libtool breaks on
# a space in the install path, and the project directory has one.
cmake_lib() {
	dir="$1"
	shift
	cmake -S "$WORK/$dir" -B "$WORK/$dir/build" -DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX="$PREFIX" -DCMAKE_INSTALL_LIBDIR=lib \
		-DBUILD_SHARED_LIBS=OFF -DCMAKE_POSITION_INDEPENDENT_CODE=ON \
		-DCMAKE_POLICY_VERSION_MINIMUM=3.5 $CMAKE_CROSS "$@"
	cmake --build "$WORK/$dir/build" -j "$JOBS"
	cmake --install "$WORK/$dir/build"
}

# What FFmpeg is built with: the MP4 demuxer (m4a is MP4) with AAC and ALAC,
# Monkey's Audio (.ape), WMA in ASF (.wma), Musepack SV7 and SV8 (.mpc), AIFF
# with the kinds of PCM it holds, True Audio (.tta), Matroska (.mka, .webm)
# with whatever the other decoders know, and the resampler. For internet radio
# also MP3, raw AAC (ADTS) and Ogg with Vorbis, Opus or FLAC - the stream is
# fetched in Go (internal/audio/live.go) and only decoded here. No network, no
# programs, no x86 assembly (it would need nasm, and everything decodes fast
# enough without it).
#
# The file protocol is there although Go does the reading: without it, FFmpeg
# takes every MP4 for one from a network and enlarges its read buffer to span
# tracks that lie apart. An audiobook with chapters then read 16 MB to open.
FFMPEG_FEATURES="--enable-demuxer=mov,ape,asf,mpc,mpc8,mp3,aac,ogg,aiff,tta,matroska
	--enable-decoder=aac,aac_fixed,alac,ape,wmav1,wmav2,wmapro,wmalossless,mpc7,mpc8,mp3float,vorbis,opus,flac,tta,pcm_s8,pcm_s16be,pcm_s16le,pcm_s24be,pcm_s24le,pcm_s32be,pcm_s32le,pcm_f32be,pcm_f32le,pcm_f64be
	--enable-parser=aac,mpegaudio,vorbis,opus,flac --enable-protocol=file --enable-swresample"

ffmpeg() {
	# The features are stamped next to the libraries: a change to them
	# builds FFmpeg again instead of keeping the old one.
	stamp="$PREFIX/lib/ffmpeg.features"
	have libavformat && [ "$(cat "$stamp" 2>/dev/null)" = "$FFMPEG_FEATURES" ] && return
	rm -rf "$WORK/$FFMPEG"
	fetch "https://ffmpeg.org/releases/$FFMPEG.tar.xz" "$FFMPEG_SHA"
	# FFmpeg's configure and Makefiles cannot handle a space in a path (the
	# project directory has one), so everything is relative to the source
	# directory, and the .pc files get the real prefix afterwards.
	# FFMPEG_FEATURES is split into its flags on purpose.
	# shellcheck disable=SC2086
	(cd "$WORK/$FFMPEG" && mkdir -p tmp && TMPDIR=tmp ./configure --prefix=../.. \
		--enable-static --disable-shared --enable-pic \
		--disable-everything --disable-programs --disable-doc \
		--disable-network --disable-autodetect --disable-x86asm \
		--disable-avdevice --disable-avfilter --disable-swscale \
		$FFMPEG_CROSS $FFMPEG_FEATURES &&
		TMPDIR=tmp make -j"$JOBS" && make install) &&
		printf '%s' "$FFMPEG_FEATURES" >"$stamp"
}

opus() {
	if ! have ogg; then
		fetch "https://downloads.xiph.org/releases/ogg/$OGG.tar.xz" "$OGG_SHA"
		cmake_lib "$OGG" -DINSTALL_DOCS=OFF -DBUILD_TESTING=OFF
	fi
	if ! have opus; then
		fetch "https://downloads.xiph.org/releases/opus/$OPUS.tar.gz" "$OPUS_SHA"
		cmake_lib "$OPUS" -DOPUS_BUILD_PROGRAMS=OFF -DOPUS_BUILD_TESTING=OFF
	fi
	if ! have opusfile; then
		fetch "https://downloads.xiph.org/releases/opus/$OPUSFILE.tar.gz" "$OPUSFILE_SHA"
		# This release has no CMake build, and the library is four files:
		# compiled by hand, without the HTTP part.
		d="$WORK/$OPUSFILE"
		for f in info internal opusfile stream; do
			# shellcheck disable=SC2086
			"${CC:-cc}" $CC_FLAGS -O2 -fPIC -I"$d/include" -I"$PREFIX/include" -I"$PREFIX/include/opus" \
				-c "$d/src/$f.c" -o "$d/src/$f.o"
		done
		"${AR:-ar}" rcs "$PREFIX/lib/libopusfile.a" "$d"/src/*.o
		mkdir -p "$PREFIX/include/opus"
		cp "$d/include/opusfile.h" "$PREFIX/include/opus/"
		cat >"$PREFIX/lib/pkgconfig/opusfile.pc" <<PC
prefix=$PREFIX
Name: opusfile
Description: High-level Opus decoding library
Version: ${OPUSFILE#opusfile-}
Requires: ogg opus
Libs: -L\${prefix}/lib -lopusfile
Cflags: -I\${prefix}/include/opus
PC
	fi
}

ffmpeg >"$WORK/ffmpeg.log" 2>&1 &
F=$!
opus >"$WORK/opus.log" 2>&1 &
O=$!
fail=0
wait $F || { echo "FFmpeg failed, see $WORK/ffmpeg.log" >&2; fail=1; }
wait $O || { echo "opus failed, see $WORK/opus.log" >&2; fail=1; }
[ $fail = 0 ] || exit 1

# Every .pc file names its paths through ${prefix}, and prefix is absolute
# with its spaces escaped: FFmpeg writes them relative, CMake writes them
# out in full and unescaped, which makes pkg-config (and cgo) split the path
# in two.
# Through a new file rather than sed -i, which BSD sed (macOS) reads
# differently. One backslash before each space.
esc=$(printf '%s' "$PREFIX" | sed 's/ /\\ /g')
for pc in "$PREFIX"/lib/pkgconfig/*.pc; do
	{
		printf 'prefix=%s\n' "$esc"
		sed -e "/^prefix=/d" -e "s|$PREFIX|\${prefix}|g" -e "s|\.\./\.\.|\${prefix}|g" "$pc"
	} >"$pc.new"
	mv "$pc.new" "$pc"
done
echo "libraries ready in $PREFIX"
