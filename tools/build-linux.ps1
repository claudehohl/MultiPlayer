<#
.SYNOPSIS
    Builds dist\multiplayer-linux-amd64, the player for Linux PCs, or with
    -Arch arm64 dist\multiplayer-linux-arm64, the one for the Raspberry Pi, on
    Windows.

.DESCRIPTION
    Needs Go, MSYS2 (setup-windows.ps1) and a Zig compiler. Zig is the C
    cross compiler: Fyne, FFmpeg and libopusfile all need cgo, and Zig ships
    a Linux libc, so no Linux machine, WSL or Docker is involved.

    Like build-exe.ps1 the build runs in a copy under
    %LOCALAPPDATA%\multiplayer-linux, because FFmpeg's configure cannot work on
    a \\server\ path. There it keeps
      bin\      zigcc.exe, zigar.exe, zigranlib.exe (tools\zigcc)
      sysroot\  Debian 11 headers and libraries for X11, Wayland, GL, ALSA
                (tools\linux-sysroot.sh, fetched once)
      deps\     FFmpeg and libopusfile, cross-built once by deps\build.sh
    so later builds only compile Go and the C parts of Fyne.

    The binary is linked dynamically against glibc 2.31 or newer and the
    system's X11/Wayland/GL/ALSA, like the one built on the Pi; FFmpeg and
    opusfile are inside it. The amd64 binary builds without -tags gles: the
    desktop's OpenGL, not the Pi's OpenGL ES.

    The arm64 build is the Pi's: the same steps in a directory of its own
    (%LOCALAPPDATA%\multiplayer-linux-arm64) with a Debian 12 arm64 sysroot,
    glibc 2.36 as the floor, and -tags gles. deploy-pi.ps1 calls it, so the
    Pi builds nothing itself.

.EXAMPLE
    .\tools\build-linux.ps1
    .\tools\build-linux.ps1 -Arch arm64
    .\tools\build-linux.ps1 -Zig D:\zig\zig.exe
#>
[CmdletBinding()]
param(
    [ValidateSet("amd64", "arm64")]
    [string] $Arch = "amd64",

    [string] $Msys = "C:\msys64",
    [string] $Work = "",

    # zig.exe, version 0.16 or newer. The one GaGa WLED downloaded is reused.
    [string] $Zig = "$env:LOCALAPPDATA\wled-cross\zig-x86_64-windows-0.16.0\zig.exe"
)

$ErrorActionPreference = "Stop"

$repo = Split-Path -Parent $PSScriptRoot
# One work directory per architecture: sysroot and static libraries differ.
if (-not $Work) {
    $Work = if ($Arch -eq "arm64") { "$env:LOCALAPPDATA\multiplayer-linux-arm64" } else { "$env:LOCALAPPDATA\multiplayer-linux" }
}
$ucrt = "$Msys\ucrt64\bin"
if (-not (Test-Path "$ucrt\pkgconf.exe")) { throw "no MSYS2 tools in $ucrt - run tools\setup-windows.ps1 first" }
if (-not (Test-Path $Zig)) { throw "Zig not found at $Zig - pass -Zig <path to zig.exe>" }

$go = (Get-Command go -CommandType Application -ErrorAction SilentlyContinue).Source
if (-not $go) { $go = "$env:ProgramFiles\Go\bin\go.exe" }
if (-not (Test-Path $go)) { throw "Go not found - run tools\setup-windows.ps1 first" }

$bin = Join-Path $Work "bin"
$src = Join-Path $Work "src"
$deps = Join-Path $Work "deps"
$sysroot = Join-Path $Work "sysroot"
$pc = Join-Path $Work "pc"
New-Item -ItemType Directory -Force -Path $bin, $src, $deps, $pc | Out-Null

# Forward slashes: what MSYS2's shell, CMake and FFmpeg's configure all take.
function Fwd([string] $p) { $p -replace '\\', '/' }

# --- 1. sources ----------------------------------------------------------

