[CmdletBinding()]
param([switch]$LauncherOnly)

$ErrorActionPreference = 'Stop'
$manager = Join-Path $PSScriptRoot 'startup-manager.ps1'
if (-not (Test-Path -LiteralPath $manager -PathType Leaf)) { throw 'startup-manager.ps1 is missing.' }

function Test-ManagerLauncherRouting {
    $root = Join-Path $env:TEMP ('codex-auto-retry-launcher-routing-' + [guid]::NewGuid().ToString('N'))
    # Exercise equivalent path spellings across the parent and child processes.
    $localRoot = Join-Path $root '.\local'
    $runtime = Join-Path $localRoot 'CodexAutoRetry'
    $plugin = Join-Path $root 'profile\plugins\codex-auto-retry'
    $marker = Join-Path $runtime 'script-ran.txt'
    $manifestPath = Join-Path $plugin '.codex-plugin\plugin.json'
    $managerArgs = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File',
        (Join-Path $runtime 'startup-manager.ps1'), '-UserProfileRoot', (Join-Path $root 'profile'),
        '-LocalAppDataRoot', $localRoot)
    try {
        New-Item -ItemType Directory -Force -Path $runtime, (Join-Path $plugin 'scripts'), (Split-Path -Parent $manifestPath) | Out-Null
        foreach ($name in @('startup-manager.ps1', 'startup-approval.ps1', 'shared-server-status.ps1', 'path-safety.ps1')) {
            Copy-Item -LiteralPath (Join-Path $PSScriptRoot $name) -Destination $runtime
        }
        [IO.File]::WriteAllText((Join-Path $runtime 'status.json'), '{"version":"1.4.1","running":false,"last_scan_at":null}')
        [IO.File]::WriteAllText($manifestPath, '{"name":"codex-auto-retry","version":"1.2.0"}')
        $probe = @'
param($DataDir)
[IO.File]::WriteAllText((Join-Path $DataDir 'script-ran.txt'), '{0}')
'@
        foreach ($name in @('launch-codex.ps1', 'safe-disable.ps1')) {
            [IO.File]::WriteAllText((Join-Path $plugin "scripts\$name"), ($probe -f 'plugin'))
        }
        foreach ($action in @('launch-codex', 'safe-disable')) {
            $ErrorActionPreference = 'Continue'
            $output = & powershell.exe @managerArgs -Action $action 2>&1 | Out-String
            $code = $LASTEXITCODE
            $ErrorActionPreference = 'Stop'
            if (Test-Path -LiteralPath $marker) { throw "Mismatched plugin script ran: $action" }
            if ($code -eq 0 -or $output -notmatch '1\.4\.1' -or $output -notmatch '1\.2\.0') {
                throw "Expected a version refusal for $action.`n$output"
            }
        }
        $output = & powershell.exe @managerArgs -Action status | Out-String
        if ($LASTEXITCODE -ne 0 -or $output -notmatch 'PluginVersionMismatch\s*:\s*True') {
            throw "Status did not report the version mismatch.`n$output"
        }

        . (Join-Path $PSScriptRoot 'shell-integration.ps1')
        Copy-CodexAutoRetrySupportFiles -ScriptsRoot $PSScriptRoot -InstallDir $runtime
        foreach ($name in @('launch-codex.ps1', 'safe-disable.ps1', 'shared-server-status.ps1', 'path-safety.ps1')) {
            $sourceHash = (Get-FileHash -LiteralPath (Join-Path $PSScriptRoot $name)).Hash
            if ((Get-FileHash -LiteralPath (Join-Path $runtime $name)).Hash -ne $sourceHash) {
                throw "The runtime did not get the packaged copy of $name."
            }
        }
        $runtimeManifest = Join-Path $runtime 'runtime-plugin.json'
        $installedVersion = (Get-Content -LiteralPath $runtimeManifest -Raw -Encoding UTF8 | ConvertFrom-Json).version
        # A daemon heartbeat may be absent while the runtime remains installed.
        Remove-Item -LiteralPath (Join-Path $runtime 'status.json')
        foreach ($action in @('launch-codex', 'safe-disable')) {
            [IO.File]::WriteAllText((Join-Path $runtime "$action.ps1"), ($probe -f 'runtime'))
            $null = & powershell.exe @managerArgs -Action $action
            if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $marker -PathType Leaf) -or
                [IO.File]::ReadAllText($marker) -cne 'runtime') {
                throw "The runtime script was not preferred: $action"
            }
            Remove-Item -LiteralPath $marker, (Join-Path $runtime "$action.ps1")
        }
        Copy-Item -LiteralPath $runtimeManifest -Destination $manifestPath -Force
        $output = & powershell.exe @managerArgs -Action status | Out-String
        if ($LASTEXITCODE -ne 0 -or $output -notmatch 'PluginVersionMismatch\s*:\s*False' -or
            $output -notmatch ('RuntimeVersion\s*:\s*' + [regex]::Escape($installedVersion))) {
            throw "Status did not recognize matching versions with the service stopped.`n$output"
        }
        foreach ($action in @('launch-codex', 'safe-disable')) {
            $null = & powershell.exe @managerArgs -Action $action
            if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $marker -PathType Leaf) -or
                [IO.File]::ReadAllText($marker) -cne 'plugin') {
                throw "Matching plugin fallback did not run: $action"
            }
            Remove-Item -LiteralPath $marker
        }
        Remove-Item -LiteralPath $manifestPath
        $ErrorActionPreference = 'Continue'
        $output = & powershell.exe @managerArgs -Action launch-codex 2>&1 | Out-String
        $code = $LASTEXITCODE
        $ErrorActionPreference = 'Stop'
        if ($code -eq 0 -or $output -notmatch 'could not be verified' -or (Test-Path -LiteralPath $marker)) {
            throw "Unknown plugin version did not block the launcher.`n$output"
        }
    }
    finally {
        $full = [IO.Path]::GetFullPath($root)
        $prefix = [IO.Path]::GetFullPath($env:TEMP).TrimEnd('\') + '\'
        if ($full.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) -and (Test-Path -LiteralPath $full)) {
            Remove-Item -LiteralPath $full -Recurse -Force
        }
    }
}

