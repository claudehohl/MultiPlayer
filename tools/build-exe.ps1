<#
.SYNOPSIS
    Builds dist\MultiPlayer.exe, the player for Windows PCs.

.DESCRIPTION
    Needs Go and MSYS2 from setup-windows.ps1.

    The build runs in a copy under %LOCALAPPDATA%\multiplayer-build, not on the
    share: MSYS2 and FFmpeg's configure cannot work on a \\server\ path, and
    the C builds are far faster on a local disk. FFmpeg and libopusfile are
    built there once by deps/build.sh (several minutes), later builds reuse
    them.

    The exe is linked statically - FFmpeg, opusfile and the MinGW runtime are
    inside it - so it runs on any Windows 10/11 PC without anything
    installed. Audio goes through WASAPI, the database is in
    %APPDATA%\multiplayer.

.EXAMPLE
    .\tools\build-exe.ps1
    .\tools\build-exe.ps1 -Console     # keeps a console window for the log
#>
[CmdletBinding()]
param(
    [string] $Msys = "C:\msys64",
    [string] $Work = "$env:LOCALAPPDATA\multiplayer-build",

    # Build a console program, so the log shows up. For debugging.
    [switch] $Console
)

$ErrorActionPreference = "Stop"

$repo = Split-Path -Parent $PSScriptRoot
$ucrt = "$Msys\ucrt64\bin"
if (-not (Test-Path "$ucrt\gcc.exe")) { throw "no MinGW gcc in $ucrt - run tools\setup-windows.ps1 first" }

$go = (Get-Command go -CommandType Application -ErrorAction SilentlyContinue).Source
if (-not $go) { $go = "$env:ProgramFiles\Go\bin\go.exe" }
if (-not (Test-Path $go)) { throw "Go not found - run tools\setup-windows.ps1 first" }

$src = Join-Path $Work "src"
$deps = Join-Path $Work "deps"
New-Item -ItemType Directory -Force -Path $src, $deps | Out-Null

# --- 1. sources ----------------------------------------------------------

Write-Host "==> copying sources to $src" -ForegroundColor Cyan
foreach ($d in "cmd", "internal", "deps") {
    # /MIR: files deleted in the repository go here too. robocopy's exit
    # codes below 8 all mean success.
    robocopy (Join-Path $repo $d) (Join-Path $src $d) /MIR /XD out /NFL /NDL /NJH /NJS /NP | Out-Null
    if ($LASTEXITCODE -ge 8) { throw "robocopy $d failed ($LASTEXITCODE)" }
}
Copy-Item (Join-Path $repo "go.mod"), (Join-Path $repo "go.sum") $src -Force

# The icon goes into the exe as a resource. windres turns the .rc into a
# .syso object, which go build links in by itself; the _windows suffix keeps it
# out of the Pi build. /MIR above removed the last one, so it is made afresh.
Write-Host "==> icon resource" -ForegroundColor Cyan
Push-Location (Join-Path $src "cmd\multiplayer")
try {
    # windres runs gcc to preprocess the .rc, so gcc has to be on the PATH.
    $env:PATH = "$ucrt;$env:PATH"
    & "$ucrt\windres.exe" -i multiplayer.rc -O coff -o multiplayer_windows.syso
    if ($LASTEXITCODE -ne 0) { throw "windres failed" }
} finally {
    Pop-Location
}

# --- 2. static C libraries -----------------------------------------------

# From here on success is judged by exit codes: gcc, make and go print
# progress and warnings to stderr, which "Stop" would turn into an abort.
$ErrorActionPreference = "Continue"