Write-Host "==> copying sources to $src" -ForegroundColor Cyan
foreach ($d in "cmd", "internal", "deps", "tools") {
    robocopy (Join-Path $repo $d) (Join-Path $src $d) /MIR /XD out /NFL /NDL /NJH /NJS /NP | Out-Null
    if ($LASTEXITCODE -ge 8) { throw "robocopy $d failed ($LASTEXITCODE)" }
}
Copy-Item (Join-Path $repo "go.mod"), (Join-Path $repo "go.sum") $src -Force

# --- 2. the C toolchain and the sysroot ----------------------------------

# From here on success is judged by exit codes: go, make and the shell print
# progress to stderr, which "Stop" would turn into an abort.
$ErrorActionPreference = "Continue"

Write-Host "==> zigcc" -ForegroundColor Cyan
Push-Location $src
try {
    & $go build -buildvcs=false -o (Join-Path $bin "zigcc.exe") ./tools/zigcc
    if ($LASTEXITCODE -ne 0) { throw "building zigcc failed" }
} finally {
    Pop-Location
}
Copy-Item (Join-Path $bin "zigcc.exe") (Join-Path $bin "zigar.exe") -Force
Copy-Item (Join-Path $bin "zigcc.exe") (Join-Path $bin "zigranlib.exe") -Force

# cgo asks pkg-config for ALSA (oto), GL (go-gl) and wayland-client (Fyne's
# GLFW driver). Debian's own .pc files name /usr paths that do not exist
# here; the headers and libraries are on zigcc's search path already, so
# only the link flags need answering.
$stubs = @{ "alsa" = "asound"; "gl" = "GL"; "egl" = "EGL"; "wayland-client" = "wayland-client";
            "wayland-cursor" = "wayland-cursor"; "wayland-egl" = "wayland-egl"; "xkbcommon" = "xkbcommon" }
foreach ($name in $stubs.Keys) {
    [IO.File]::WriteAllText((Join-Path $pc "$name.pc"), "Name: $name`nDescription: $name`nVersion: 1.0`nLibs: -l$($stubs[$name])`nCflags:`n")
}

$env:ZIG = $Zig
# Read by zigcc (the target) and by linux-sysroot.sh (which Debian to unpack).
$env:MP_ARCH = $Arch
$env:MSYSTEM = "UCRT64"
$env:CHERE_INVOKING = "1"

Write-Host "==> sysroot (the first build downloads about 30 MB)" -ForegroundColor Cyan
$env:MP_SYSROOT = Fwd $sysroot
Push-Location $src
try {
    & "$Msys\usr\bin\bash.exe" -lc 'sh tools/linux-sysroot.sh "$MP_SYSROOT"'
    if ($LASTEXITCODE -ne 0) { throw "tools/linux-sysroot.sh failed" }
} finally {
    Pop-Location
}

# --- 3. FFmpeg and libopusfile -------------------------------------------

$cc = Fwd (Join-Path $bin "zigcc.exe")
$ar = Fwd (Join-Path $bin "zigar.exe")
$ranlib = Fwd (Join-Path $bin "zigranlib.exe")

Write-Host "==> FFmpeg and libopusfile (the first build takes several minutes)" -ForegroundColor Cyan
$env:MP_DEPS = Fwd $deps
$env:CC = $cc
$env:AR = $ar
$env:CMAKE_GENERATOR = "MSYS Makefiles"
# --nm=true: FFmpeg only uses nm to guess symbol prefixes and libraries; for
# Linux it needs no guess, and MinGW's nm does not read ELF anyway.
$cpu = if ($Arch -eq "arm64") { "aarch64" } else { "x86_64" }
$env:FFMPEG_CROSS = "--enable-cross-compile --arch=$cpu --target-os=linux --cc=$cc --ar=$ar --ranlib=$ranlib --nm=true --strip=true"
$env:CMAKE_CROSS = "-DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=$cpu -DCMAKE_C_COMPILER=$cc -DCMAKE_AR=$ar -DCMAKE_RANLIB=$ranlib -DCMAKE_TRY_COMPILE_TARGET_TYPE=STATIC_LIBRARY"
Push-Location $src
try {
    & "$Msys\usr\bin\bash.exe" -lc 'sh deps/build.sh "$MP_DEPS"'
    $code = $LASTEXITCODE
} finally {
    Pop-Location
}
if ($code -ne 0) { throw "deps/build.sh failed - see the logs in $deps\src" }

