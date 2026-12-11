[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'launch-codex.ps1')
$root = Join-Path ([IO.Path]::GetTempPath()) ('CodexLaunchSmoke_' + [Guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($root)
$originalEndpoint = $env:CODEX_APP_SERVER_WS_URL
$realWebSocket = ${function:Test-CodexLaunchWebSocket}
$script:checks = 0
function Assert-LaunchTest { param([bool]$OK, [string]$Name)
    if (-not $OK) { throw "FAIL: $Name" }; $script:checks++
}
function Write-Fixture { param([string]$Name, $Value)
    [IO.File]::WriteAllText((Join-Path $root $Name), ($Value | ConvertTo-Json -Depth 8))
}
$script:mockProcess = $null
$script:mockDesktop = @()
$script:mockPackages = @()
$script:sharedStatus = 'live'
$script:handshake = $true
function Get-CimInstance { param($ClassName, $Filter, $ErrorAction)
    if ($Filter -like 'ProcessId = *') { return $script:mockProcess }
    return $script:mockDesktop
}
function Get-AppxPackage { param($Name, $ErrorAction) return $script:mockPackages }
function Get-CodexAutoRetrySharedServerStatus { param($State, $ExpectedPort)
    if ($null -eq $State) { return [pscustomobject]@{ Status = 'missing'; Reason = 'state_missing'; Endpoint = $null } }
    return [pscustomobject]@{ Status = $script:sharedStatus; Reason = 'fixture'; Endpoint = 'ws://127.0.0.1:49622' }
}
function Test-CodexLaunchWebSocket { param($Endpoint) return $script:handshake }
try {
    $status = [pscustomobject]@{ desktop_launch_mode = 'process_scoped'; running = $true; pid = 123;
        started_at = [DateTimeOffset]::UtcNow.ToString('o'); last_scan_at = [DateTimeOffset]::UtcNow.ToString('o') }
    $config = @{ shared_app_server_enabled = $true; shared_app_server_requested = $true; shared_app_server_port = 49622 }
    Write-Fixture 'config.json' $config
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'missing status falls back'
    Write-Fixture 'status.json' @{ running = $true }
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Reason -eq 'legacy_or_missing_status') 'legacy schema falls back'
    Write-Fixture 'status.json' $status
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'missing worker executable falls back'
    [IO.File]::WriteAllText((Join-Path $root 'codex-auto-retry.exe'), 'test fixture, not executable')
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'dead worker falls back'
    $script:mockProcess = [pscustomobject]@{ ExecutablePath = Join-Path $root 'codex-auto-retry.exe';
        CommandLine = 'codex-auto-retry.exe run'; CreationDate = [DateTime]::UtcNow }
    Write-Fixture 'shared-server.json' @{ fixture = $true }
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'shared') 'healthy shared route without startup registry dependency'
    $script:mockProcess.CreationDate = [DateTime]::UtcNow.AddHours(-1)
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'reused worker PID refused'
    $script:mockProcess.CreationDate = [DateTime]::UtcNow
    $script:mockProcess.CommandLine = 'codex-auto-retry.exe mcp'
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'wrong worker command refused'
    $script:mockProcess.CommandLine = 'codex-auto-retry.exe run'
    $status.last_scan_at = [DateTimeOffset]::UtcNow.AddMinutes(-1).ToString('o')
    Write-Fixture 'status.json' $status
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'stale heartbeat falls back'
    $status.last_scan_at = [DateTimeOffset]::UtcNow.ToString('o'); $status.running = $false
    Write-Fixture 'status.json' $status
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') 'stopped service falls back'
    $status.running = $true; Write-Fixture 'status.json' $status
    foreach ($state in @('missing', 'invalid', 'unknown', 'stale')) {
        $script:sharedStatus = $state
        Assert-LaunchTest ((Get-CodexLaunchRoute $root).Mode -eq 'official') "shared $state falls back"
    }
    $script:sharedStatus = 'live'; $script:handshake = $false
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Reason -eq 'shared_handshake_failed') 'bad websocket falls back'
    $script:handshake = $true
    Assert-LaunchTest ((Get-CodexLaunchRoute $root -OfficialOnly).Mode -eq 'official') 'explicit official bypasses shared'
    Write-Fixture 'config.json' @{ shared_app_server_enabled = $false }
    Assert-LaunchTest ((Get-CodexLaunchRoute $root).Reason -eq 'shared_disabled') 'disabled shared falls back'
    Write-Fixture 'config.json' $config
    $exeMissing = $false
    try { Get-CodexDesktopExecutable | Out-Null } catch { $exeMissing = $true }
    Assert-LaunchTest $exeMissing 'missing app package fails explicitly'
    [void][IO.Directory]::CreateDirectory((Join-Path $root 'app'))
    $desktopExe = Join-Path $root 'app\ChatGPT.exe'
    [IO.File]::WriteAllText($desktopExe, 'test fixture, never launched')
    $script:mockPackages = @([pscustomobject]@{ InstallLocation = $root; Version = '1.0' })
    Assert-LaunchTest ((Get-CodexDesktopExecutable) -eq $desktopExe) 'current user package exact executable'
    Remove-Item -LiteralPath $desktopExe -Force
    $codexExe = Join-Path $root 'app\Codex.exe'
    [IO.File]::WriteAllText($codexExe, 'test fixture, never launched')
    Assert-LaunchTest ((Get-CodexDesktopExecutable) -eq $codexExe) 'new Codex executable fallback'
    Remove-Item -LiteralPath $codexExe -Force
    [IO.File]::WriteAllText($desktopExe, 'test fixture, never launched')
    Assert-CodexDesktopStopped $desktopExe
    $script:mockDesktop = @([pscustomobject]@{ Name = 'ChatGPT.exe'; ExecutablePath = $desktopExe })
    $refused = $false
    try { Assert-CodexDesktopStopped $desktopExe } catch { $refused = $true }
    Assert-LaunchTest $refused 'existing desktop rejected without stopping it'
    $waitRefused = $false
    $waitClock = [Diagnostics.Stopwatch]::StartNew()
    try { Wait-CodexDesktopStopped -TimeoutSeconds 1 } catch { $waitRefused = $true }
    Assert-LaunchTest ($waitRefused -and $waitClock.Elapsed.TotalSeconds -lt 3) 'wait-for-exit is bounded and non-destructive'
    $script:mockDesktop = @([pscustomobject]@{ Name = 'Codex.exe'; ExecutablePath = $null })
    $refused = $false
    try { Assert-CodexDesktopStopped $desktopExe } catch { $refused = $true }
    Assert-LaunchTest $refused 'unknown desktop identity rejected'

    $script:mockDesktop = @()
    $status | Add-Member -NotePropertyName shared_app_server_requested -NotePropertyValue $true
    $requestPath = Join-Path $root 'shared-recovery-request.json'
    $backendPath = Join-Path $root 'shared-server.json'
    foreach ($gate in @('shared_not_verified', 'worker_not_fresh', 'shared_handshake_failed')) {
        Remove-Item -LiteralPath $backendPath -Force -ErrorAction SilentlyContinue
        $status.last_scan_at = [DateTimeOffset]::UtcNow.ToString('o')
        Write-Fixture 'status.json' $status
        $script:requestCount = 0
        $script:fakeTick = 0
        & {
            function Start-Sleep { param([int]$Milliseconds)
                $script:fakeTick++
                $request = Read-CodexLaunchJson $requestPath
                if ($null -ne $request) {
                    $script:requestCount++
                    Remove-Item -LiteralPath $requestPath -Force
                    if ($script:requestCount -eq 1) {
                        if ($gate -eq 'worker_not_fresh') {
                            $status.last_scan_at = [DateTimeOffset]::UtcNow.AddSeconds(-16).ToString('o')
                            Write-Fixture 'status.json' $status
                        }
                        if ($gate -eq 'shared_handshake_failed') {
                            Write-Fixture 'shared-server.json' @{ fixture = $true }
                            $script:handshake = $false
                        }
                    }
                    Write-Fixture 'shared-recovery-result.json' @{ id = $request.id; reason = 'prepared' }
                }
                if ($script:fakeTick -eq 2) {
                    $status.last_scan_at = [DateTimeOffset]::UtcNow.ToString('o')
                    Write-Fixture 'status.json' $status
                    Write-Fixture 'shared-server.json' @{ fixture = $true }
                    $script:handshake = $true
                }
            }
            $attempts = [Collections.Generic.List[object]]::new()
            $route = Invoke-CodexLaunchRecovery $root $desktopExe $attempts
            Assert-LaunchTest ($script:requestCount -eq 1 -and $route.Mode -eq 'shared') "prepared then $gate settles with one request (requests=$script:requestCount, route=$($route.Reason))"
            $record = Read-CodexLaunchJson (Join-Path $root 'desktop-launch.json')
            $attempt = $record.recovery_attempts[0]
            Assert-LaunchTest ($record.reason -eq 'recovery_attempt_1' -and $attempt.route_reason -eq $gate -and $attempt.worker_reason -eq 'prepared') "checked record captures $gate"
            if ($gate -eq 'shared_not_verified') {
                Assert-LaunchTest ($attempt.route_detail -eq 'state_missing') 'checked record preserves shared verifier reason'
            }
            Write-CodexLaunchResult $root $route.Mode $route.Reason 'launch_requested' $route.Detail $attempts
            $record = Read-CodexLaunchJson (Join-Path $root 'desktop-launch.json')
            Assert-LaunchTest ($record.reason -eq 'verified' -and $record.recovery_attempts[0].route_reason -eq $gate) "final record preserves $gate"
        }
    }
    $attempts = [Collections.Generic.List[object]]::new()
    $route = Invoke-CodexLaunchRecovery $root $desktopExe $attempts
    Assert-LaunchTest ($route.Mode -eq 'shared' -and $attempts.Count -eq 0 -and -not (Test-Path -LiteralPath $requestPath)) 'healthy route reuses shared backend without recovery'

    Remove-Item -LiteralPath $backendPath -Force
    & {
        function Start-Sleep { param([int]$Milliseconds)
            $request = Read-CodexLaunchJson $requestPath
            $reason = if ($attempts.Count -eq 0) { 'worker_busy' } else { 'manual_recovery_required' }
            Remove-Item -LiteralPath $requestPath -Force
            Write-Fixture 'shared-recovery-result.json' @{ id = $request.id; reason = $reason }
        }
        $route = Invoke-CodexLaunchRecovery $root $desktopExe $attempts
        Write-CodexLaunchResult $root $route.Mode $route.Reason 'launch_requested' $route.Detail $attempts
        $record = Read-CodexLaunchJson (Join-Path $root 'desktop-launch.json')
        Assert-LaunchTest ($record.mode -eq 'official' -and $record.route_detail -eq 'state_missing') 'unverified route remains official'
        Assert-LaunchTest ($record.recovery_attempts.Count -eq 2 -and
            $record.recovery_attempts[0].reason -eq 'recovery_attempt_1' -and $record.recovery_attempts[0].worker_reason -eq 'worker_busy' -and
            $record.recovery_attempts[1].reason -eq 'recovery_attempt_2' -and $record.recovery_attempts[1].worker_reason -eq 'manual_recovery_required' -and
            $record.recovery_attempts[1].route_reason -eq 'shared_not_verified') 'final record retains both unsuccessful attempts'
    }

    # Exercise the real child environment path using PowerShell, never Codex.
    $env:CODEX_APP_SERVER_WS_URL = 'ws://127.0.0.1:1'
    $powershell = Join-Path $PSHOME 'powershell.exe'
    if (-not (Test-Path -LiteralPath $powershell)) { $powershell = (Get-Process -Id $PID).Path }
    foreach ($mode in @('official', 'shared')) {
        $route = [pscustomobject]@{ Mode = $mode; Endpoint = 'ws://127.0.0.1:49622' }
        $start = New-CodexDesktopStartInfo $powershell $route
        $start.CreateNoWindow = $true; $start.RedirectStandardOutput = $true
        $start.EnvironmentVariables['CODEX_LAUNCH_SMOKE_PRESERVE'] = 'unchanged'
        $command = '[Console]::Write($env:CODEX_APP_SERVER_WS_URL + "|" + $env:CODEX_LAUNCH_SMOKE_PRESERVE)'
        $start.Arguments = '-NoProfile -NonInteractive -EncodedCommand ' + [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($command))
        $child = [Diagnostics.Process]::Start($start)
        try {
            Assert-LaunchTest ($child.WaitForExit(15000)) "child $mode exited"
            $output = $child.StandardOutput.ReadToEnd()
            $expected = if ($mode -eq 'official') { '|unchanged' } else { 'ws://127.0.0.1:49622|unchanged' }
            Assert-LaunchTest ($output -eq $expected) "child $mode environment isolated"
        } finally {
            if (-not $child.HasExited) { $child.Kill(); [void]$child.WaitForExit(3000) }
            $child.Dispose()
        }
        Assert-LaunchTest ($env:CODEX_APP_SERVER_WS_URL -eq 'ws://127.0.0.1:1') 'parent endpoint unchanged'
    }
    Write-CodexLaunchResult $root 'official' 'test' 'started'
    Write-CodexLaunchResult $root 'shared' 'verified' 'started'
    Assert-LaunchTest ((Read-CodexLaunchJson (Join-Path $root 'desktop-launch.json')).mode -eq 'shared') 'bounded atomic result replaced'
    Assert-LaunchTest (@(Get-ChildItem -LiteralPath $root -Filter '*.tmp').Count -eq 0) 'atomic temporary files cleaned'
    $lock = Enter-CodexLaunchLock
    try {
        $start = New-CodexDesktopStartInfo $powershell ([pscustomobject]@{ Mode = 'official'; Endpoint = $null })
        $start.CreateNoWindow = $true; $start.RedirectStandardOutput = $true
        $start.EnvironmentVariables['LAUNCH_TEST_SCRIPT'] = Join-Path $PSScriptRoot 'launch-codex.ps1'
        $command = '. $env:LAUNCH_TEST_SCRIPT; try { $m = Enter-CodexLaunchLock; $m.ReleaseMutex(); $m.Dispose(); [Console]::Write("unexpected") } catch { [Console]::Write("blocked") }'
        $start.Arguments = '-NoProfile -NonInteractive -EncodedCommand ' + [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($command))
        $child = [Diagnostics.Process]::Start($start)
        try {
            Assert-LaunchTest ($child.WaitForExit(5000)) 'concurrent launcher returns within bound'
            Assert-LaunchTest ($child.StandardOutput.ReadToEnd() -eq 'blocked') 'concurrent launch refused by native mutex'
        } finally {
            if (-not $child.HasExited) { $child.Kill(); [void]$child.WaitForExit(3000) }
            $child.Dispose()
        }
    } finally { $lock.ReleaseMutex(); $lock.Dispose() }
    ${function:Test-CodexLaunchWebSocket} = $realWebSocket
    $probeListener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $probeListener.Start()
    $refusedEndpoint = 'ws://127.0.0.1:' + $probeListener.LocalEndpoint.Port
    $probeListener.Stop()
    $clock = [Diagnostics.Stopwatch]::StartNew()
    Assert-LaunchTest (-not (Test-CodexLaunchWebSocket $refusedEndpoint)) 'real refused endpoint fails'
    Assert-LaunchTest ($clock.Elapsed.TotalSeconds -lt 5) 'real handshake bounded'
    $mixedPath = 'C:\Users\u\Documents\PowerShell\Modules;C:\Program Files\PowerShell\Modules;C:\Program Files\PowerShell\7\Modules;' +
        'c:\program files\windowsapps\microsoft.powershell_7.7.1.0_x64__8wekyb3d8bbwe\Modules;C:\Users\u\Documents\WindowsPowerShell\Modules;' +
        'C:\Program Files\WindowsPowerShell\Modules;C:\WINDOWS\system32\WindowsPowerShell\v1.0\Modules;D:\Custom\Modules'
    Assert-LaunchTest ((Get-CodexAutoRetryWindowsPowerShellModulePath $mixedPath) -eq
        ('C:\Users\u\Documents\WindowsPowerShell\Modules;C:\Program Files\WindowsPowerShell\Modules;' +
        'C:\WINDOWS\system32\WindowsPowerShell\v1.0\Modules;D:\Custom\Modules')) 'only PowerShell 7 module paths are dropped for 5.1'
    $windowsPowerShell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $pwsh = Get-Command pwsh -ErrorAction SilentlyContinue
    if ((Test-Path -LiteralPath $windowsPowerShell) -and $pwsh) {
        # A launcher started from PowerShell 7 inherits its module path; hashing must still work there.
        $pwshModules = Join-Path (Split-Path -Parent $pwsh.Source) 'Modules'
        $probe = Join-Path $root 'module-path-probe.ps1'
        $probeOut = Join-Path $root 'module-path-probe.txt'
        [IO.File]::WriteAllText($probe, ("Set-StrictMode -Version 2`r`n. '" + (Join-Path $PSScriptRoot 'launch-codex.ps1') +
            "'`r`ntry { [IO.File]::WriteAllText('" + $probeOut + "', [string](Get-FileHash -LiteralPath `$PSCommandPath -Algorithm SHA256).Hash) }" +
            " catch { [IO.File]::WriteAllText('" + $probeOut + "', 'ERR') }"), (New-Object Text.UTF8Encoding($true)))
        $savedModulePath = $env:PSModulePath
        try {
            $env:PSModulePath = $pwshModules + ';' + $savedModulePath
            Start-Process -FilePath $windowsPowerShell -ArgumentList @('-NoLogo', '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $probe) -WindowStyle Hidden -Wait
        } finally { $env:PSModulePath = $savedModulePath }
        Assert-LaunchTest ((Test-Path -LiteralPath $probeOut) -and ((Get-Content -LiteralPath $probeOut -Raw) -match '^[0-9A-F]{64}$')) 'launcher started with PowerShell 7 module path can still hash'
    }
    $hashFile = Join-Path $root 'hash-target.bin'
    [IO.File]::WriteAllBytes($hashFile, [byte[]](1, 2, 3))
    Assert-LaunchTest ((Get-CodexAutoRetryFileSha256 $hashFile) -eq '039058c6f2c0cb492c533b0a4d14ef77cc0f78abccced5287d84a1a2011cfb81') 'executable hash needs no cmdlet module'
    [pscustomobject]@{ Status = 'safe launcher verified'; Checks = $script:checks; RealCodexLaunched = $false }
} finally {
    $env:CODEX_APP_SERVER_WS_URL = $originalEndpoint
    $resolved = [IO.Path]::GetFullPath($root)
    $tempBase = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\CodexLaunchSmoke_'
    if ($resolved.StartsWith($tempBase, [StringComparison]::OrdinalIgnoreCase)) {
        Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
    }
}
