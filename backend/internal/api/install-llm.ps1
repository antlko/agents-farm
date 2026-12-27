# Agent Farm LLM node installer for Windows. Served by your farm at __PUBLIC_URL__/install-llm.ps1
#
# Open PowerShell (no administrator needed), then:
#   & ([scriptblock]::Create((irm __PUBLIC_URL__/install-llm.ps1))) -Token lreg_...
#
# The LLM node is a small program (farm-llm.exe) that tells the farm how much
# memory this PC uses and which models your local model server has (Strata,
# Ollama, LM Studio, llama.cpp, vLLM, Basalt or another OpenAI-compatible
# one), and, for Strata and Ollama, loads the model you choose in the dashboard. It takes no tasks. This script downloads it,
# checks its SHA-256 sum, stops a running copy and connects it to the farm.
# farm-llm itself then adds the minimized shortcut to your Startup folder and
# starts the node. Run this script again with no token to update the program: the
# connection is kept and the node is started again.
#
#   -Name NAME       the name shown in the dashboard (default: this computer's name)
#   -ModelApp APP    strata, ollama or openai (any OpenAI-compatible server);
#                    without it the program looks for the server itself
#   -ModelPort N     the port of the model server; without it the program looks
#   -NoAutostart     do not add the Startup shortcut
param(
    [ValidatePattern('^(lreg_[A-Za-z0-9_-]+)?$')]
    [string]$Token = '',
    [ValidatePattern('^[^"\x00-\x1f\x7f]{0,60}$')]
    [string]$Name = '',
    [ValidateSet('', 'strata', 'ollama', 'openai')]
    [string]$ModelApp = '',
    [ValidateRange(0, 65535)]
    [int]$ModelPort = 0,
    [switch]$NoAutostart
)

