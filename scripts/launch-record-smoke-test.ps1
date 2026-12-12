[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'launch-codex.ps1')

$root = Join-Path ([IO.Path]::GetTempPath()) ('codex-launch-record-' + [guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($root)
$target = Join-Path $root 'desktop-launch.json'
try {
    Write-CodexLaunchResult $root 'official' 'test' 'launch_requested'
    Write-CodexLaunchResult $root 'shared' 'verified' 'launch_requested'
    if ((Read-CodexLaunchJson $target).mode -ne 'shared') { throw 'An existing launch record was not replaced.' }
    $previous = [IO.File]::ReadAllText($target)
    $locked = [IO.File]::Open($target, 'Open', 'Read', 'Read')
    try { Write-CodexLaunchResult $root 'official' 'locked' 'launch_requested' }
    finally { $locked.Dispose() }
    if ([IO.File]::ReadAllText($target) -ne $previous) { throw 'A failed replacement changed the previous record.' }
    $log = Join-Path $root 'desktop-launch.log'
    if (-not [IO.File]::Exists($log) -or
        [IO.File]::ReadAllText($log) -notmatch 'record_write_failed.*mode=official.*reason=locked.*outcome=launch_requested') {
        throw 'A failed launch record replacement was not logged.'
    }
    if (@(Get-ChildItem -LiteralPath $root -Filter '*.tmp').Count -ne 0) { throw 'Launch record temporary file leaked.' }
    $destination = Join-Path $root 'destination'
    $linked = Join-Path $root 'linked'
    [void][IO.Directory]::CreateDirectory($destination)
    New-Item -ItemType Junction -Path $linked -Target $destination | Out-Null
    try {
        $warning = Write-CodexLaunchResult $linked 'official' 'redirected' 'launch_requested' 3>&1
        if ((Get-ChildItem -LiteralPath $destination -Force) -or $warning -notmatch 'record_write_failed') {
            throw 'A redirected runtime accepted a launch record or log write, or omitted its warning.'
        }
    } finally { [IO.Directory]::Delete($linked) }
    'Desktop launch record replacement and failure diagnostics verified.'
} finally {
    [IO.Directory]::Delete($root, $true)
}
