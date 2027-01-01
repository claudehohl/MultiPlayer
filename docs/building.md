# Building MultiPlayer

MultiPlayer is one Go program with a [Fyne](https://fyne.io) interface. The
program needs cgo for two reasons:

- Fyne and the sound output use OpenGL, X11, Wayland and ALSA.
- The program contains two C libraries: FFmpeg (M4A, APE, WMA, MPC, Ogg) and
  libopusfile (Opus).

The build links these two libraries statically. Thus the program runs on any
Linux without more libraries.

You can build every target except macOS on one Linux machine. The scripts for
Linux use Nix. You can also build the Windows and Linux programs on Windows. You
must build the Mac app on a Mac. If you do not have a Mac, GitHub can build it
(see [macOS app](#macos-app)).

| Target | On Linux (Nix) | On Windows | Result |
|---|---|---|---|
| this machine, for development | `tools/install-dev.sh` | – | `~/go/bin/multiplayer` |
| Linux desktop (amd64) | `tools/build-linux.sh` | `tools\build-linux.ps1` | `dist/multiplayer-linux-amd64` |
| Raspberry Pi (arm64) | `tools/build-pi.sh` | `tools\build-linux.ps1 -Arch arm64` | `dist/multiplayer-linux-arm64` |
| Windows | `tools/build-exe.sh` | `tools\build-exe.ps1` | `dist/MultiPlayer.exe` |
| Android (arm64) | `tools/build-android.sh` | – | `dist/MultiPlayer.apk` |
| macOS (Intel and Apple Silicon) | – (on a Mac: `tools/build-mac.sh`) | – | `dist/MultiPlayer-mac.zip` |

Each target needs its own FFmpeg and libopusfile. The first build of these
libraries takes a few minutes. Later builds use them again from these folders:

- On Linux: `deps/out`, `deps/linux-ARCH`, `deps/out-windows` and
  `deps/out-android`. Git ignores these folders.
- On Windows: `multiplayer-build`, `multiplayer-linux` and
  `multiplayer-linux-arm64` in `%LOCALAPPDATA%`.
- On macOS: `deps/mac-arm64` and `deps/mac-amd64`. Git ignores these folders.

The scripts build the libraries if they are missing. Only
`tools/install-dev.sh` does not do this (see the next section).

The first Fyne build also takes minutes, because GLFW is one large C file.
Later builds take seconds.

## Linux with Nix

`shell.nix` supplies Go, a C compiler and the headers for GL, X11 and ALSA.

1. Build FFmpeg and libopusfile. Do this step only once.

   ```sh
   nix-shell --run 'deps/build.sh deps/out'
   ```

2. Set the path to the libraries.

   ```sh
   export PKG_CONFIG_PATH="$PWD/deps/out/lib/pkgconfig"
   ```

3. Build the program.

   ```sh
   nix-shell --run 'go build -o bin/multiplayer ./cmd/multiplayer'
   ```

4. Start the program in a window.

   ```sh
   ./bin/multiplayer -db ./dev.db              # with sound
   ./bin/multiplayer -db ./dev.db -no-audio    # silent
   ```

5. Run the tests.

   ```sh
   nix-shell --run 'go test ./...'
   ```

Every Go build needs the path to `deps/out` in `PKG_CONFIG_PATH`. Without this
path, cgo does not find the libraries.

A program from a plain `go build` has the version `dev` and no signing key. It
does not take part in the self-update.

`tools/install-dev.sh` builds a program that takes part (see
[self-update](self-update.md)). Do step 1 before you use this script. The
script then does these steps:

1. It builds the program with a version stamp.
2. It signs the program.
3. It installs the program into `~/go/bin`.

To add this program to the application menu, run this command once:

```sh
BIN=~/go/bin deploy/desktop/install.sh -entry
```

`-entry` installs only the menu entry and the icon. It does not replace the
program, because the program must stay together with its signature.

## Linux and Pi programs

`tools/build-linux.sh [amd64|arm64]` builds the programs for Linux desktops and
for the Pi. `tools/build-pi.sh` starts the same script with `arm64`.

- Zig is the C cross compiler. The script calls it through `tools/zigcc`.
- The headers and libraries come from a Debian sysroot.
  `tools/linux-sysroot.sh` downloads this sysroot.
- The Pi build uses `-tags gles`.

The script also uses Zig for amd64. The gcc from Nix links a program to the
loader in the Nix store. Such a program does not run on other machines.

The finished program needs only these libraries on the machine:

- glibc 2.31 or later (arm64: 2.36 or later)
- libGL
- libasound
- libwayland-client

To check this, use `ldd`. It does not show a library that the program loads at
run time, for example X11.

## Windows program

`tools/build-exe.sh` builds `dist/MultiPlayer.exe` on Linux. You do not need
Windows for this.

- The compiler is MinGW from `pkgsCross.mingwW64`.
- The script links the program with `-static`. Thus the program imports only
  system DLLs.
- The program contains the icon as a resource.
- The option `-console` keeps a console window for the log.

On Windows, use these commands. Run `setup-windows.ps1` first, and only once.

```powershell
tools\setup-windows.ps1        # once: Go and MSYS2 (gcc, pkgconf, cmake, make)
tools\build-exe.ps1            # -> dist\MultiPlayer.exe
tools\build-exe.ps1 -Console   # with a console window for the log
tools\build-linux.ps1          # -> dist\multiplayer-linux-amd64 (Zig, -Zig <path to zig.exe>)
tools\build-linux.ps1 -Arch arm64
```

If the execution policy blocks a script, start the script with this command:

```powershell
powershell -ExecutionPolicy Bypass -File "<full path>"
```

The scripts copy the sources to `%LOCALAPPDATA%` and build there. The reason is
FFmpeg's configure: it cannot work on a `\\server\` path.

If you change the build scripts, know these pitfalls:

- Windows PowerShell 5.1 removes double quotes from arguments to native
  programs. Do not use double quotes in these arguments.
- libogg enables C++. Without a C++ compiler for the target, CMake links its
  test with the compiler of the host. Thus you must also give MinGW's `g++` to
  CMake.
- Nix's pkg-config wrapper replaces `PKG_CONFIG_PATH` with
  `PKG_CONFIG_PATH_x86_64_unknown_linux_gnu`. Thus `build-exe.sh` sets both
  variables. `build-linux.sh` empties both and uses `PKG_CONFIG_LIBDIR`.
- cgo asks pkg-config for `gl`, `alsa` and `wayland-client`. For the Linux
  cross build, the scripts write stub `.pc` files. These files supply only the
  `-l` flags.
- FFmpeg's configure finds `sysctl()` in Zig's libc stubs. FFmpeg then includes
  `<sys/sysctl.h>`, but glibc does not have this header now. Thus the sysroot
  contains an empty one.
- libtool fails if the project path contains a space. Thus `deps/build.sh` uses
  CMake and not autotools.

## macOS app

`tools/build-mac.sh` builds `dist/MultiPlayer-mac.zip`. The zip contains
`MultiPlayer.app`.

- The program is universal. One file runs on Intel Macs and on Apple Silicon
  Macs.
- It needs macOS 12 or later.
- The script runs on a Mac of each kind. It needs the Xcode Command Line Tools,
  Go, cmake and pkg-config.
- You cannot build the Mac app on Linux. Fyne needs the SDK of Apple, and you
  can use this SDK only on Apple hardware.

If you do not have a Mac, GitHub builds the app
(`.github/workflows/macos.yml`). The workflow starts in two ways:

- **Automatically, for each published release.** It builds the tag of the
  release. Then it adds `MultiPlayer-mac.zip` to the release. This occurs
  approximately 15 minutes after `tools/release.sh` stops.
- **By hand.** On github.com, go to Actions → macOS → Run workflow. Or use
  `gh workflow run macos.yml`. The workflow file must be on `main` on GitHub.
  The workflow builds the branch that you select.
  - If the field `release` is empty, the workflow adds the zip to no release.
  - If you write the tag of a published release into the field `release`, the
    workflow adds the zip to this release. Use this for a release that was
    published before the workflow existed, for example
    `gh workflow run macos.yml -f release=v1.0.2`. The workflow does not build
    the tag. It builds the selected branch, because old tags do not contain
    `tools/build-mac.sh`.

In each case, the zip is also in the artifacts of the run for 30 days. GitHub
puts it into a zip of its own.

The app has only an ad-hoc signature. It has no Apple Developer ID, and Apple
did not notarize it. Thus macOS refuses the first start of a downloaded copy.
To let the app run, do one of these steps:

- Open the app one time. Then go to System Settings → Privacy & Security and
  click "Open Anyway".
- In a terminal, run `xattr -dr com.apple.quarantine MultiPlayer.app`.

To see the log during a test, start the app from a terminal:
`MultiPlayer.app/Contents/MacOS/multiplayer`. The log also goes to
`~/Library/Application Support/multiplayer/multiplayer.log`, next to the
database. The app has no signing key for updates and no self-update (see
[architecture](architecture.md#macos)).

## Android

`tools/build-android.sh` builds `dist/MultiPlayer.apk`. The script does these
steps:

1. It enters `android.nix`. This shell contains the Android SDK and NDK
   (several GB).
2. It builds FFmpeg and opus for Android API 21 into `deps/out-android`.
3. It writes the manifest from `deploy/android/`. This is Fyne's own manifest
   with one more permission: to install updates.
4. It packs the program with `fyne package` in `cmd/multiplayer`. Fyne reads
   `FyneApp.toml` there and increases `Build` in it after every package.

The test key of gomobile signs the APK.

To install the APK, use `adb install dist/MultiPlayer.apk`, or take it from a
release. To read the log, use `adb logcat -s multiplayer`. Logcat keeps only some
hours. For older lines, open `http://<phone>:47100/api/debug/log` in the home
network.

## Signing key

Players take a new program from each other only with an Ed25519 signature (see
[self-update](self-update.md)). The private key makes this signature. The
private key is never in the repository.

**Caution:** Keep the private key safe. If you lose it, you must make a new
key. Then you must install the program on every player by hand again.

```sh
go build -o bin/sign-update ./tools/sign-update
bin/sign-update -genkey     # once: make your key
bin/sign-update -pub        # its public half
```

`tools/sign-update` looks for the private key in this order:

1. `-key FILE`
2. `$MP_UPDATE_KEY`
3. `multiplayer/update.key` in the user's config folder. This folder is
   `~/.config` on Linux, `%APPDATA%` on Windows and
   `~/Library/Application Support` on macOS.

The build scripts for Linux, the Pi and Windows use the key twice:

- They link the public half into the program
  (`-X multiplayer/internal/update.PubKey=…`).
- They sign the program.

If there is no key, the scripts show a warning. They then build a program with
self-update off.

## Release

`tools/release.sh TAG` publishes the files in `dist/` as a GitHub release. It
does not build them. The release contains these files:

- the APK
- the Pi, Linux and Windows programs with their `.sig` files
- `MultiPlayer.json`, which the Android app reads to offer an update

The release does not contain the Mac app. When the release is published,
GitHub builds the Mac app and adds `MultiPlayer-mac.zip` to the release. This
occurs approximately 15 minutes later (see [macOS app](#macos-app)).

The script needs `gh`. Log in to GitHub with `gh` before you start.

1. Select the release number. Its format is `vMAJOR.MINOR.PATCH`.
2. Write the same number without the `v` into `Version` in
   `cmd/multiplayer/FyneApp.toml`.
3. Build the programs.

   ```sh
   tools/build-android.sh && tools/build-pi.sh && tools/build-linux.sh && tools/build-exe.sh
   ```

4. Make the tag on the commit that you built. Push the tag to GitHub.

   ```sh
   git tag -a v1.0.0 -m "MultiPlayer 1.0.0" && git push origin main v1.0.0
   ```

5. Write the release notes into a file in `dist/`. Git ignores this folder.
   This step is optional. Without notes, GitHub lists the commits since the
   last release.
6. Publish the release.

   ```sh
   tools/release.sh v1.0.0 dist/RELEASE-NOTES.md
   ```

`release.sh` stops if the tag is not on GitHub. Thus the release points to the
commit that you built.

Android shows `Version`, but it compares only `Build`. The Pi, Linux and Windows
programs do not use the release number. Their version is the date stamp of
their build. The self-update compares these stamps as text (`update.Newer`). A
version such as "1.0.0" in these programs stops the self-update.

## Testing several players on one machine

1. Build the test tools.

   ```sh
   go build -o bin/vtest ./tools/vtest
   go build -o bin/synccheck ./tools/synccheck
   ```

2. Make three test databases with `bin/vtest DIR MUSIC`. Their names are A, B
   and C, and their ports are 47101–47103. Each player knows the others by
   address. All three are in a virtual player "Party".
3. Start each test player with `-multicast=false`. Without this option, it
   announces itself to every player in the house.

To measure how well the players are in sync:

1. Start each test player with `-record FILE.wav`. The player writes the output of
   its engine to this file. It writes the time of the first sample to
   `FILE.wav.start`.
2. Compare the files with `bin/synccheck A.wav B.wav …`. The tool shows the
   offsets between the players in ms.

Players on one machine share its clock. To simulate a clock offset, use
`-clock-skew` and `-clock-drift`.

To freeze a test player, use `kill -STOP`. To thaw it, use `kill -CONT`.

## Debugging a running player

- `GET /api/debug/log` gives the last 2 MB of the log. It works only on
  Windows and macOS. There, the log goes to a file, because the program has no
  console.
- `GET /api/debug/stacks` gives the stack of every goroutine.
- `GET /api/debug/net` shows what the discovery sees and does.
- `GET /api/virtual/{id}/member` shows the state of a player in a virtual
  player.

After a crash, the file `crash.txt` is next to the database. The next start
writes its text to the log and renames the file to `crash.txt.last`.
