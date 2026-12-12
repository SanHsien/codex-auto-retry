[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
. (Join-Path $repo 'release\windows\common.ps1')
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Join-Path $repo 'release\windows\deploy.ps1'), [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'Deploy parse failed.' }
$definition = $ast.EndBlock.Statements | Where-Object { $_ -is [Management.Automation.Language.FunctionDefinitionAst] -and $_.Name -eq 'Install-Runtime' }
. ([scriptblock]::Create($definition.Extent.Text))

$root = Join-Path ([IO.Path]::GetTempPath()) ('runtime-install-smoke-' + [guid]::NewGuid().ToString('N'))
$probe = Join-Path $root 'scripts\install.ps1'
try {
    New-Item -ItemType Directory -Path (Split-Path -Parent $probe) -Force | Out-Null
    [IO.File]::WriteAllText($probe, @'
param([switch]$EnableSharedAppServer, [switch]$CreateDesktopShortcut)
$ErrorActionPreference = 'Stop'
if (-not ($EnableSharedAppServer -and $CreateDesktopShortcut)) { throw 'Expected both installer switches' }
Get-FileHash -LiteralPath $PSCommandPath | Out-Null
[Console]::WriteLine('runtime-probe-ok')
'@)
    $modulePath = $env:PSModulePath
    $output = Install-Runtime -PluginPath $root -EnableSharedAppServer $true -CreateDesktopShortcut $true
    if ($output.Trim() -ne 'runtime-probe-ok') { throw "Unexpected installer probe output: $output" }
    if ($env:PSModulePath -cne $modulePath) { throw 'The installer changed the parent module path.' }

    [IO.File]::WriteAllText($probe, @'
[Console]::Out.WriteLine(('x' * 40000))
[Console]::Error.WriteLine(('x' * 40000))
1..12 | ForEach-Object {
    [Console]::Out.WriteLine("fixture-stdout-$_")
    [Console]::Error.WriteLine("fixture-stderr-$_")
}
exit 17
'@)
    $failure = ''
    try { $null = Install-Runtime -PluginPath $root -EnableSharedAppServer $true -CreateDesktopShortcut $true }
    catch { $failure = $_.Exception.Message }
    if ($failure -notmatch 'exit=17' -or $failure -notmatch 'fixture-stdout-12' -or
        $failure -notmatch 'fixture-stderr-12' -or $failure -match 'fixture-stdout-1(?:\r?\n|$)') {
        throw "Installer failure omitted the bounded child diagnostics: $failure"
    }
    'Runtime installer child and failure diagnostics verified.'
} finally {
    if ([IO.Directory]::Exists($root)) { [IO.Directory]::Delete($root, $true) }
}
