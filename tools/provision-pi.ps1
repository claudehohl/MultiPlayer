<#
.SYNOPSIS
    Turns a freshly flashed Raspberry Pi OS Lite card into the running Just
    Play kitchen player. Run once per Pi; afterwards deploy-pi.ps1.

.DESCRIPTION
    Same procedure as GaGa WLED's provision-pi.ps1, and the same SSH key
    (%USERPROFILE%\.ssh\id_ed25519): make sure the key exists and print what
    to enter in the Raspberry Pi Imager, wait for the Pi, check sudo, run
    deploy/pi/install.sh, then do the first build and check the service.

.EXAMPLE
    .\tools\provision-pi.ps1
    .\tools\provision-pi.ps1 -PiHost 192.168.1.50 -SkipKeySetup
#>
[CmdletBinding()]
param(
    [string] $PiHost = "multiplayer.local",
    [string] $PiUser = "administrator",
    [string] $KeyPath = "$env:USERPROFILE\.ssh\id_ed25519",

    # Wait this long for the Pi to answer before giving up (seconds).
    [int] $WaitSeconds = 180,

    [switch] $SkipKeySetup,

    # The installation was already run by hand - carry on with the build.
    [switch] $SkipInstall
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot\ssh-tools.ps1"

$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo
$target = "${PiUser}@${PiHost}"

# --- 1. SSH key ----------------------------------------------------------

if (-not $SkipKeySetup) {
    if (-not (Test-Path $KeyPath)) {
        Write-Host "==> creating an SSH key" -ForegroundColor Cyan
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $KeyPath) | Out-Null
        $keygen = Get-SshTool ssh-keygen
        # No passphrase: deploy-pi.ps1 has to run unattended.
        Invoke-Native -Exe $keygen -Quiet `
            -Arguments @('-t', 'ed25519', '-f', $KeyPath, '-N', '""', '-C', 'multiplayer-deploy') | Out-Null
        if (-not (Test-Path "$KeyPath.pub")) { throw "ssh-keygen produced no key" }
    }

    Write-Host ""
    Write-Host "Flash the card with Raspberry Pi Imager, choosing:" -ForegroundColor Yellow
    Write-Host "  OS       Raspberry Pi OS Lite (64-bit)   [under 'Raspberry Pi OS (other)']"
    Write-Host "  Settings gear -> OS customisation:"
    Write-Host ("    hostname                 {0}" -f ($PiHost -replace '\.local$',''))
    Write-Host ("    username                 {0}" -f $PiUser)
    Write-Host "    password                  something you will remember"
    Write-Host "    Enable SSH                -> 'Allow public-key authentication only'"
    Write-Host "    and paste this key:"
    Write-Host ""
    Write-Host ("      " + (Get-Content "$KeyPath.pub" -Raw).Trim()) -ForegroundColor Green
    Write-Host ""
    Write-Host "Then put the card in the Pi, connect the network cable and power it on."
    Write-Host ""
}

# --- 2. wait for the Pi --------------------------------------------------

Write-Host "==> waiting for $PiHost" -ForegroundColor Cyan
$deadline = (Get-Date).AddSeconds($WaitSeconds)
$reachable = $false
while ((Get-Date) -lt $deadline) {
    # The port first: quiet while the Pi boots or the name does not resolve.
    $portOpen = Test-NetConnection -ComputerName $PiHost -Port 22 `
        -InformationLevel Quiet -WarningAction SilentlyContinue -ErrorAction SilentlyContinue
    if ($portOpen -and (Invoke-Ssh -Target $target -Command "true" -AllowFailure -Quiet) -eq 0) {
        $reachable = $true
        break
    }
    Start-Sleep -Seconds 5
    Write-Host "." -NoNewline
}
Write-Host ""

if (-not $reachable) {
    Write-Host "$PiHost did not answer within $WaitSeconds s." -ForegroundColor Yellow
    Write-Host "  - is the card flashed, in the Pi, powered and cabled?"
    Write-Host "  - does the hostname match what was set in the Imager?"
    Write-Host "  - if .local does not resolve, give the address: -PiHost 192.168.1.x"
    exit 1
}

# --- 3. sudo -------------------------------------------------------------

# Raspberry Pi OS 13 no longer gives the Imager's account passwordless sudo.
# Check before anything slow, and say what to do.
if (-not $SkipInstall -and (Invoke-Ssh -Target $target -Command "sudo -n true" -AllowFailure -Quiet) -ne 0) {
    Write-Host ""
    Write-Host "$PiUser cannot use sudo without a password on $PiHost." -ForegroundColor Yellow
    Write-Host "Run the setup interactively instead - it asks for the password:"
    Write-Host ""
    Write-Host "    tools\deploy-pi.ps1 -PiHost $PiHost -Install" -ForegroundColor Green
    Write-Host ""
    exit 1
}

# --- 4. install and first build -------------------------------------------

Write-Host "==> installing and building - the first build on a Pi 3 takes a long while" -ForegroundColor Cyan
& "$PSScriptRoot\deploy-pi.ps1" -PiHost $PiHost -PiUser $PiUser -Install:(-not $SkipInstall)

# --- 5. check ------------------------------------------------------------

Invoke-Ssh -Target $target -Command "systemctl is-active --quiet multiplayer" | Out-Null
Write-Host "    service is running" -ForegroundColor DarkGray
Write-Host ""
Write-Host "done. From now on, code changes go out with tools\deploy-pi.ps1." -ForegroundColor Green
