#requires -Version 7.0
# Replaces a stopped HiveOps with a newer build. It checks the SHA-256 value, backs
# up a SQLite database, keeps the old program, and puts it back if the new one
# cannot read the configuration. It never starts or stops HiveOps.
#
#   ./scripts/Update-HiveOps.ps1 -Source D:/Downloads/hiveops-1.2.0 -Binary ./bin/hiveops.exe -ConfigFile ./hiveops.json -BackupFolder D:/hiveops-backups
#
# Source is a folder, or the https address of one release, that holds the program
# and a SHA256SUMS file from the same publisher.
param(
    [Parameter(Mandatory)][string]$Source,
    [Parameter(Mandatory)][string]$BackupFolder,
    [string]$Binary = '',
    [string]$ConfigFile = '',
    [string]$Asset = 'hiveops-windows-amd64.exe',
    [switch]$DatabaseBackedUp
)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$arguments = @()
if ($ConfigFile) { $arguments = @('--config', (Resolve-Path -LiteralPath $ConfigFile).Path) }
if ($Asset -notmatch '^[A-Za-z0-9._-]+$') { throw 'The asset name may only hold letters, digits, dots, dashes and underscores.' }
if (Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $binaryPath }) { throw 'HiveOps is running. Stop it normally first.' }
$BackupFolder = (Resolve-Path -LiteralPath $BackupFolder).Path
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$new = "$binaryPath.new-$stamp"
$old = Join-Path $BackupFolder "hiveops-$stamp.exe"
$sums = Join-Path ([IO.Path]::GetTempPath()) "hiveops-sums-$([Guid]::NewGuid().ToString('N'))"
$swapped = $false
try {
    if ($Source -match '^https://' -or $Source -match '^http://127\.0\.0\.1:\d+/') {
        $base = $Source.TrimEnd('/')
        Invoke-WebRequest -Uri "$base/SHA256SUMS" -OutFile $sums -TimeoutSec 60
        Invoke-WebRequest -Uri "$base/$Asset" -OutFile $new -TimeoutSec 600
    } elseif ($Source -match '^[a-z]+://') { throw 'Use a folder or an https address.' }
    else {
        Copy-Item -LiteralPath (Join-Path $Source 'SHA256SUMS') -Destination $sums
        Copy-Item -LiteralPath (Join-Path $Source $Asset) -Destination $new
    }
    $expected = @(Get-Content -LiteralPath $sums | ForEach-Object { if ($_ -match '^([0-9a-fA-F]{64})\s+\*?(.+)$' -and $Matches[2] -ceq $Asset) { $Matches[1] } })
    if ($expected.Count -ne 1) { throw "SHA256SUMS has no single entry for $Asset." }
    if ((Get-FileHash -LiteralPath $new -Algorithm SHA256).Hash -ne $expected[0]) { throw 'The checksum does not match. Nothing was changed.' }

    if (-not $DatabaseBackedUp) {
        & $binaryPath @arguments --backup-sqlite (Join-Path $BackupFolder "database-$stamp")
        if ($LASTEXITCODE -ne 0) { throw 'The database backup failed, so nothing was changed. HiveOps can only back up SQLite itself: back up another database with its own tools, then add -DatabaseBackedUp.' }
    }
    Copy-Item -LiteralPath $binaryPath -Destination $old
    [IO.File]::Move($new, $binaryPath, $true)
    $swapped = $true
    & $binaryPath @arguments --check-config
    if ($LASTEXITCODE -ne 0) { throw 'The new version does not accept this configuration.' }
    $swapped = $false
    Write-Output "Updated. Start HiveOps as usual. The old program is $old. To go back, restore the database backup from the same moment together with that program."
} finally {
    if ($swapped) { Copy-Item -LiteralPath $old -Destination $binaryPath -Force; Write-Warning 'The old program was put back.' }
    foreach ($path in @($new, $sums)) { if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force } }
}
