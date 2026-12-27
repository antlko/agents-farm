# Agent Farm worker installer for Windows. Served by your farm at __PUBLIC_URL__/install.ps1
#
# Open PowerShell as administrator, then:
#   & ([scriptblock]::Create((irm __PUBLIC_URL__/install.ps1))) -Token reg_...
#
# The worker is the Linux program inside WSL2. This script prepares WSL2 with
# Ubuntu, installs Docker there, runs the Linux installer and adds a Windows task
# that keeps the worker running while you are signed in. It is safe to run again.
#
#   -DockerDesktop   use Docker Desktop (its WSL integration) instead of Docker inside Ubuntu;
#                    it is installed with winget when it is missing
#   -Distro NAME     another Ubuntu or Debian distribution (default: Ubuntu)
#   -NoAutostart     do not add the Windows task
param(
    [ValidatePattern('^(reg_[A-Za-z0-9_-]+)?$')]
    [string]$Token = '',
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._-]*$')]
    [string]$Distro = 'Ubuntu',
    [switch]$DockerDesktop,
    [switch]$NoAutostart
)

function Install-AgentFarmWorker {
    $taskName = 'Agent Farm worker'
    $env:WSL_UTF8 = '1'

    function Say([string]$Text) { Write-Host $Text }
    function Step([string]$Text) { Write-Host ''; Write-Host "== $Text" -ForegroundColor Cyan }

    function Test-Admin {
        $id = [Security.Principal.WindowsIdentity]::GetCurrent()
        (New-Object Security.Principal.WindowsPrincipal($id)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    }

    function Get-WslLines([string[]]$Arguments) {
        $out = & wsl.exe @Arguments
        if ($LASTEXITCODE -ne 0) { return @() }
        # an older wsl.exe answers in UTF-16: drop the zero bytes and the byte order mark
        @($out | ForEach-Object { ($_ -replace '[^\x20-\x7E]', '').Trim() } | Where-Object { $_ })
    }

    function Test-Distro { (Get-WslLines @('-l', '-q')) -contains $Distro }

    # Runs a shell script inside the distribution. It goes over as base64, so
    # Windows line endings and quoting cannot change it. Nothing is piped, so the
    # questions of the setup stay interactive. Read $LASTEXITCODE afterwards.
    function Invoke-Linux([string]$User, [string]$Script, [string]$Arguments) {
        $bytes = [Text.Encoding]::UTF8.GetBytes(($Script -replace "`r", ''))
        $b64 = [Convert]::ToBase64String($bytes)
        # no double quotes: Windows PowerShell 5 drops them from an argument, and a mktemp path needs none
        $line = 't=$(mktemp) && echo ' + $b64 + ' | base64 -d > $t && bash $t ' + $Arguments + '; c=$?; rm -f $t; exit $c'
        $wslArgs = @('-d', $Distro)
        if ($User) { $wslArgs += @('-u', $User) }
        & wsl.exe @wslArgs --exec bash -c $line
    }

    # 1. Windows
    Step 'Checking Windows'
    $os = Get-CimInstance Win32_OperatingSystem
    $build = [int]$os.BuildNumber
    $isServer = $os.ProductType -ne 1
    Say "$($os.Caption), build $build"
    if ($isServer) {
        if ($build -lt 20348) { throw 'Windows Server 2022 or newer is needed. On an older server run the worker in a Linux virtual machine.' }
        if ($DockerDesktop) { throw 'Docker Desktop does not run on Windows Server. Run this again without -DockerDesktop.' }
        Say 'Note: on a server that must work while nobody is signed in, a Linux virtual machine (Hyper-V) is the better choice.'
    } elseif ($build -lt 19041) {
        throw 'This Windows is too old for WSL2. Update Windows, then run this again.'
    }
    if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) { throw 'wsl.exe was not found. Update Windows, then run this again.' }

    # 2. WSL2 and Ubuntu
    Step "Checking WSL2 and $Distro"
    if (-not (Test-Distro)) {
        if (-not (Test-Admin)) { throw 'Installing WSL needs PowerShell started with "Run as administrator".' }
        Say "Installing WSL2 and $Distro. This takes a few minutes."
        Say "If Ubuntu asks for a new user name and password, choose them, then type exit."
        & wsl.exe --install -d $Distro
        $installed = $LASTEXITCODE
        if (-not (Test-Distro)) {
            if ($installed -ne 0) {
                throw "wsl --install failed (exit code $installed). Check that virtualization is on in the BIOS and that the internet works. If it asked for a restart, restart and run this again."
            }
            Say ''
            Say 'Windows has to finish the installation:'
            Say '  1. Restart Windows.'
            Say "  2. Open $Distro from the Start menu and create your user name and password."
            Say '  3. Run the same command again. A token works for one hour; take a new one in the dashboard if it ran out.'
            return
        }
    }
    $version = Get-WslLines @('-l', '-v') | ForEach-Object { if ($_ -match ('^\*?\s*' + [regex]::Escape($Distro) + '\s.*\s(\d)$')) { $Matches[1] } }
    if ($version -eq '1') {
        Say "Converting $Distro to WSL2."
        & wsl.exe --set-version $Distro 2
        if ($LASTEXITCODE -ne 0) { throw "Could not convert $Distro to WSL2. Check that virtualization is turned on in the BIOS." }
    }
    # wsl.exe may print its own notices first, so take the line that looks like the answer
    $userId = (Get-WslLines @('-d', $Distro, '--exec', 'id', '-u')) | Where-Object { $_ -match '^\d+$' } | Select-Object -First 1
    if (-not $userId) { throw "$Distro does not start. Open it from the Start menu, fix what it reports, then run this again." }
    if ($userId -eq '0') {
        throw "$Distro has no normal user yet. Open it from the Start menu and create one (the worker does not run as root), then run this again."
    }
    $user = (Get-WslLines @('-d', $Distro, '--exec', 'id', '-un')) | Where-Object { $_ -cmatch '^[a-z_][a-z0-9_.-]*\$?$' } | Select-Object -First 1
    if (-not $user) { throw "Could not read the user name in $Distro. Open it from the Start menu, fix what it reports, then run this again." }

    # 3. systemd, tools and Docker inside the distribution (as root)
    Step "Preparing $Distro"
    $prepare = @'
set -eu
user="$1"
mode="$2"
command -v apt-get >/dev/null 2>&1 || { echo "An Ubuntu or Debian distribution is needed." >&2; exit 20; }
# Docker Desktop cannot take over while Ubuntu has a Docker engine of its own
if [ "$mode" = desktop ] && command -v dockerd >/dev/null 2>&1; then
  exit 22
fi
if [ "$(ps -p 1 -o comm=)" != "systemd" ]; then
  touch /etc/wsl.conf
  if grep -qE '^[[:space:]]*systemd[[:space:]]*=' /etc/wsl.conf; then
    sed -i -E 's/^[[:space:]]*systemd[[:space:]]*=.*/systemd=true/' /etc/wsl.conf
  elif grep -qE '^\[boot\]' /etc/wsl.conf; then
    sed -i -E '/^\[boot\]/a systemd=true' /etc/wsl.conf
  else
    printf '\n[boot]\nsystemd=true\n' >>/etc/wsl.conf
  fi
  exit 10
fi
# right after a restart systemd may still be starting; "degraded" is common in WSL and fine
timeout 90 systemctl is-system-running --wait >/dev/null 2>&1 || true
export DEBIAN_FRONTEND=noninteractive
pkgs=""
command -v curl >/dev/null 2>&1 || pkgs="curl ca-certificates"
command -v git >/dev/null 2>&1 || pkgs="$pkgs git"
if [ "$mode" = engine ]; then
  if [ -e /usr/bin/docker ]; then
    case "$(readlink -f /usr/bin/docker)" in
      /mnt/wsl/*) exit 21 ;;
    esac
  else
    pkgs="$pkgs docker.io"
  fi
fi
if [ -n "$pkgs" ]; then
  apt-get update
  apt-get install -y $pkgs
fi
loginctl enable-linger "$user"
if [ "$mode" = engine ]; then
  systemctl enable --now docker
  if ! id -nG "$user" | tr ' ' '\n' | grep -qx docker; then
    usermod -aG docker "$user"
    exit 10
  fi
fi
'@
    $mode = 'engine'
    if ($DockerDesktop) { $mode = 'desktop' }
    for ($attempt = 1; $attempt -le 4; $attempt++) {
        Invoke-Linux 'root' $prepare "'$user' $mode"
        $code = $LASTEXITCODE
        if ($code -ne 10) { break }
        Say "Restarting $Distro so that the change takes effect."
        & wsl.exe --terminate $Distro
        Start-Sleep -Seconds 3
    }
    if ($code -eq 10) { throw "$Distro still asks for a restart. Run 'wsl --update', then 'wsl --shutdown', then this command again." }
    if ($code -eq 21) { throw "Docker in $Distro comes from Docker Desktop. Run this again with -DockerDesktop." }
    if ($code -eq 22) { throw "$Distro has a Docker engine of its own. To switch to Docker Desktop remove it first: open $Distro, run 'sudo apt-get remove -y docker.io' (its containers stop), then run this again." }
    if ($code -ne 0) { throw "Preparing $Distro failed (exit code $code). The lines above say why." }
    if ($DockerDesktop) {
        Step 'Docker Desktop'
        $app = @("$env:ProgramFiles\Docker\Docker\Docker Desktop.exe", "$env:LOCALAPPDATA\Programs\DockerDesktop\Docker Desktop.exe") |
            Where-Object { Test-Path $_ } | Select-Object -First 1
        Invoke-Linux '' 'docker version >/dev/null 2>&1' ''
        if ($LASTEXITCODE -ne 0) {
            if (-not $app) {
                if (-not (Get-Command winget.exe -ErrorAction SilentlyContinue)) {
                    throw 'Docker Desktop is not installed and winget is missing. Install Docker Desktop from https://www.docker.com/products/docker-desktop/ and run this again.'
                }
                if (-not (Test-Admin)) { throw 'Installing Docker Desktop needs PowerShell started with "Run as administrator".' }
                Say 'Installing Docker Desktop with winget. It is free for personal use and small companies; you accept its terms yourself.'
                & winget.exe install --exact --id Docker.DockerDesktop
                # winget also returns non-zero for "already installed" and "restart needed": go by what is on the disk
                $result = $LASTEXITCODE
                $app = "$env:ProgramFiles\Docker\Docker\Docker Desktop.exe"
                if (-not (Test-Path $app)) { throw "winget could not install Docker Desktop (exit code $result). Install it from docker.com and run this again." }
            }
            if (Test-Path $app) { Start-Process $app }
            Say "Waiting for Docker in $Distro, up to 5 minutes."
            Say "In the Docker Desktop window accept the terms. If nothing happens, turn on Settings, Resources, WSL integration for $Distro."
            for ($wait = 1; $wait -le 60; $wait++) {
                Start-Sleep -Seconds 5
                Invoke-Linux '' 'docker version >/dev/null 2>&1' ''
                if ($LASTEXITCODE -eq 0) { break }
            }
        }
        Say "Keep 'Start Docker Desktop when you sign in' turned on in its settings, or the worker has no Docker after a restart."
    }
    Invoke-Linux '' 'docker version >/dev/null' ''
    if ($LASTEXITCODE -ne 0) {
        if ($DockerDesktop) { throw "Docker does not answer in $Distro. If Windows was just asked to restart or sign out, do that. Then start Docker Desktop, turn on Settings, Resources, WSL integration for $Distro, and run this again." }
        throw "Docker does not answer in $Distro. Open it and run: docker version"
    }

    # 4. The worker: the same installer as on Linux, as your own user
    Step 'Installing the worker'
    $install = @'
set -eu
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
export DBUS_SESSION_BUS_ADDRESS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=$XDG_RUNTIME_DIR/bus}"
cd "$HOME"
i=0
while [ ! -S "$XDG_RUNTIME_DIR/bus" ] && [ "$i" -lt 30 ]; do
  i=$((i + 1))
  sleep 1
done
installer="$(curl -fsSL '__PUBLIC_URL__/install.sh')"
if [ -n "${1:-}" ]; then
  printf '%s\n' "$installer" | sh -s -- --token "$1"
else
  printf '%s\n' "$installer" | sh
fi
'@
    Invoke-Linux '' $install $Token
    if ($LASTEXITCODE -ne 0) { throw "The worker installer reported a problem (exit code $LASTEXITCODE). The lines above say why." }

    # 5. Keep it running: WSL stops a distribution nobody is using
    if (-not $NoAutostart) {
        Step 'Keeping the worker running'
        $account = "$env:USERDOMAIN\$env:USERNAME"
        $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -NonInteractive -WindowStyle Hidden -Command `"wsl.exe -d $Distro --exec sleep infinity`""
        $trigger = New-ScheduledTaskTrigger -AtLogOn -User $account
        $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
        $principal = New-ScheduledTaskPrincipal -UserId $account -LogonType Interactive
        try {
            # also every 5 minutes: after "wsl --shutdown" or an update it starts again; ignored while it runs.
            # Windows PowerShell 5.1 wants the duration spelled out.
            $again = New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Minutes 5) -RepetitionDuration (New-TimeSpan -Days 3650)
            Register-ScheduledTask -TaskName $taskName -Action $action -Trigger @($trigger, $again) -Settings $settings -Principal $principal -Force -ErrorAction Stop | Out-Null
            Start-ScheduledTask -TaskName $taskName -ErrorAction Stop
            Say "Added the Windows task '$taskName': it starts $Distro when you sign in."
        } catch {
            Write-Warning "Could not add the Windows task: $($_.Exception.Message)"
            Say 'Run this script again from PowerShell started as administrator, or the worker stops when the Ubuntu window closes.'
        }
    }

    Step 'Done'
    Say "The worker lives in $Distro. Check it there with: farm-node doctor"
    Say 'It does not work while the PC sleeps: turn sleep off in Settings, System, Power.'
}

try {
    Install-AgentFarmWorker
} catch {
    Write-Host ''
    Write-Host "Error: $($_.Exception.Message)" -ForegroundColor Red
    # "exit" would close the user's window, so only mark the run as failed
    $global:LASTEXITCODE = 1
}
