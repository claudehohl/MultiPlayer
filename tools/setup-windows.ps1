<#
.SYNOPSIS
    Installs what build-exe.ps1 needs: Go and MSYS2 with the MinGW-w64 (UCRT)
    compiler, pkg-config, CMake and make. Run once; running it again only
    checks.

.DESCRIPTION
    Fyne and the decoders are cgo, so a Windows build needs a C compiler that
    Go understands: MinGW-w64 gcc. MSYS2 also brings the POSIX shell that
    deps/build.sh (FFmpeg, libopusfile) runs in.
#>
[CmdletBinding()]
param(
    [string] $Msys = "C:\msys64"
)

$ErrorActionPreference = "Stop"

function Have([string] $name) {
    [bool](Get-Command $name -CommandType Application -ErrorAction SilentlyContinue)
}

if (-not (Have go) -and -not (Test-Path "$env:ProgramFiles\Go\bin\go.exe")) {
    Write-Host "==> installing Go" -ForegroundColor Cyan
    winget install --id GoLang.Go -e --accept-source-agreements --accept-package-agreements
    if ($LASTEXITCODE -ne 0) { throw "winget could not install Go" }
} else {
    Write-Host "Go is installed" -ForegroundColor DarkGray
}

if (-not (Test-Path "$Msys\usr\bin\bash.exe")) {
    Write-Host "==> installing MSYS2" -ForegroundColor Cyan
    winget install --id MSYS2.MSYS2 -e --accept-source-agreements --accept-package-agreements
    if ($LASTEXITCODE -ne 0) { throw "winget could not install MSYS2" }
} else {
    Write-Host "MSYS2 is installed" -ForegroundColor DarkGray
}

Write-Host "==> MSYS2 packages" -ForegroundColor Cyan
$env:MSYSTEM = "UCRT64"
$pkgs = "mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-pkgconf mingw-w64-ucrt-x86_64-cmake make diffutils curl tar xz"
# --needed: installs only what is missing, so this is quick the second time.
& "$Msys\usr\bin\bash.exe" -lc "pacman -S --needed --noconfirm $pkgs"
if ($LASTEXITCODE -ne 0) { throw "pacman failed" }

Write-Host ""
Write-Host "ready - build with tools\build-exe.ps1" -ForegroundColor Green
Write-Host "(open a new terminal if Go was just installed, so PATH knows it)"