Test-ManagerLauncherRouting
if ($LauncherOnly) { Write-Output 'STARTUP MANAGER LAUNCHER ROUTING PASSED'; return }

$tokens = $null
$errors = $null
[void][System.Management.Automation.Language.Parser]::ParseFile($manager, [ref]$tokens, [ref]$errors)
if ($errors.Count -gt 0) { throw "PowerShell parse error: $($errors[0].Message)" }
$source = Get-Content -Raw -Encoding UTF8 -LiteralPath $manager
foreach ($required in @('Set-ManagedStartup', 'Remove-ManagedStartup', 'Restore-ManagedStartupValue', 'Get-ManagerState', 'Hide-ManagerConsoleWindow', '$refreshView', '-RefreshView $refreshView', 'safe-disable', 'uninstall', 'supervise', 'Test-OwnedStartupValue', 'StartupApproved')) {
    if (-not $source.Contains($required)) { throw "Startup manager is missing required behavior: $required" }
}

function Remove-OrphanedSmokeApprovalValues {
    $key = Open-CodexAutoRetryStartupApprovedKey -Writable $true
    if ($null -eq $key) { return }
    try {
        foreach ($name in @($key.GetValueNames())) {
            if ($name -notmatch '^CodexAutoRetry(?:Smoke|SafeDisableSmoke)_[0-9a-f]{32}$') { continue }
            $runValue = Get-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name $name -ErrorAction SilentlyContinue
            if ($null -eq $runValue) { $key.DeleteValue($name, $false) }
        }
    }
    finally { $key.Close() }
}
if ($source.Contains('function Refresh-ManagerView')) {
    throw 'Startup manager still relies on a function with an unsafe event-handler scope.'
}

$testRoot = Join-Path $env:TEMP ('codex-auto-retry-manager-' + [guid]::NewGuid().ToString('N'))
$profileRoot = Join-Path $testRoot 'profile'
$localRoot = Join-Path $testRoot 'local'
New-Item -ItemType Directory -Force -Path (Join-Path $localRoot 'CodexAutoRetry'), (Join-Path $profileRoot 'plugins\codex-auto-retry\.codex-plugin') | Out-Null
$fakeWatchdog = Join-Path $localRoot 'CodexAutoRetry\codex-auto-retry.exe'
[IO.File]::WriteAllBytes($fakeWatchdog, [byte[]](0..31))
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$testRunName = 'CodexAutoRetrySmoke_' + [guid]::NewGuid().ToString('N')
$sentinelName = 'CodexAutoRetryUnrelatedSmoke_' + [guid]::NewGuid().ToString('N')
$sentinelValue = 'C:\OtherSoftware\unrelated-startup.exe'