function Install-FarmLLM {
    $farm = '__PUBLIC_URL__'
    $file = 'farm-llm-windows-amd64.exe'
    $dir = Join-Path $env:LOCALAPPDATA 'FarmLLM'
    $exe = Join-Path $dir 'farm-llm.exe'
    $lock = Join-Path $dir 'run.lock'
    # Windows PowerShell 5.1 draws a progress bar that makes downloads very slow
    $ProgressPreference = 'SilentlyContinue'

    function Say([string]$Text) { Write-Host $Text }
    function Step([string]$Text) { Write-Host ''; Write-Host "== $Text" -ForegroundColor Cyan }
    # the farm-llm processes that run from $exe (a failure to read one is not an error)
    function Get-FarmLLM {
        @(Get-Process -Name 'farm-llm' -ErrorAction SilentlyContinue | Where-Object {
            try { $_.Path -and ($_.Path -eq $exe) } catch { $false }
        })
    }

    # 1. Windows
    Step 'Checking Windows'
    if ($env:OS -ne 'Windows_NT') { throw 'This installer is for Windows.' }
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    if ($arch -ne 'AMD64') { throw "This program is built for 64-bit Intel or AMD Windows (this one reports $arch)." }
    if (-not $env:LOCALAPPDATA) { throw 'LOCALAPPDATA is not set, so there is no place for the program.' }
    # Windows PowerShell 5.1 does not use TLS 1.2 by default
    try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12 } catch { }
    Say "PowerShell $($PSVersionTable.PSVersion), folder $dir"

    # 2. Download and check
    Step 'Downloading'
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $tmpExe = Join-Path $dir 'farm-llm.exe.download'
    $tmpSums = Join-Path $dir 'SHA256SUMS.download'
    try {
        # -OutFile: the farm sends these as application/octet-stream, which
        # Windows PowerShell 5.1 would hand over as bytes, not text
        Invoke-WebRequest -UseBasicParsing -Uri "$farm/dl/$file" -OutFile $tmpExe -ErrorAction Stop
        Invoke-WebRequest -UseBasicParsing -Uri "$farm/dl/SHA256SUMS" -OutFile $tmpSums -ErrorAction Stop
        $want = $null
        foreach ($line in (Get-Content -LiteralPath $tmpSums)) {
            if ($line -match '^([0-9a-fA-F]{64})\s+\*?(\S+)\s*$' -and $Matches[2] -eq $file) { $want = $Matches[1].ToLowerInvariant() }
        }
        if (-not $want) { throw "The farm's SHA256SUMS has no line for $file." }
        $got = (Get-FileHash -LiteralPath $tmpExe -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($got -ne $want) { throw "The downloaded program does not match its SHA-256 sum (got $got, expected $want). Nothing was installed." }
        Say "SHA-256 checked: $got"

        # 3. Stop the running copy, then put the new program in place
        Step 'Installing'
        $running = @(Get-FarmLLM)
        if ($running.Count -gt 0) {
            Say 'Stopping the running copy.'
            $running | Stop-Process -Force -ErrorAction SilentlyContinue
            foreach ($p in $running) { [void]$p.WaitForExit(10000) }
        }
        # A killed copy cannot remove its run.lock, and a new copy would take the
        # fresh file for a running one. Remove it once nothing runs any more.
        if (@(Get-FarmLLM).Count -eq 0) { Remove-Item -LiteralPath $lock -Force -ErrorAction SilentlyContinue }
        $moved = $false
        for ($try = 1; $try -le 10 -and -not $moved; $try++) {
            try { Move-Item -LiteralPath $tmpExe -Destination $exe -Force -ErrorAction Stop; $moved = $true }
            catch { Start-Sleep -Seconds 1 }
        }
        if (-not $moved) { throw "Could not replace $exe. Close farm-llm if it is open, then run this again." }
    } finally {
        Remove-Item -LiteralPath $tmpExe, $tmpSums -Force -ErrorAction SilentlyContinue
    }

    # 4. Connect to the farm and start. farm-llm setup owns the Startup shortcut
    # and starts the node; this script only passes the options on.
    Step 'Connecting'
    if ($Token) {
        $setup = @('setup', '--server', $farm, '--token', $Token)
        if ($ModelApp) { $setup += @('--model-app', $ModelApp) }
        if ($ModelPort -gt 0) { $setup += @('--model-port', "$ModelPort") }
        if ($Name) { $setup += @('--name', $Name) }
        if ($NoAutostart) { $setup += '--no-autostart' }
        & $exe @setup
        if ($LASTEXITCODE -ne 0) { throw "farm-llm setup failed (exit code $LASTEXITCODE). The lines above say why. If they say the token is still good, run the same command again; a token lasts one hour." }
    } else {
        $legacy = Join-Path ([Environment]::GetFolderPath('Startup')) 'Farm LLM.lnk'
        # a shortcut of an earlier version of this script would start a second copy
        Remove-Item -LiteralPath $legacy -Force -ErrorAction SilentlyContinue
        if (-not ((Test-Path -LiteralPath (Join-Path $dir 'config.json')) -and (Test-Path -LiteralPath (Join-Path $dir 'node.key')))) {
            throw 'This machine is not connected to the farm yet. Run this again with -Token lreg_... (create one in the dashboard: Connect a machine, Only a model).'
        }
        Say 'No token given: the program was updated and keeps its connection.'
        Step 'Starting'
        Start-Process -FilePath $exe -ArgumentList 'run' -WorkingDirectory $dir -WindowStyle Minimized
    }

    # 5. Make sure it runs (setup starts it; if that did not work, start it here)
    Step 'Checking that it runs'
    $up = $false
    for ($try = 1; $try -le 10 -and -not $up; $try++) {
        if (@(Get-FarmLLM).Count -gt 0) { $up = $true } else { Start-Sleep -Seconds 1 }
    }
    if (-not $up) {
        Say 'It is not running yet; starting it.'
        Start-Process -FilePath $exe -ArgumentList 'run' -WorkingDirectory $dir -WindowStyle Minimized
        Start-Sleep -Seconds 2
        if (@(Get-FarmLLM).Count -eq 0) { throw "farm-llm did not stay running. Run it in this window to see why: & '$exe' run" }
    }
    Step 'Done'
    Say 'The program runs in a minimized window. It shows up in the dashboard within a few seconds.'
    Say "Check it with: & '$exe' check"
    Say "Remove it with: & '$exe' uninstall"
}

try {
    Install-FarmLLM
} catch {
    Write-Host ''
    Write-Host "Error: $($_.Exception.Message)" -ForegroundColor Red
    # "exit" would close the user's window, so only mark the run as failed
    $global:LASTEXITCODE = 1
}
