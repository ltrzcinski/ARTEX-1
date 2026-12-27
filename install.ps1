#Requires -Version 5.1
<#
.SYNOPSIS
    Windows entry point for the ARTEX installer.

.DESCRIPTION
    install.sh is ARTEX's own installer, and it is already Windows-aware
    (see INSTALL.md and README.md, "Docker Desktop on Windows and macOS"):
    it detects MINGW/MSYS/Cygwin, resolves the Docker Desktop named-pipe
    socket, and layers docker-compose.desktop.yml automatically. All it
    needs is a bash to run in. This script does not reimplement any of
    that Docker/socket/buildx logic - it only finds a bash (Git Bash,
    falling back to WSL2) and hands off to install.sh, so someone on
    Windows can double-click one thing instead of first having to know
    they need to open Git Bash specifically.

.PARAMETER Args
    Anything extra is passed straight through to install.sh (it currently
    takes none, but this keeps the wrapper forward-compatible).

.NOTES
    Run this from a normal PowerShell prompt, or double-click install.bat
    next to it. If PowerShell's execution policy blocks the script, run:
      powershell -ExecutionPolicy Bypass -File .\install.ps1
#>
[CmdletBinding()]
param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$ScriptArgs
)

$ErrorActionPreference = "Stop"
$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $scriptDir

function Write-InfoLine { param([string]$Message) Write-Host "[*] $Message" -ForegroundColor Cyan }
function Write-OkLine   { param([string]$Message) Write-Host "[+] $Message" -ForegroundColor Green }
function Write-WarnLine { param([string]$Message) Write-Host "[!] $Message" -ForegroundColor Yellow }
function Write-DieLine {
    param([string]$Message)
    Write-Host "[x] $Message" -ForegroundColor Red
    exit 1
}

# Confirm-Action mirrors install.sh's ask() y/n prompts (default yes, like
# install.sh's "Install Docker automatically? (y/n)"). Skipped entirely in
# a non-interactive host (e.g. launched from a CI-like runner) by assuming
# "no", so this never hangs waiting for input that will never come.
function Confirm-Action {
    param([string]$Prompt)
    if ([System.Environment]::UserInteractive -eq $false) { return $false }
    $answer = Read-Host "$Prompt (Y/n)"
    return ($answer -eq "" -or $answer -match '^[Yy]')
}

# Refresh-PathFromEnvironment re-reads Machine+User PATH into this process,
# so a winget install in this same run is usable without opening a new
# shell (winget itself updates the registry; the current process's $env:Path
# is a snapshot from when it started).
function Refresh-PathFromEnvironment {
    $machine = [System.Environment]::GetEnvironmentVariable("Path", "Machine")
    $user = [System.Environment]::GetEnvironmentVariable("Path", "User")
    $env:Path = @($machine, $user) -join ';'
}

$wingetCmd = Get-Command winget -ErrorAction SilentlyContinue

# Install-WithWinget installs one winget package id, accepting the source/
# package agreements non-interactively (winget itself still shows its own
# installer UI for some packages, e.g. Docker Desktop's license screen -
# that part cannot be skipped from here).
function Install-WithWinget {
    param([string]$Id, [string]$FriendlyName)
    Write-InfoLine "Installing $FriendlyName via winget ($Id)..."
    & winget install --id $Id -e --accept-source-agreements --accept-package-agreements
    $ok = ($LASTEXITCODE -eq 0)
    if ($ok) { Write-OkLine "$FriendlyName installed" } else { Write-WarnLine "$FriendlyName install via winget did not report success (exit $LASTEXITCODE)" }
    Refresh-PathFromEnvironment
    return $ok
}

Write-Host "=============================="
Write-Host "  ARTEX Install (Windows)"
Write-Host "=============================="

if (-not (Test-Path (Join-Path $scriptDir "install.sh"))) {
    Write-DieLine "install.sh not found next to this script; run install.ps1 from the ARTEX checkout root"
}

# ── 1) Docker Desktop ────────────────────────────────────────────────────
# install.sh installs Docker itself on supported Linux distros (ask() +
# get.docker.com); this does the Windows equivalent with winget when it is
# available (ships by default on Windows 10 1809+ and Windows 11). Docker
# Desktop's own installer still needs a manual first launch (license
# screen, WSL2 restart if it wasn't already enabled) - nothing can script
# past that part, so the script stops there and asks for a rerun.
$dockerCmd = Get-Command docker -ErrorAction SilentlyContinue
if (-not $dockerCmd) {
    Write-WarnLine "Docker was not found on PATH."
    if ($wingetCmd -and (Confirm-Action "Install Docker Desktop automatically via winget?")) {
        Install-WithWinget -Id "Docker.DockerDesktop" -FriendlyName "Docker Desktop" | Out-Null
        Write-Host ""
        Write-Host "Docker Desktop is installed but not started yet. Now:"
        Write-Host "  1) Launch Docker Desktop from the Start menu."
        Write-Host "  2) Accept its license/subscription screen if shown."
        Write-Host "  3) If it asks to enable WSL2, accept and restart Windows when prompted."
        Write-Host "  4) Wait until Docker Desktop shows 'Engine running'."
        Write-Host ""
        Write-DieLine "rerun this script once Docker Desktop is running"
    }
    Write-Host ""
    if (-not $wingetCmd) { Write-WarnLine "winget was not found, so Docker Desktop cannot be installed automatically." }
    Write-Host "Install Docker Desktop yourself: https://www.docker.com/products/docker-desktop/"
    Write-Host "It will offer to enable WSL2 if needed - accept that and restart when asked."
    Write-Host ""
    Write-DieLine "rerun this script after installing Docker Desktop and signing back in"
}