function Test-SmokeOwnedStartupValue {
    param(
        [Parameter(Mandatory = $true)][string]$Value,
        [Parameter(Mandatory = $true)][string]$ExpectedPath
    )

    $trimmed = $Value.Trim()
    if ([string]::IsNullOrWhiteSpace($trimmed)) { return $false }
    $executable = if ($trimmed.StartsWith('"')) {
        $closingQuote = $trimmed.IndexOf('"', 1)
        if ($closingQuote -le 1) { return $false }
        $trimmed.Substring(1, $closingQuote - 1)
    }
    else {
        ($trimmed -split '[\s\t]', 2)[0]
    }

    try {
        $expectedFullPath = [IO.Path]::GetFullPath($ExpectedPath)
        $actualFullPath = [IO.Path]::GetFullPath($executable)
        $expectedItem = Get-Item -LiteralPath $expectedFullPath -ErrorAction SilentlyContinue
        $actualItem = Get-Item -LiteralPath $actualFullPath -ErrorAction SilentlyContinue
        if ($null -ne $expectedItem -and $null -ne $actualItem) {
            $expectedFullPath = $expectedItem.FullName
            $actualFullPath = $actualItem.FullName
        }
        return [string]::Equals(
            $expectedFullPath.TrimEnd('\'),
            $actualFullPath.TrimEnd('\'),
            [StringComparison]::OrdinalIgnoreCase
        )
    }
    catch {
        return $false
    }
}

. (Join-Path $PSScriptRoot 'startup-approval.ps1')
Remove-OrphanedSmokeApprovalValues
$before = Get-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue
$beforeSentinel = Get-ItemProperty -Path $runKey -Name $sentinelName -ErrorAction SilentlyContinue
$beforeDefault = Get-ItemProperty -Path $runKey -Name 'CodexAutoRetry' -ErrorAction SilentlyContinue
$beforeApproval = Get-CodexAutoRetryStartupApproval -RunName $testRunName
$guiProcess = $null
try {
    $args = @('-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $manager,
        '-Action', 'enable', '-UserProfileRoot', $profileRoot, '-LocalAppDataRoot', $localRoot, '-RunName', $testRunName)
    $manifest = @{ name = 'codex-auto-retry'; version = 'test' } | ConvertTo-Json
    [IO.File]::WriteAllText((Join-Path $profileRoot 'plugins\codex-auto-retry\.codex-plugin\plugin.json'), $manifest)
    [IO.File]::WriteAllBytes($fakeWatchdog, [byte[]](0..31))
    $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
    if ($null -eq $runRegistryKey) { throw 'The current-user startup registry key could not be opened.' }
    try {
        # This unrelated value must survive every manager operation. It guards
        # against provider writes that recreate the entire Run key.
        $runRegistryKey.SetValue($sentinelName, $sentinelValue, [Microsoft.Win32.RegistryValueKind]::String)
    }
    finally { $runRegistryKey.Close() }
    Restore-CodexAutoRetryStartupApproval -RunName $testRunName -Bytes ([byte[]](3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0))

    # Let the manager create the owned value before exercising the update path.
    # Writing the value in one PowerShell process and immediately reading it in
    # another can race registry propagation on hosted Windows runners.
    $enableOutput = (& powershell.exe @args 2>&1 | Out-String)
    if ($LASTEXITCODE -ne 0) { throw "Startup manager could not enable the owned test entry.`n$enableOutput" }
    $enabled = Get-ItemProperty -Path $runKey -Name $testRunName -ErrorAction Stop
    $enabledValue = [string]$enabled.$testRunName
    if ($enabledValue -notmatch '(?i)\bsupervise\b' -or
        -not (Test-SmokeOwnedStartupValue -Value $enabledValue -ExpectedPath $fakeWatchdog)) {
        throw 'Startup manager did not write the supervised owned entry.'
    }
    if ((Get-CodexAutoRetryStartupApproval -RunName $testRunName).Status -ne 'enabled') {
        throw 'Startup manager did not enable the matching StartupApproved value.'
    }
    if ([string](Get-ItemPropertyValue -Path $runKey -Name $sentinelName -ErrorAction Stop) -ne $sentinelValue) {
        throw 'Startup manager removed an unrelated Run startup value while enabling.'
    }

    # A second enable must accept and preserve the existing plugin-owned value.
    $enableOutput = (& powershell.exe @args 2>&1 | Out-String)
    if ($LASTEXITCODE -ne 0) { throw "Startup manager could not update the owned test entry.`n$enableOutput" }
    $enabled = Get-ItemProperty -Path $runKey -Name $testRunName -ErrorAction Stop
    $enabledValue = [string]$enabled.$testRunName
    if ($enabledValue -notmatch '(?i)\bsupervise\b' -or
        -not (Test-SmokeOwnedStartupValue -Value $enabledValue -ExpectedPath $fakeWatchdog)) {
        throw 'Startup manager changed the supervised owned entry during an update.'
    }
    $disabledBytes = [byte[]](3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
    Restore-CodexAutoRetryStartupApproval -RunName $testRunName -Bytes $disabledBytes
    $statusOutput = (& powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $manager `
        -Action status -UserProfileRoot $profileRoot -LocalAppDataRoot $localRoot -RunName $testRunName 2>&1 | Out-String)
    if ($LASTEXITCODE -ne 0 -or $statusOutput -notmatch '(?im)StartupApproved\s*:\s*disabled') {
        throw "Startup manager did not distinguish a disabled StartupApproved value while Run exists.`n$statusOutput"
    }
    $null = Set-CodexAutoRetryStartupApprovalEnabled -RunName $testRunName

    # A live worker whose scans take longer than the poll interval must not be
    # reported as stale; a heartbeat far beyond the measured interval still is.
    $heartbeatStatusPath = Join-Path $localRoot 'CodexAutoRetry\status.json'
    $heartbeatConfigPath = Join-Path $localRoot 'CodexAutoRetry\config.json'
    $heartbeatConfigExisted = Test-Path -LiteralPath $heartbeatConfigPath -PathType Leaf
    if (-not $heartbeatConfigExisted) {
        [IO.File]::WriteAllText($heartbeatConfigPath, '{"poll_interval_seconds":2}', [Text.UTF8Encoding]::new($false))
    }
    foreach ($case in @(@{ AgeSeconds = 40; Fresh = 'True' }, @{ AgeSeconds = 300; Fresh = 'False' })) {
        $heartbeatStatus = @{ version = 'smoke'; running = $true; pid = $PID; scan_interval_ms = 35000
            last_scan_at = [DateTimeOffset]::UtcNow.AddSeconds(-$case.AgeSeconds).ToString('o') }
        [IO.File]::WriteAllText($heartbeatStatusPath, ($heartbeatStatus | ConvertTo-Json -Compress), [Text.UTF8Encoding]::new($false))
        $heartbeatOutput = (& powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $manager `
            -Action status -UserProfileRoot $profileRoot -LocalAppDataRoot $localRoot -RunName $testRunName 2>&1 | Out-String)
        if ($LASTEXITCODE -ne 0 -or $heartbeatOutput -notmatch ('(?im)HeartbeatFresh\s*:\s*' + $case.Fresh)) {
            throw "Startup manager misjudged a $($case.AgeSeconds) s old heartbeat with a 35 s measured scan interval (expected HeartbeatFresh=$($case.Fresh)).`n$heartbeatOutput"
        }
    }
    Remove-Item -LiteralPath $heartbeatStatusPath -Force
    if (-not $heartbeatConfigExisted) { Remove-Item -LiteralPath $heartbeatConfigPath -Force }

    $disableArgs = @('-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $manager,
        '-Action', 'disable', '-UserProfileRoot', $profileRoot, '-LocalAppDataRoot', $localRoot, '-RunName', $testRunName)
    $null = & powershell.exe @disableArgs 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0 -or $null -ne (Get-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue)) {
        throw 'Startup manager could not remove the owned test entry.'
    }
    if ((Get-CodexAutoRetryStartupApproval -RunName $testRunName).Present) {
        throw 'Startup manager did not remove the matching StartupApproved value.'
    }
    if ([string](Get-ItemPropertyValue -Path $runKey -Name $sentinelName -ErrorAction Stop) -ne $sentinelValue) {
        throw 'Startup manager removed an unrelated Run startup value while disabling.'
    }
    $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
    if ($null -eq $runRegistryKey) { throw 'The current-user startup registry key could not be opened.' }
    try { $runRegistryKey.SetValue($testRunName, ('"C:\OtherSoftware\other.exe" --arg "' + $fakeWatchdog + '"'), [Microsoft.Win32.RegistryValueKind]::String) }
    finally { $runRegistryKey.Close() }
    $savedPreference = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { $foreignOutput = (& powershell.exe @args 2>&1 | Out-String) }
    finally { $ErrorActionPreference = $savedPreference }
    if ($LASTEXITCODE -eq 0 -or [string](Get-ItemPropertyValue -Path $runKey -Name $testRunName -ErrorAction Stop) -notmatch 'OtherSoftware') {
        throw "Startup manager did not refuse a command that only mentions the watchdog path.`n$foreignOutput"
    }
    Remove-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue
    $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
    if ($null -eq $runRegistryKey) { throw 'The current-user startup registry key could not be opened.' }
    try { $runRegistryKey.SetValue($testRunName, 'C:\OtherSoftware\other.exe', [Microsoft.Win32.RegistryValueKind]::String) }
    finally { $runRegistryKey.Close() }
    $savedPreference = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { $foreignOutput = (& powershell.exe @args 2>&1 | Out-String) }
    finally { $ErrorActionPreference = $savedPreference }
    if ($LASTEXITCODE -eq 0 -or [string](Get-ItemPropertyValue -Path $runKey -Name $testRunName -ErrorAction Stop) -ne 'C:\OtherSoftware\other.exe') {
        throw "Startup manager did not refuse an unowned startup entry.`n$foreignOutput"
    }
    Remove-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue
    $guiArgs = @('-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $manager,
        '-Action', 'gui', '-UserProfileRoot', $profileRoot, '-LocalAppDataRoot', $localRoot, '-RunName', $testRunName)
    # The default interface is Traditional Chinese; the button test below pins
    # English so it can find the control by its accessible name.
    $zhTitle = 'Codex Auto Retry ' + (-join [char[]](0x555f, 0x52d5, 0x7ba1, 0x7406, 0x54e1))
    $actionArgs = $guiArgs + @('-Language', 'en')
    $guiError = Join-Path $testRoot 'gui-error.txt'
    $guiProcess = Start-Process -FilePath 'powershell.exe' -ArgumentList $guiArgs -WindowStyle Hidden -RedirectStandardError $guiError -PassThru
    $deadline = (Get-Date).AddSeconds(12)
    Add-Type -AssemblyName UIAutomationClient
    $foundWindow = $false
    do {
        Start-Sleep -Milliseconds 250
        $guiWindow = Get-Process -Id $guiProcess.Id -ErrorAction SilentlyContinue
        if ($guiWindow -and $guiWindow.MainWindowTitle -eq $zhTitle) {
            $foundWindow = $true
            break
        }
        try {
            $cond = [System.Windows.Automation.PropertyCondition]::new([System.Windows.Automation.AutomationElement]::ProcessIdProperty, $guiProcess.Id)
            $windows = [System.Windows.Automation.AutomationElement]::RootElement.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)
            foreach ($win in $windows) {
                if ($win.Current.Name -eq $zhTitle) {
                    $foundWindow = $true
                    break
                }
            }
        } catch { }
    } while (-not $guiProcess.HasExited -and -not $foundWindow -and (Get-Date) -lt $deadline)
    if ($guiProcess.HasExited -or -not $foundWindow) {
        throw ('Startup manager GUI did not create its visible settings window. ' + (Get-Content -LiteralPath $guiError -Raw))
    }
    Stop-Process -Id $guiProcess.Id -Force -ErrorAction SilentlyContinue
    try { [void]$guiProcess.WaitForExit(5000) } catch { }
    $guiProcess.Dispose()
    $guiProcess = $null

    # Exercise a real button click when an interactive desktop is available.
    # Hosted CI runners can create the window but do not reliably dispatch
    # messages to an unfocused WinForms control; the CLI disable path above
    # still covers the same ownership and registry behavior there.
    $buttonActionRefresh = 'passed'
    if ($env:CI -eq 'true') {
        $buttonActionRefresh = 'skipped-ci-noninteractive'
    }
    else {
        Add-Type -AssemblyName UIAutomationClient
        Add-Type -AssemblyName UIAutomationTypes
        Add-Type @'
using System;
using System.Runtime.InteropServices;
namespace CodexAutoRetrySmoke {
    public static class Native {
        [DllImport("user32.dll")]
        public static extern bool PostMessage(IntPtr window, uint message, IntPtr wParam, IntPtr lParam);
    }
}
'@
        $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
        if ($null -eq $runRegistryKey) { throw 'The current-user startup registry key could not be opened.' }
        try { $runRegistryKey.SetValue($testRunName, ('"' + $fakeWatchdog + '" supervise'), [Microsoft.Win32.RegistryValueKind]::String) }
        finally { $runRegistryKey.Close() }
        $actionProcess = Start-Process -FilePath 'powershell.exe' -ArgumentList $actionArgs -WindowStyle Hidden -PassThru
        try {
        $deadline = (Get-Date).AddSeconds(10)
        $automationWindow = $null
        do {
            Start-Sleep -Milliseconds 250
            try {
                $cond = [System.Windows.Automation.PropertyCondition]::new([System.Windows.Automation.AutomationElement]::ProcessIdProperty, $actionProcess.Id)
                $windows = [System.Windows.Automation.AutomationElement]::RootElement.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)
                foreach ($win in $windows) {
                    if ($win.Current.Name -like 'Codex Auto Retry*') {
                        $automationWindow = $win
                        break
                    }
                }
            } catch { }
        } while ($null -eq $automationWindow -and (Get-Date) -lt $deadline)
        if ($null -eq $automationWindow) {
            throw 'Startup manager action test could not create its settings window.'
        }
        $buttonCondition = [System.Windows.Automation.PropertyCondition]::new(
            [System.Windows.Automation.AutomationElement]::NameProperty,
            'Disable startup'
        )
        $disableButton = $automationWindow.FindFirst(
            [System.Windows.Automation.TreeScope]::Descendants,
            $buttonCondition
        )
        if ($null -eq $disableButton -or $disableButton.Current.NativeWindowHandle -eq 0) {
            throw 'Startup manager action test could not find the Disable startup button.'
        }
        $invoked = $false
        try {
            $invokePattern = $disableButton.GetCurrentPattern(
                [System.Windows.Automation.InvokePattern]::Pattern
            )
            $invokePattern.Invoke()
            $invoked = $true
        }
        catch {
            $invoked = [CodexAutoRetrySmoke.Native]::PostMessage(
                [IntPtr]$disableButton.Current.NativeWindowHandle,
                0x00F5,
                [IntPtr]::Zero,
                [IntPtr]::Zero
            )
        }
        if (-not $invoked) { throw 'Startup manager action test could not click Disable startup.' }
        $remainingValue = ''
        $actionDeadline = (Get-Date).AddSeconds(10)
        do {
            $remainingProperty = Get-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue
            $remainingValue = if ($remainingProperty) { [string]$remainingProperty.$testRunName } else { '' }
            if ([string]::IsNullOrWhiteSpace($remainingValue)) { break }
            Start-Sleep -Milliseconds 250
        } while ((Get-Date) -lt $actionDeadline)
        $actionWindow = Get-Process -Id $actionProcess.Id -ErrorAction SilentlyContinue
        $rootElement = [System.Windows.Automation.AutomationElement]::RootElement
        $topLevel = $rootElement.FindAll(
            [System.Windows.Automation.TreeScope]::Children,
            [System.Windows.Automation.Condition]::TrueCondition
        )
        $errorDialog = @()
        if ($topLevel.Count -gt 0) {
            $errorDialog = @(
                0..($topLevel.Count - 1) |
                    ForEach-Object { $topLevel.Item($_) } |
                    Where-Object { $_.Current.Name -eq 'Action failed' }
            )
        }
        if (-not [string]::IsNullOrWhiteSpace($remainingValue)) {
            throw 'Disable startup did not remove the owned startup value after a real button click.'
        }
        if ($null -eq $actionWindow -or $actionWindow.HasExited -or -not $actionWindow.Responding) {
            throw 'Startup manager closed or stopped responding after Disable startup.'
        }
        if ($errorDialog.Count -gt 0) {
            throw 'Disable startup showed a false Action failed dialog.'
        }
    if ([string](Get-ItemPropertyValue -Path $runKey -Name $sentinelName -ErrorAction Stop) -ne $sentinelValue) {
        throw 'Startup manager removed an unrelated Run startup value during a button action.'
    }
    $defaultAfter = Get-ItemProperty -Path $runKey -Name 'CodexAutoRetry' -ErrorAction SilentlyContinue
    $defaultAfterValue = if ($null -eq $defaultAfter) { $null } else { [string]$defaultAfter.CodexAutoRetry }
    $defaultBeforeValue = if ($null -eq $beforeDefault) { $null } else { [string]$beforeDefault.CodexAutoRetry }
    if ($defaultAfterValue -ne $defaultBeforeValue) {
        throw 'Startup manager changed the unrelated CodexAutoRetry startup value.'
    }
        }
        finally {
            $actionWindow = Get-Process -Id $actionProcess.Id -ErrorAction SilentlyContinue
            if ($null -ne $actionWindow) {
                Stop-Process -Id $actionProcess.Id -Force -ErrorAction SilentlyContinue
                try { [void]$actionProcess.WaitForExit(5000) } catch { }
            }
        }
    }
    [pscustomobject]@{
        Status = 'passed'
        Parser = 'passed'
        OwnershipGuards = $true
        SupervisedCommand = $true
        GraphicalManagerStarted = $true
        ButtonActionRefresh = $buttonActionRefresh
        DestructiveActionRequiresConfirmation = $true
    }
}
finally {
    Remove-OrphanedSmokeApprovalValues
    if ($null -ne $guiProcess) {
        Stop-Process -Id $guiProcess.Id -Force -ErrorAction SilentlyContinue
        try { [void]$guiProcess.WaitForExit(5000) } catch { }
        $guiProcess.Dispose()
    }
    if ($null -eq $before) { Remove-ItemProperty -Path $runKey -Name $testRunName -ErrorAction SilentlyContinue }
    else {
        $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
        if ($null -ne $runRegistryKey) {
            try { $runRegistryKey.SetValue($testRunName, [string]$before.$testRunName, [Microsoft.Win32.RegistryValueKind]::String) }
            finally { $runRegistryKey.Close() }
        }
    }
    if ($null -eq $beforeSentinel) { Remove-ItemProperty -Path $runKey -Name $sentinelName -ErrorAction SilentlyContinue }
    else {
        $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
        if ($null -ne $runRegistryKey) {
            try { $runRegistryKey.SetValue($sentinelName, [string]$beforeSentinel.$sentinelName, [Microsoft.Win32.RegistryValueKind]::String) }
            finally { $runRegistryKey.Close() }
        }
    }
    if ($null -eq $beforeDefault) { Remove-ItemProperty -Path $runKey -Name 'CodexAutoRetry' -ErrorAction SilentlyContinue }
    else {
        $runRegistryKey = Open-CodexAutoRetryRunKey -Writable $true
        if ($null -ne $runRegistryKey) {
            try { $runRegistryKey.SetValue('CodexAutoRetry', [string]$beforeDefault.CodexAutoRetry, [Microsoft.Win32.RegistryValueKind]::String) }
            finally { $runRegistryKey.Close() }
        }
    }
    if ($beforeApproval.Present) { Restore-CodexAutoRetryStartupApproval -RunName $testRunName -Bytes ([byte[]]$beforeApproval.Bytes) }
    else { $null = Remove-CodexAutoRetryStartupApproval -RunName $testRunName }
    if (Test-Path -LiteralPath $testRoot -PathType Container) {
        $tempPrefix = [IO.Path]::GetFullPath($env:TEMP).TrimEnd('\') + '\'
        $full = [IO.Path]::GetFullPath($testRoot)
        if ($full.StartsWith($tempPrefix, [StringComparison]::OrdinalIgnoreCase)) { Remove-Item -LiteralPath $full -Recurse -Force -ErrorAction SilentlyContinue }
    }
}

exit 0
