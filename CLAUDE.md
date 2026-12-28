# CLAUDE.md

MultiPlayer is a music player for a touch screen. The main target is a
Raspberry Pi in a kitchen, where it replaces Kodi. It also runs on Linux,
Windows and macOS desktops and on Android. It uses Go and Fyne, with one binary per
platform.

## Where things are explained

* `docs/architecture.md`: the layout of the code. It explains playback, the
  network, virtual players, the self-update and Android. It also lists the Fyne
  and cgo pitfalls met so far. **Before you change an area, read its section and
  the comments in the files that it names.** Most rules come from real bugs, and
  the reasons are in the code.
* `docs/building.md`: every build script, the signing key, releases, and test
  setups with several players.
* `docs/self-update.md`, `docs/usage.md`, `docs/raspberry-pi.md`: for users.
* `CLAUDE.local.md`: notes on the developer's own machines. It is not in git and
  can be missing.

When you change behaviour, update the matching doc in the same change.

## Conventions

* Write code, comments, identifiers, logs and docs in English. The labels of the
  interface are also in English.
* Write docs in ASD-STE100 (Simplified Technical English). The feature list in the
  README is an exception.
* Explain the *why* in comments. If the reason is not obvious, explain it at
  length.
* The user commits. Never commit on your own.
* Never put secrets into the repository. The signing key of the self-update is
  outside it (`tools/sign-update`).

## Commands

Run everything that uses cgo inside `nix-shell` (see `shell.nix`). The build
links FFmpeg and libopusfile statically from `deps/out`. Build these libraries
once with `deps/build.sh deps/out`.

Every Go build needs `deps/out` in `PKG_CONFIG_PATH`. Without it, cgo does not
find the libraries. Export the variable before you start `nix-shell`. `nix-shell`
then adds its own paths after it. Each Bash call starts a new shell, so export the
variable in the same call. If you set the variable inside `nix-shell`, put
`deps/out` in front of the existing path. Do not replace the existing path.

```sh
nix-shell --run 'deps/build.sh deps/out'     # once
export PKG_CONFIG_PATH="$PWD/deps/out/lib/pkgconfig"
nix-shell --run 'go test ./internal/...'
tools/install-dev.sh                         # build, stamp, sign, install into ~/go/bin
```

The first Fyne build takes minutes, because GLFW is one big C translation unit.
Later builds take seconds, because they use the build cache. Write the output of
a long run to a file once. Then grep this file. Do not run the command again.

To look at the interface, do not use the desktop of the user. Do these steps:

1. Start a virtual X server on TCP (Xvfb, `-nolisten unix -listen tcp -ac`).
2. Start the app with
   `DISPLAY=127.0.0.1:N -no-audio -multicast=false -db test.db`. It opens a
   window. With `-fullscreen`, it fills the screen.
3. Control the app with `xdotool`.
4. Take screenshots with ImageMagick's `import -window root`.
5. Stop only the PID that you started. Never use `pkill multiplayer`, because the
   user can have their own instance running.

To take a screenshot of a Pi, you do not need a tool on it. Use python3 with
ctypes on libX11 (`XGetImage` of `:0`) over ssh.

`TestPlayingFitsThePi` checks the Playing tab against the 800x480 of the Pi.
