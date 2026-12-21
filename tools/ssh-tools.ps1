<#
Shared helper: locate and run the OpenSSH executables.

Two Windows-specific traps live here.

First, ssh.exe, scp.exe and ssh-keygen.exe sit in System32\OpenSSH, which is
not on PowerShell's PATH - calling them bare looks right and fails with "not
recognized".

Second, these tools write progress and warnings to stderr. With
$ErrorActionPreference = 'Stop' - which every script here sets - PowerShell
turns native stderr into a *terminating* error, so the entirely harmless
"Warning: Permanently added ... to the list of known hosts" on the very first
connection aborts the whole run. Native calls therefore go through
Invoke-Native, which judges success by the exit code instead.

Dot-source this file:  . "$PSScriptRoot\ssh-tools.ps1"
#>

# Quieten the known-hosts notice without hiding real errors.
$script:SshCommonArgs = @(
    '-o', 'StrictHostKeyChecking=accept-new',
    '-o', 'LogLevel=ERROR',
    '-o', 'ConnectTimeout=10'
)

function Get-SshTool {
    param([Parameter(Mandatory)] [string] $Name)

    $cmd = Get-Command $Name -CommandType Application -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }

    $candidates = @(
        (Join-Path $env:WINDIR "System32\OpenSSH\$Name.exe"),
        "$env:ProgramFiles\Git\usr\bin\$Name.exe",
        "${env:ProgramFiles(x86)}\Git\usr\bin\$Name.exe"
    )
    foreach ($c in $candidates) {
        if (Test-Path $c) { return $c }
    }

    throw "$Name was not found. Install the Windows OpenSSH client under " +
          "Settings > Apps > Optional features, or install Git for Windows."
}

# Invoke-Native runs an external program and returns its exit code, without
# letting anything it prints to stderr terminate the script.
function Invoke-Native {
    param(
        [Parameter(Mandatory)] [string] $Exe,
        [Parameter(Mandatory)] [string[]] $Arguments,
        [switch] $Quiet
    )

    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        if ($Quiet) {
            & $Exe @Arguments 2>$null | Out-Null
        } else {
            # Out-Host, not the pipeline. A PowerShell function returns
            # everything written to its output stream, so letting the program's
            # output through would hand the caller an array of [...output,
            # exit code] - which then compares unequal to 0 and looks like a
            # failure even when the command succeeded.
            & $Exe @Arguments | Out-Host
        }
    } finally {
        $ErrorActionPreference = $previous
    }
    return $LASTEXITCODE
}

function Invoke-Ssh {
    param(
        [Parameter(Mandatory)] [string] $Target,
        [Parameter(Mandatory)] [string] $Command,
        [switch] $AllowFailure,

        # Swallow all output. For probing whether the Pi is up yet: otherwise
        # every retry prints a connection error and buries the progress dots.
        [switch] $Quiet
    )

    $ssh = Get-SshTool ssh
    $args = @($script:SshCommonArgs)
    if ($Quiet) { $args += @('-o', 'BatchMode=yes') }
    $args += @($Target, $Command)

    $code = Invoke-Native -Exe $ssh -Arguments $args -Quiet:$Quiet
    if ($code -ne 0 -and -not $AllowFailure) {
        throw "command on $Target failed (exit $code): $Command"
    }
    return $code
}

# Get-ScpTarget builds the "user@host:path" argument for scp.
#
# An IPv6 address has to be bracketed there, or the colons in the address are
# read as the path separator. This matters in practice: a Pi that has not been
# given a DHCP lease is still reachable over its IPv6 link-local address, and
# that is exactly when one wants to copy files to it.
function Get-ScpTarget {
    param(
        [Parameter(Mandatory)] [string] $User,
        [Parameter(Mandatory)] [string] $PiHost,
        [Parameter(Mandatory)] [string] $Path
    )

    if ($PiHost -like '*:*') {
        return "${User}@[${PiHost}]:${Path}"
    }
    return "${User}@${PiHost}:${Path}"
}

function Invoke-Scp {
    param(
        [Parameter(Mandatory)] [string] $LocalPath,
        [Parameter(Mandatory)] [string] $User,
        [Parameter(Mandatory)] [string] $PiHost,
        [Parameter(Mandatory)] [string] $RemotePath
    )

    $scp = Get-SshTool scp
    $dest = Get-ScpTarget -User $User -PiHost $PiHost -Path $RemotePath
    $args = @('-q') + $script:SshCommonArgs + @($LocalPath, $dest)

    $code = Invoke-Native -Exe $scp -Arguments $args
    if ($code -ne 0) {
        throw "copying to $PiHost failed (exit $code). Can this machine reach it? Try: ssh ${User}@${PiHost}"
    }
}
