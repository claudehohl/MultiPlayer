# Building MultiPlayer

MultiPlayer is one Go program with a [Fyne](https://fyne.io) interface. It
needs cgo: Fyne for OpenGL, X11/Wayland and ALSA, and two C libraries linked
in statically – FFmpeg (M4A, APE, WMA, MPC, Ogg) and libopusfile (Opus) – so
the program runs on any Linux without further libraries.

Every target but macOS can be built on one Linux machine (the scripts use
Nix), and the Windows and Linux programs also on Windows. The Mac app is
built on a Mac, or on one of GitHub's.

| Target | On Linux (Nix) | On Windows | Result |
|---|---|---|---|
| this machine, for development | `tools/install-dev.sh` | – | `~/go/bin/multiplayer` |
| Linux desktop (amd64) | `tools/build-linux.sh` | `tools\build-linux.ps1` | `dist/multiplayer-linux-amd64` |
| Raspberry Pi (arm64) | `tools/build-pi.sh` | `tools\build-linux.ps1 -Arch arm64` | `dist/multiplayer-linux-arm64` |
| Windows | `tools/build-exe.sh` | `tools\build-exe.ps1` | `dist/MultiPlayer.exe` |
| Android (arm64) | `tools/build-android.sh` | – | `dist/MultiPlayer.apk` |
| macOS (Intel and Apple Silicon) | – (on a Mac: `tools/build-mac.sh`) | – | `dist/MultiPlayer-mac.zip` |

Each script builds FFmpeg and libopusfile once for its target (a few
minutes) and keeps them: `deps/out`, `deps/linux-ARCH`, `deps/out-windows`,
`deps/out-android`, `deps/mac-arm64` and `deps/mac-amd64` (all ignored by
git). The first Fyne build also takes
minutes, because GLFW is one large C file; later builds take seconds.

## Linux with Nix

`shell.nix` brings Go, a C compiler and the GL, X11 and ALSA headers.

```sh
nix-shell --run 'deps/build.sh deps/out'        # once: FFmpeg and opus
export PKG_CONFIG_PATH="$PWD/deps/out/lib/pkgconfig"
nix-shell --run 'go build -o bin/multiplayer ./cmd/multiplayer'
./bin/multiplayer -db ./dev.db              # with sound, in a window
./bin/multiplayer -db ./dev.db -no-audio    # silent
nix-shell --run 'go test ./...'
```

Every Go build needs `PKG_CONFIG_PATH` pointing at `deps/out`, or cgo finds
nothing. `tools/install-dev.sh` does all of this, stamps a version, signs the
program and installs it into `~/go/bin` (see [self-update](self-update.md)).

A plain `go build` has version `dev` and no signing key: it takes no part in
the self-update.

## Linux and Pi programs

`tools/build-linux.sh [amd64|arm64]` (`build-pi.sh` is `arm64`) uses Zig as
the C cross compiler, through `tools/zigcc`, against a Debian sysroot fetched
by `tools/linux-sysroot.sh`. Even amd64 goes this way: a program linked with
Nix's own gcc would ask for the Nix store's loader and run nowhere else. The
result needs only glibc 2.28 (arm64: 2.36), libGL, libasound and
libwayland-client. The Pi build uses `-tags gles`.

## Windows program

`tools/build-exe.sh` builds `dist/MultiPlayer.exe` without Windows, with
MinGW from `pkgsCross.mingwW64`, linked `-static`, with the icon as a
resource. The exe imports only system DLLs. `-console` keeps a console
window for the log.

On Windows itself:

```powershell
tools\setup-windows.ps1        # once: Go and MSYS2 (gcc, pkgconf, cmake, make)
tools\build-exe.ps1            # -> dist\MultiPlayer.exe
tools\build-exe.ps1 -Console   # with a console window for the log
tools\build-linux.ps1          # -> dist\multiplayer-linux-amd64 (Zig, -Zig <path to zig.exe>)
tools\build-linux.ps1 -Arch arm64
```

The scripts copy the sources to `%LOCALAPPDATA%` and build there: FFmpeg's
configure cannot work on a `\\server\` path. Windows PowerShell 5.1 drops
double quotes in arguments to native programs, so the scripts avoid them.
Start a script with `powershell -ExecutionPolicy Bypass -File "<full path>"`
when the execution policy is locked.

Pitfalls met on the way, should you change these scripts:

- CMake must be given MinGW's `g++` too: libogg enables C++ and otherwise
  links its test with the host's compiler.
- Nix's pkg-config wrapper replaces `PKG_CONFIG_PATH` with
  `PKG_CONFIG_PATH_x86_64_unknown_linux_gnu`, so the scripts set both.
- cgo asks pkg-config for `gl`, `alsa` and `wayland-client`; the Linux cross
  build writes stub `.pc` files that only answer `-l`.
- FFmpeg's configure finds `sysctl()` in Zig's libc stubs and then includes
  `<sys/sysctl.h>`, which glibc dropped: the sysroot carries an empty one.
- `deps/build.sh` uses CMake rather than autotools: libtool breaks on a
  space in the project path.

## macOS app

Not tested on a Mac yet.

`tools/build-mac.sh` builds `dist/MultiPlayer-mac.zip` with
`MultiPlayer.app` in it. Its program is universal: one file for Intel and
Apple Silicon Macs, macOS 12 or later. It runs on a Mac of either kind and
needs the Xcode Command Line Tools, Go, cmake and pkg-config. There is no
way to build it on Linux: Fyne needs Apple's SDK, which may only be used on
Apple hardware.

Without a Mac, GitHub builds it (`.github/workflows/macos.yml`):

- by itself for every published release: it builds the release's tag and
  adds `MultiPlayer-mac.zip` to the release, some 15 minutes after
  `tools/release.sh` has finished;
- by hand for trying: Actions → macOS → Run workflow, or
  `gh workflow run macos.yml` (the workflow file has to be on GitHub's
  `main` for that). This builds `main` and touches no release.

Either way the zip is also in the run's artifacts for 30 days, wrapped in
a zip of GitHub's.

The app is signed ad hoc only (no Apple Developer ID, not notarized), so
macOS refuses the first start of a downloaded copy. To let it run, either:

- try to open it once, then System Settings → Privacy & Security → "Open
  Anyway", or
- in a terminal: `xattr -dr com.apple.quarantine MultiPlayer.app`.

To see the log while testing, start it from a terminal:
`MultiPlayer.app/Contents/MacOS/multiplayer`. It also goes to
`~/Library/Application Support/multiplayer/multiplayer.log`, next to the
database. The app has no update signing key and no self-update (see
[architecture](architecture.md#macos)).

## Android

`tools/build-android.sh` enters `android.nix` (Android SDK and NDK, several
GB), builds FFmpeg and opus for Android API 21 into `deps/out-android`, and
packs the program with `fyne package` in `cmd/multiplayer`. It reads
`FyneApp.toml` and raises its `Build` after every package. The manifest is
written from `deploy/android/` (Fyne's own plus the permission to install
updates). The APK is signed with gomobile's test key.

Install it with `adb install dist/MultiPlayer.apk`, or from a release. The
log goes to logcat: `adb logcat -s multiplayer`.

## Signing key

Players take a new program from each other only with an Ed25519 signature
(see [self-update](self-update.md)). The private key is never in the
repository. `tools/sign-update` reads it from, in this order:

1. `-key FILE`
2. `$MP_UPDATE_KEY`
3. `multiplayer/update.key` in the user's config folder: `~/.config` on
   Linux, `%APPDATA%` on Windows, `~/Library/Application Support` on macOS.

```sh
go build -o bin/sign-update ./tools/sign-update
bin/sign-update -genkey     # once: make your key
bin/sign-update -pub        # its public half
```

The build scripts link the public half into the program
(`-X multiplayer/internal/update.PubKey=…`) and sign the result. Without a
key they warn and build a program with self-update off. Keep the key safe:
a new key means putting every player's program on by hand once more.

## Release

`tools/release.sh TAG` publishes what is in `dist/` as a GitHub release: the
APK, the Pi, Linux and Windows programs with their `.sig` files, and
`MultiPlayer.json`, which the Android app reads to offer an update. It
builds nothing and needs `gh`, logged in. The Mac app is not among them:
GitHub builds it once the release is published and adds it some 15
minutes later (see [macOS app](#macos-app)).

```sh
tools/build-android.sh && tools/build-pi.sh && tools/build-linux.sh && tools/build-exe.sh
git tag -a v1.0.0 -m "MultiPlayer 1.0.0" && git push origin main v1.0.0
tools/release.sh v1.0.0 dist/RELEASE-NOTES.md
```

The tag has to be on GitHub first: `release.sh` refuses to go on without it,
so that the release points at the commit that was built. The notes file is
optional (without it GitHub lists the commits since the last release); keep
it in `dist/`, out of git.

Releases are numbered `vMAJOR.MINOR.PATCH`. The same number goes into
`Version` in `cmd/multiplayer/FyneApp.toml` before the build: Android shows
it, but compares only `Build`. The Pi, Linux and Windows programs keep the
date stamp of their build as their version: the self-update compares those
stamps as text (`update.Newer`), so a "1.0.0" there would stop it.

## Testing several players on one machine

- `tools/vtest DIR MUSIC` makes three test databases A, B, C (ports
  47101–47103, each knowing the others by address, all in a virtual player
  "Party").
- Test instances need `-multicast=false`, or they announce themselves to
  every player in the house.
- `-record FILE.wav` writes the engine's output (and `FILE.wav.start`, the
  time of its first sample); `tools/synccheck A.wav B.wav …` measures the
  offsets between players in ms.
- `-clock-skew` and `-clock-drift` fake a clock offset, since instances on
  one machine share its clock.
- Freeze a test player with `kill -STOP`, thaw it with `kill -CONT`.

## README screenshots

`tools/screenshots/make.sh WORK` takes the pictures in `media/` again: it
makes a small made-up library, starts three test players from `tools/vtest`
on virtual X servers (Kitchen at the Pi's 800x480), taps through the
interface with xdotool and writes the PNGs into WORK. A local test station
(`station.py`) gives the radio picture a name and a title. The taps are
fixed pixel positions: after a layout change, look at the pictures and
correct them in the script. The comment at its top lists what it needs.

## Debugging a running player

- `GET /api/debug/log` serves the last 2 MB of the log (Windows, where there
  is no console), `GET /api/debug/stacks` every goroutine's stack.
- `GET /api/virtual/{id}/member` shows how a player stands in a virtual
  player.
- A crash leaves `crash.txt` next to the database; the next start logs it
  and keeps it as `crash.txt.last`.
