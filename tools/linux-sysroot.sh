#!/bin/sh
# Build the sysroot for the Linux cross build: the headers and shared
# libraries Fyne (GLFW: X11, Wayland, GL) and oto (ALSA) link against. For
# amd64 they come from Debian 11 - the oldest glibc (2.31) the binary should
# still run on. For the Raspberry Pi (arm64) they come from Debian 12, glibc
# 2.36: Raspberry Pi OS is Debian 12 or 13.
#
#   MP_ARCH=amd64|arm64 tools/linux-sysroot.sh SYSROOT
#
# Called by build-linux.ps1 under MSYS2. Windows has no symlinks, so the
# unversioned libX11.so and friends the linker looks for become copies of the
# versioned file. Runs only what is missing.
set -eu

SYSROOT="$(mkdir -p "${1:?usage: linux-sysroot.sh SYSROOT}" && cd "$1" && pwd)"
[ -f "$SYSROOT/.complete" ] && exit 0

case "${MP_ARCH:-amd64}" in
	amd64) DEBARCH=amd64 TRIPLET=x86_64-linux-gnu BASE=bullseye ;;
	arm64) DEBARCH=arm64 TRIPLET=aarch64-linux-gnu BASE=bookworm ;;
	*) echo "unknown MP_ARCH: ${MP_ARCH}" >&2; exit 1 ;;
esac

MIRROR=https://deb.debian.org/debian
DL="$SYSROOT/.debs"
mkdir -p "$DL"
cd "$DL"
: >list.txt

# want DIST PACKAGE...: look the packages up in that release's index and add
# their files to list.txt.
want() {
	dist="$1"
	shift
	[ -f "Packages.$dist" ] || {
		curl -fsSL -o "Packages.$dist.xz" "$MIRROR/dists/$dist/main/binary-$DEBARCH/Packages.xz"
		xz -dk "Packages.$dist.xz"
	}
	for p in "$@"; do
		f=$(awk -v p="$p" 'BEGIN{RS="";FS="\n"} $1=="Package: " p {for(i=1;i<=NF;i++) if($i ~ /^Filename: /) {sub(/^Filename: /,"",$i); print $i; exit}}' "Packages.$dist")
		[ -n "$f" ] || { echo "no such package in Debian $dist: $p" >&2; exit 1; }
		echo "$f" >>list.txt
	done
}

# Runtime libraries (what the binary links to) and -dev packages (headers).
want $BASE libx11-6 libxcursor1 libxrandr2 libxinerama1 libxi6 libxxf86vm1 \
	libxext6 libxrender1 libxfixes3 libxcb1 libxau6 libxdmcp6 libgl1 libglx0 \
	libglvnd0 libegl1 libxkbcommon0 libasound2 libbsd0 libmd0 \
	libx11-dev x11proto-dev libxcursor-dev libxrandr-dev libxinerama-dev \
	libxi-dev libxxf86vm-dev libxext-dev libxrender-dev libxfixes-dev \
	libxcb1-dev libxau-dev libxdmcp-dev libxkbcommon-dev \
	libgl-dev libglx-dev libegl-dev libglvnd-dev libasound2-dev

# Wayland from Debian 12: the protocol headers GLFW ships are generated for
# libwayland 1.20 or newer (WL_MARSHAL_FLAG_DESTROY), which Debian 11 lacks.
# The binary then needs that libwayland at run time, which every desktop of
# the last few years has.
want bookworm libwayland-client0 libwayland-cursor0 libwayland-egl1 \
	libwayland-server0 libwayland-dev libffi8

xargs -P8 -I{} curl -fsSL -O "$MIRROR/{}" <list.txt

# A .deb is an ar archive; its data.tar.xz holds the files. zig ar reads it,
# so nothing beyond Zig and MSYS2's tar is needed. tar complains about the
# symlinks it cannot create on Windows and exits with 2: ignored, the real
# files are all there.
mkdir -p x
cd x
for d in ../*.deb; do
	rm -f data.tar.*
	"${ZIG:?ZIG is not set}" ar x "$d"
	tar -xf data.tar.xz -C "$SYSROOT" 2>/dev/null || true
done
cd ..

L="$SYSROOT/usr/lib/$TRIPLET"
for f in "$L"/lib*.so.[0-9]; do
	base="${f%.so.*}"
	[ -e "$base.so" ] || cp "$f" "$base.so"
done

# The dev packages put architecture-specific headers in a subdirectory the
# compiler would only find with -isystem: flatten them.
if [ -d "$SYSROOT/usr/include/$TRIPLET" ]; then
	cp -rn "$SYSROOT/usr/include/$TRIPLET"/. "$SYSROOT/usr/include/"
fi

# glibc 2.32 dropped <sys/sysctl.h> but Zig's libc stubs still export
# sysctl(), so FFmpeg's configure finds the function and libavutil/cpu.c then
# includes the header. Its only uses sit behind HW_NCPU macros that Linux
# does not have, so an empty header is all it needs.
mkdir -p "$SYSROOT/usr/include/sys"
[ -e "$SYSROOT/usr/include/sys/sysctl.h" ] ||
	echo '/* deliberately empty: see tools/linux-sysroot.sh */' >"$SYSROOT/usr/include/sys/sysctl.h"

for need in usr/include/X11/Xlib.h usr/include/GL/gl.h usr/include/alsa/asoundlib.h \
	usr/include/wayland-client.h usr/include/xkbcommon/xkbcommon.h usr/lib/$TRIPLET/libX11.so; do
	[ -e "$SYSROOT/$need" ] || { echo "sysroot incomplete: $need is missing" >&2; exit 1; }
done
touch "$SYSROOT/.complete"
echo "sysroot ready in $SYSROOT"
