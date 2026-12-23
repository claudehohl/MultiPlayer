# CLAUDE.md

MultiPlayer is a music player for a touch screen – first of all a Raspberry
Pi in a kitchen, replacing Kodi – that also runs on Linux and Windows
desktops and on Android. Go + Fyne, one binary per platform.

## Where things are explained

* `docs/architecture.md` – layout of the code and how playback, the network,
  virtual players, the self-update and Android work, with the Fyne and cgo
  pitfalls met so far. **Read the section of the area you change first, and
  the comments in the files it names**; most rules were learned the hard way,
  and the reasons stand in the code.
* `docs/building.md` – every build script, the signing key, releases, test
  setups with several players.
* `docs/self-update.md`, `docs/usage.md`, `docs/raspberry-pi.md` – for users.
* `CLAUDE.local.md` (not in git, may be missing) – notes on the developer's
  own machines.

When behaviour changes, update the matching doc in the same change.

## Conventions

* Code, comments, identifiers, logs and docs: English. The interface is
  labelled in English.
* Comments explain *why*, at length where the reason is not obvious.
* The user commits. Never commit on your own.
* Never put secrets into the repository: the self-update signing key lives
  outside it (`tools/sign-update`).

## Commands

Everything cgo runs inside `nix-shell` (see `shell.nix`). FFmpeg and
libopusfile are linked statically from `deps/out`, built once by
`deps/build.sh deps/out`. Every Go build needs
`PKG_CONFIG_PATH="$PWD/deps/out/lib/pkgconfig"` in front of the existing
path, or cgo finds nothing.

```sh
nix-shell --run 'deps/build.sh deps/out'     # once
nix-shell --run 'go test ./internal/...'
tools/install-dev.sh                         # build, stamp, sign, install into ~/go/bin
```

The first Fyne build takes minutes (GLFW is one big C translation unit);
the build cache makes later ones take seconds. Log long runs to a file once
and grep it instead of re-running.

To look at the interface without touching anyone's desktop, run a virtual X
server on TCP (Xvfb, `-nolisten unix -listen tcp -ac`), start the app with
`DISPLAY=127.0.0.1:N -no-audio -multicast=false -db test.db` (a window
unless `-fullscreen`), drive it with `xdotool` and take screenshots with
ImageMagick's `import -window root`. Never `pkill multiplayer`: the user may
be running their own instance – stop only the PID you started.
`TestPlayingFitsThePi` checks the Playing tab against the Pi's 800x480.
