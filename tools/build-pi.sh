#!/bin/sh
# Build dist/multiplayer-linux-arm64, the Raspberry Pi's binary, on the NixOS dev
# machine: tools/build-linux.sh for arm64 (Debian 12 sysroot, -tags gles).
exec sh "$(dirname "$0")/build-linux.sh" arm64