$pcDir = Join-Path $deps "lib\pkgconfig"
# Always run: build.sh itself skips what is built already, and rebuilds
# FFmpeg when the formats it is built with change.
& {
    Write-Host "==> FFmpeg and libopusfile (the first build takes several minutes)" -ForegroundColor Cyan
    $env:MSYSTEM = "UCRT64"
    $env:CHERE_INVOKING = "1"
    $env:MP_DEPS = $deps
    # CC: MinGW has gcc but no cc. MSYS Makefiles: without it CMake looks for
    # Visual Studio. Both go through the environment, and the command has no
    # double quotes: Windows PowerShell drops them on the way to a native
    # program. CHERE_INVOKING keeps the login shell in the current directory.
    $env:CC = "gcc"
    $env:CMAKE_GENERATOR = "MSYS Makefiles"
    Push-Location $src
    try {
        & "$Msys\usr\bin\bash.exe" -lc 'sh deps/build.sh $(cygpath -u $MP_DEPS)'
        $code = $LASTEXITCODE
    } finally {
        Pop-Location
    }
    if ($code -ne 0) { throw "deps/build.sh failed - see the logs in $deps\src" }

    # build.sh writes prefix=/c/Users/... - the MSYS view. go.exe and gcc are
    # native Windows programs and need C:/Users/...
    $prefix = $deps -replace '\\', '/'
    foreach ($pc in Get-ChildItem $pcDir -Filter *.pc) {
        $lines = Get-Content $pc.FullName | ForEach-Object { if ($_ -like 'prefix=*') { "prefix=$prefix" } else { $_ } }
        [IO.File]::WriteAllLines($pc.FullName, $lines)
    }
}

# --- 3. the exe ----------------------------------------------------------

# The signing tool, built first and without cgo: its key
# ($env:MP_UPDATE_KEY, else %APPDATA%\multiplayer\update.key) gives the
# public half linked into the exe.
$signer = Join-Path $Work "sign-update.exe"
$env:CGO_ENABLED = "0"
Push-Location $src
try {
    & $go build -buildvcs=false -o $signer ./tools/sign-update
    if ($LASTEXITCODE -ne 0) { throw "building sign-update failed" }
} finally {
    Pop-Location
}
$pub = & $signer -pub 2>$null | Select-Object -First 1
if ($LASTEXITCODE -ne 0) { $pub = "" }

Write-Host "==> building MultiPlayer.exe" -ForegroundColor Cyan
$env:PATH = "$ucrt;$env:PATH"
$env:CGO_ENABLED = "1"
$env:CC = "gcc"
$env:PKG_CONFIG_PATH = $pcDir
# With seconds, like tools/install-dev.sh: two test builds a minute apart
# must still be told apart by the self-update.
$version = Get-Date -Format "yyyy-MM-dd.HHmmss"
$ld = "-s -w -X main.version=$version -X multiplayer/internal/update.PubKey=$pub -extldflags=-static"
if (-not $Console) { $ld = "-H windowsgui $ld" }

$out = Join-Path $Work "MultiPlayer.exe"
Push-Location $src
try {
    & $go build -trimpath -buildvcs=false -ldflags $ld -o $out ./cmd/multiplayer
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
    Pop-Location
}

# --- 4. publish ----------------------------------------------------------

$dist = Join-Path $repo "dist"
New-Item -ItemType Directory -Force -Path $dist | Out-Null
try {
    Copy-Item $out (Join-Path $dist "MultiPlayer.exe") -Force -ErrorAction Stop
} catch {
    Write-Host "could not replace dist\MultiPlayer.exe - is it running? Close it and run this again." -ForegroundColor Yellow
    Write-Host "the new build is at $out"
    exit 1
}

# Signed for the self-update (internal/update), as build-linux.ps1 signs the
# Linux programs: a Windows player takes a newer MultiPlayer.exe from another
# only with a signature made with the key.
$sigOut = Join-Path $dist "MultiPlayer.exe.sig"
Remove-Item $sigOut -ErrorAction SilentlyContinue
if ($pub) { & $signer -arch windows-amd64 (Join-Path $dist "MultiPlayer.exe") $version }
if (-not $pub -or $LASTEXITCODE -ne 0) {
    Write-Host "warning: not signed (no key?) - self-update is off in this program" -ForegroundColor Yellow
}

Write-Host ""
Write-Host ("done - dist\MultiPlayer.exe ({0:N1} MB, version {1})" -f ((Get-Item $out).Length / 1MB), $version) -ForegroundColor Green
