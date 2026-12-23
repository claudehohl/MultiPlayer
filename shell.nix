# Development shell for NixOS.
#
# Fyne needs cgo plus the GL and X11 headers, and the audio output (oto) needs
# ALSA's. None of that is on the system PATH here, so every build and test runs
# inside this shell:
#
#   export PKG_CONFIG_PATH="$PWD/deps/out/lib/pkgconfig"   # FFmpeg and opus, deps/build.sh
#   nix-shell --run 'go run ./cmd/multiplayer -db ./dev.db'
#   nix-shell --run 'go test ./...'
{ pkgs ? import <nixpkgs> { } }:

pkgs.mkShell {
  packages = with pkgs; [
    go
    gcc
    pkg-config

    # GLFW, which Fyne's desktop driver is built on. GLFW 3.4 compiles its X11
    # and Wayland backends together, so the Wayland headers are needed even
    # for an X11 window.
    libGL
    libx11
    libxcursor
    libxrandr
    libxinerama
    libxi
    libxxf86vm
    libxext
    libxkbcommon
    wayland

    # oto, beep's speaker backend, talks to ALSA directly.
    alsa-lib

    # deps/build.sh builds FFmpeg (m4a) and libopusfile (.opus) to link
    # them statically; these are its tools.
    cmake
    gnumake
    curl
  ];

  CGO_ENABLED = "1";
}
