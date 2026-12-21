<#
.SYNOPSIS
    Cross-builds multiplayer for the Raspberry Pi here, copies the binary over
    and restarts the service. The Pi builds nothing.

.DESCRIPTION
    build-linux.ps1 -Arch arm64 makes dist\multiplayer-linux-arm64 (Zig is the
    cross compiler for the C parts of Fyne, FFmpeg and opusfile). Its caches
    survive, so only the first build is slow. The binary goes to the Pi over
    scp, replaces /opt/multiplayer/multiplayer in one rename, and the service is
    restarted.

    -Install runs the one-time setup (deploy/pi/install.sh) first. For a
    freshly flashed card, provision-pi.ps1 does that plus the key setup.

    -BuildOnPi is the old way: push the sources and build them on the Pi with
    the toolchain that install.sh --with-toolchain installs. Slow, and a Pi 3
    with 1 GB of RAM needs swap for it.

.EXAMPLE
    .\tools\deploy-pi.ps1
    .\tools\deploy-pi.ps1 -Install
    .\tools\deploy-pi.ps1 -PiHost 192.168.1.50
    .\tools\deploy-pi.ps1 -SkipBuild     # send the binary in dist\ as it is
#>
[CmdletBinding()]
param(
    [string] $PiHost = "multiplayer.local",
    [string] $PiUser = "administrator",
    [switch] $Install,

    # Do not build; send dist\multiplayer-linux-arm64 as it is.
    [switch] $SkipBuild,

    # Build on the Pi instead of here.
    [switch] $BuildOnPi
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot\ssh-tools.ps1"

$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

$target = "${PiUser}@${PiHost}"
# A name of its own, here and on the Pi: two deploys started one after the
# other must not pack into, or unpack from, each other's files.
$id = [guid]::NewGuid().ToString('N')

function Send-Setup {
    $name = "multiplayer-setup-$id.tar"
    $archive = Join-Path $env:TEMP $name
    if ((Invoke-Native -Exe "tar" -Arguments @('-cf', $archive, 'deploy')) -ne 0) { throw "tar failed" }
    Invoke-Scp -LocalPath $archive -User $PiUser -PiHost $PiHost -RemotePath "/tmp/$name"
    Remove-Item $archive -ErrorAction SilentlyContinue

    Write-Host "==> setting up $PiHost" -ForegroundColor Cyan
    Invoke-Ssh -Target $target -Command "rm -rf /tmp/multiplayer-setup && mkdir -p /tmp/multiplayer-setup && tar -xf /tmp/$name -C /tmp/multiplayer-setup && rm -f /tmp/$name" | Out-Null
    # -t because sudo may want a password. Called directly rather than through
    # Invoke-Native: that pipes the output through Out-Host, which holds back
    # sudo's prompt until a line ends - it looked like a hang.
    $flag = if ($BuildOnPi) { "--with-toolchain" } else { "" }
    $ssh = Get-SshTool ssh
    $ErrorActionPreference = "Continue"
    & $ssh -t @script:SshCommonArgs $target "sudo bash /tmp/multiplayer-setup/deploy/pi/install.sh $flag"
    $code = $LASTEXITCODE
    $ErrorActionPreference = "Stop"
    if ($code -ne 0) { throw "install.sh failed (exit $code)" }
}

if ($BuildOnPi) {
    $name = "multiplayer-src-$id.tar"
    $archive = Join-Path $env:TEMP $name
    $remote = "/tmp/$name"

    Write-Host "==> packing sources" -ForegroundColor Cyan
    # deps/out is the NixOS machine's static libraries; the Pi builds its own.
    if ((Invoke-Native -Exe "tar" -Arguments @('-cf', $archive, '--exclude=deps/out',
            'cmd', 'internal', 'deps', 'deploy', 'go.mod', 'go.sum')) -ne 0) {
        throw "tar failed"
    }

    Write-Host "==> copying to $PiHost" -ForegroundColor Cyan
    Invoke-Scp -LocalPath $archive -User $PiUser -PiHost $PiHost -RemotePath $remote
    Remove-Item $archive -ErrorAction SilentlyContinue

    if ($Install) { Send-Setup }

    # Unpacking and building run as one step under a lock. A second deploy
    # waits for the first to finish instead of emptying /opt/multiplayer/src while
    # the first one still builds from it.
    $steps = "rm -rf /opt/multiplayer/src/* && tar -xf $remote -C /opt/multiplayer/src && rm -f $remote" +
        " && install -m 0755 /opt/multiplayer/src/deploy/pi/build.sh /opt/multiplayer/build.sh" +
        " && install -m 0755 /opt/multiplayer/src/deploy/pi/xinitrc /opt/multiplayer/xinitrc" +
        " && /opt/multiplayer/build.sh"
    Write-Host "==> building on the Pi and restarting" -ForegroundColor Cyan
    Invoke-Ssh -Target $target -Command "flock /opt/multiplayer/.deploy.lock sh -c '$steps'" | Out-Null
} else {
    $binary = Join-Path $repo "dist\multiplayer-linux-arm64"

    if (-not $SkipBuild) {
        Write-Host "==> cross-building for the Pi" -ForegroundColor Cyan
        # A process of its own: the build script sets GOOS, CC and more in the
        # environment, and nothing of that should leak into this session.
        $code = Invoke-Native -Exe (Get-Command powershell.exe).Source -Arguments @(
            '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "$PSScriptRoot\build-linux.ps1", '-Arch', 'arm64')
        if ($code -ne 0) { throw "build-linux.ps1 failed (exit $code)" }
    }
    if (-not (Test-Path $binary)) { throw "$binary does not exist - run without -SkipBuild" }

    if ($Install) { Send-Setup }

    Write-Host "==> copying to $PiHost" -ForegroundColor Cyan
    Invoke-Scp -LocalPath $binary -User $PiUser -PiHost $PiHost -RemotePath "/tmp/multiplayer-$id"
    # The X session changes with the player (xinitrc names its flags), so it
    # goes along every time; the systemd unit needs root and only changes
    # with -Install.
    Invoke-Scp -LocalPath (Join-Path $repo "deploy\pi\xinitrc") -User $PiUser -PiHost $PiHost -RemotePath "/tmp/xinitrc-$id"
    # The signature goes along, so this Pi passes the program on to the
    # others (internal/update). Only one made for this very build: an older
    # one would not match.
    $sig = "$binary.sig"
    $signed = (Test-Path $sig) -and ((Get-Item $sig).LastWriteTime -ge (Get-Item $binary).LastWriteTime)
    if ($signed) {
        Invoke-Scp -LocalPath $sig -User $PiUser -PiHost $PiHost -RemotePath "/tmp/multiplayer-$id.sig"
    } else {
        Write-Warning "no signature for this build - the Pi will not pass it on to the others"
    }

    # Rename rather than overwrite: the running binary is swapped out without
    # a half-written file ever being on disk. The lock keeps two deploys apart,
    # and a deploy from a player's own update (internal/update takes it too).
    # A program put here by hand is on no trial: xinitrc must not swap it for
    # the one before.
    $sigStep = if ($signed) { " && install -m 0644 /tmp/multiplayer-$id.sig /opt/multiplayer/multiplayer.sig" } else { "" }
    $steps = "install -m 0755 /tmp/xinitrc-$id /opt/multiplayer/xinitrc" +
        " && install -m 0755 /tmp/multiplayer-$id /opt/multiplayer/multiplayer.new" +
        " && rm -f /opt/multiplayer/multiplayer.sig /opt/multiplayer/trial" +
        " && mv -f /opt/multiplayer/multiplayer.new /opt/multiplayer/multiplayer" +
        $sigStep +
        " && rm -f /tmp/multiplayer-$id /tmp/xinitrc-$id /tmp/multiplayer-$id.sig" +
        " && sudo systemctl restart multiplayer" +
        " && sleep 2 && systemctl is-active --quiet multiplayer" +
        " || { journalctl -u multiplayer -n 30 --no-pager >&2; exit 1; }"
    Write-Host "==> installing and restarting" -ForegroundColor Cyan
    Invoke-Ssh -Target $target -Command "flock /opt/multiplayer/.deploy.lock sh -c '$steps'" | Out-Null
}

Write-Host ""
Write-Host "done - multiplayer runs on $PiHost" -ForegroundColor Green
