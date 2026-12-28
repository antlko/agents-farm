# Agent Farm LLM node installer for Windows. Served by your farm at __PUBLIC_URL__/install-llm.ps1
#
# Open PowerShell (no administrator needed), then:
#   & ([scriptblock]::Create((irm __PUBLIC_URL__/install-llm.ps1))) -Token lreg_...
#
# The LLM node is a small program (farm-llm.exe) that tells the farm how much
# memory this PC uses and which models your local model server has (Strata,
# Ollama, LM Studio, llama.cpp, vLLM, Basalt or another OpenAI-compatible
# one), and, for Strata and Ollama, loads the model you choose in the dashboard. It takes no tasks. This script downloads it,
# checks its SHA-256 sum, stops a running copy, connects it to the farm, adds a
# minimized shortcut to your Startup folder and starts the node. Run this script again with no token to update the program: the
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
    # The data (connection, key, lock) is in the same folder, or in FARM_LLM_HOME. The
    # shortcut and the start below run the same thing: a data folder of your own goes
    # into the arguments, because a sign-in may not have the variable.
    $data = $dir
    $runArgs = 'run'
    if ($env:FARM_LLM_HOME) {
        $data = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($env:FARM_LLM_HOME)
        $env:FARM_LLM_HOME = $data # farm-llm would read a relative path from another folder
        $quoted = $data
        if ($quoted.EndsWith('\')) { $quoted += '\' } # else the backslash would escape the quote
        $runArgs = 'run --home "' + $quoted + '"'
    }
    $lock = Join-Path $data 'run.lock'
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

    # 4. Connect to the farm. This script, not farm-llm, makes the Startup shortcut
    # and starts the node: a program that does that by itself alarms antivirus programs.
    Step 'Connecting'
    if ($Token) {
        $setup = @('setup', '--no-start', '--server', $farm, '--token', $Token)
        if ($ModelApp) { $setup += @('--model-app', $ModelApp) }
        if ($ModelPort -gt 0) { $setup += @('--model-port', "$ModelPort") }
        if ($Name) { $setup += @('--name', $Name) }
        if ($NoAutostart) { $setup += '--no-autostart' }
        & $exe @setup
        if ($LASTEXITCODE -ne 0) { throw "farm-llm setup failed (exit code $LASTEXITCODE). The lines above say why. If they say the token is still good, run the same command again; a token lasts one hour." }
        if ($NoAutostart) {
            Say 'No autostart (-NoAutostart).'
        } else {
            Step 'Autostart'
            try {
                if (-not $env:APPDATA) { throw 'APPDATA is not set.' }
                # the same folder and name as in farm-llm, whose uninstall removes it
                $startup = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Startup'
                New-Item -ItemType Directory -Force -Path $startup | Out-Null
                $lnk = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path $startup 'Agent Farm LLM node.lnk'))
                $lnk.TargetPath = $exe
                $lnk.Arguments = $runArgs
                $lnk.WorkingDirectory = $dir
                $lnk.WindowStyle = 7 # minimized
                $lnk.Description = 'Agent Farm LLM node'
                $lnk.Save()
                # a shortcut of an earlier version of this script would start a second copy
                Remove-Item -LiteralPath (Join-Path $startup 'Farm LLM.lnk') -Force -ErrorAction SilentlyContinue
                Say 'It starts minimized when you sign in.'
            } catch {
                Say "Could not make the Startup shortcut: $($_.Exception.Message)"
                Say "Start it yourself after sign-in: & '$exe' run"
            }
        }
    } else {
        $legacy = Join-Path ([Environment]::GetFolderPath('Startup')) 'Farm LLM.lnk'
        # a shortcut of an earlier version of this script would start a second copy
        Remove-Item -LiteralPath $legacy -Force -ErrorAction SilentlyContinue
        if (-not ((Test-Path -LiteralPath (Join-Path $data 'config.json')) -and (Test-Path -LiteralPath (Join-Path $data 'node.key')))) {
            throw 'This machine is not connected to the farm yet. Run this again with -Token lreg_... (create one in the dashboard: Connect a machine, Only a model).'
        }
        Say 'No token given: the program was updated and keeps its connection.'
    }

    # 5. Start it and make sure it stays up
    Step 'Starting'
    Start-Process -FilePath $exe -ArgumentList $runArgs -WorkingDirectory $dir -WindowStyle Minimized
    # an antivirus may hold a new program for some seconds before it runs
    for ($try = 1; $try -le 10 -and @(Get-FarmLLM).Count -eq 0; $try++) { Start-Sleep -Seconds 1 }
    Start-Sleep -Seconds 2
    if (@(Get-FarmLLM).Count -eq 0) { throw "farm-llm did not stay running. Run it in this window to see why: & '$exe' run" }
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