docker info *> $null
if ($LASTEXITCODE -ne 0) {
    Write-DieLine "Docker is installed but not responding. Start Docker Desktop, wait until it says 'Engine running', then rerun this script."
}
Write-OkLine "Docker detected and running"

# ── 2) Find a bash to run install.sh in ─────────────────────────────────
# Preference order: Git Bash (what INSTALL.md/README.md already document
# for Windows), then WSL2 (Docker Desktop requires WSL2 as its backend on
# most Windows installs, so it is very likely already present even without
# Git for Windows).
function Find-GitBash {
    $onPath = Get-Command bash.exe -ErrorAction SilentlyContinue
    if ($onPath -and ($onPath.Source -notmatch '\\System32\\')) {
        # Windows' own System32\bash.exe is the WSL launcher, not Git Bash;
        # anything else named bash.exe on PATH is assumed to be Git Bash.
        return $onPath.Source
    }
    $candidates = @(
        (Join-Path $Env:ProgramFiles "Git\bin\bash.exe"),
        (Join-Path $Env:ProgramFiles "Git\usr\bin\bash.exe"),
        (Join-Path ${Env:ProgramFiles(x86)} "Git\bin\bash.exe"),
        (Join-Path ${Env:ProgramFiles(x86)} "Git\usr\bin\bash.exe"),
        (Join-Path $Env:LocalAppData "Programs\Git\bin\bash.exe"),
        (Join-Path $Env:LocalAppData "Programs\Git\usr\bin\bash.exe")
    )
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path $candidate)) { return $candidate }
    }
    return $null
}

function ConvertTo-WslPath {
    param([string]$WindowsPath)
    try {
        $converted = (& wsl.exe wslpath -a ($WindowsPath -replace '\\', '/')) 2>$null
        if ($converted) { return $converted.Trim() }
    } catch {
        # fall through to the manual conversion below
    }
    $drive = $WindowsPath.Substring(0, 1).ToLowerInvariant()
    $rest = $WindowsPath.Substring(2) -replace '\\', '/'
    return "/mnt/$drive$rest"
}

$gitBash = Find-GitBash
$wsl = Get-Command wsl.exe -ErrorAction SilentlyContinue

if (-not $gitBash -and -not $wsl -and $wingetCmd -and (Confirm-Action "Neither Git Bash nor WSL2 was found. Install Git for Windows automatically via winget?")) {
    Install-WithWinget -Id "Git.Git" -FriendlyName "Git for Windows" | Out-Null
    $gitBash = Find-GitBash
    if (-not $gitBash) {
        Write-WarnLine "Git for Windows was installed, but bash.exe could not be found yet in this session."
        Write-DieLine "close this window, reopen it (so PATH picks up the new install), and rerun install.bat"
    }
}

if ($gitBash) {
    Write-OkLine "Using Git Bash: $gitBash"
    Write-Host ""
    & $gitBash "./install.sh" @ScriptArgs
    exit $LASTEXITCODE
}

if ($wsl) {
    Write-WarnLine "Git Bash was not found; falling back to WSL2."
    $wslDir = ConvertTo-WslPath $scriptDir
    Write-OkLine "Using WSL2, checkout seen as $wslDir"
    Write-Host ""
    $remoteArgs = ($ScriptArgs | ForEach-Object { "'$_'" }) -join ' '
    & wsl.exe bash -lc "cd '$wslDir' && ./install.sh $remoteArgs"
    exit $LASTEXITCODE
}

Write-WarnLine "Neither Git Bash nor WSL2 was found."
Write-Host ""
if (-not $wingetCmd) { Write-WarnLine "winget was not found, so neither could be installed automatically." }
Write-Host "install.sh needs a bash shell to run in. Install ONE of the following, then rerun this script:"
Write-Host "  - Git for Windows (includes Git Bash): https://git-scm.com/download/win"
Write-Host "  - WSL2: open PowerShell as Administrator and run 'wsl --install', then restart Windows"
Write-DieLine "no bash shell available"