# build.sh writes prefix=/c/Users/... - the MSYS view. pkgconf and go are
# native Windows programs and need C:/Users/...
$pcDir = Join-Path $deps "lib\pkgconfig"
$prefix = Fwd $deps
foreach ($f in Get-ChildItem $pcDir -Filter *.pc) {
    $lines = Get-Content $f.FullName | ForEach-Object { if ($_ -like 'prefix=*') { "prefix=$prefix" } else { $_ } }
    [IO.File]::WriteAllLines($f.FullName, $lines)
}

# --- 4. the binary -------------------------------------------------------

# The signing tool runs here, so it is built for Windows, without cgo, and
# first: its key ($env:MP_UPDATE_KEY, else %APPDATA%\multiplayer\update.key)
# gives the public half linked into the program.
Remove-Item Env:GOOS, Env:GOARCH, Env:CC -ErrorAction SilentlyContinue
$env:CGO_ENABLED = "0"
$signer = Join-Path $Work "sign-update.exe"
Push-Location $src
try {
    & $go build -buildvcs=false -o $signer ./tools/sign-update
    if ($LASTEXITCODE -ne 0) { throw "building sign-update failed" }
} finally {
    Pop-Location
}
$pub = & $signer -pub 2>$null | Select-Object -First 1
if ($LASTEXITCODE -ne 0) { $pub = "" }

Write-Host "==> building multiplayer for linux/$Arch" -ForegroundColor Cyan
$env:PATH = "$ucrt;$env:PATH"
$env:GOOS = "linux"
$env:GOARCH = $Arch
# The Pi's GPU speaks OpenGL ES, not desktop OpenGL (as in deploy/pi/build.sh).
$tags = if ($Arch -eq "arm64") { @("-tags", "gles") } else { @() }
$env:CGO_ENABLED = "1"
$env:CC = $cc
# Only our own .pc files: the MSYS2 ones describe Windows libraries.
$env:PKG_CONFIG = "$ucrt\pkgconf.exe"
$env:PKG_CONFIG_LIBDIR = "$pcDir;$pc"
Remove-Item Env:PKG_CONFIG_PATH -ErrorAction SilentlyContinue
$version = Get-Date -Format "yyyy-MM-dd.HHmm"

$out = Join-Path $Work "multiplayer"
Push-Location $src
try {
    & $go build @tags -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$version -X multiplayer/internal/update.PubKey=$pub" -o $out ./cmd/multiplayer
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
    Pop-Location
}

# --- 5. publish ----------------------------------------------------------

$dist = Join-Path $repo "dist"
New-Item -ItemType Directory -Force -Path $dist | Out-Null
Copy-Item $out (Join-Path $dist "multiplayer-linux-$Arch") -Force

# Signed for the self-update (internal/update): a player passes a program
# on to the others, and takes one from them, only with a signature made with
# the key. Without it the program still runs and deploys; it only takes no
# part in updates.
$distOut = Join-Path $dist "multiplayer-linux-$Arch"
Remove-Item "$distOut.sig" -ErrorAction SilentlyContinue
if ($pub) { & $signer $distOut $version }
if (-not $pub -or $LASTEXITCODE -ne 0) {
    Write-Warning "not signed (no key?) - self-update is off in this program"
}

Write-Host ""
Write-Host ("done - dist\multiplayer-linux-{0} ({1:N1} MB, version {2})" -f $Arch, ((Get-Item $out).Length / 1MB), $version) -ForegroundColor Green
