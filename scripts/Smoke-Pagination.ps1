#requires -Version 7.0
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary=Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$state=$null;$retained=$false
try {
    & (Join-Path $PSScriptRoot 'Smoke-RconPublic.ps1') -Binary $binaryPath -KeepRunning | Out-Null
    $state=Get-Content (Join-Path $projectRoot 'bin/rcon-preview-state.json') -Raw | ConvertFrom-Json
    $session=[Microsoft.PowerShell.Commands.WebRequestSession]::new()
    function Request([string]$Path,[string]$Method='GET',$Body=$null,[bool]$Auth=$false,[int]$Expected=200) {
        $options=@{Uri=$state.url+$Path;Method=$Method;Headers=@{'X-HiveOps-Request'='1'};TimeoutSec=5;SkipHttpErrorCheck=$true}
        if ($Auth) { $options.WebSession=$session }
        if ($null -ne $Body) { $options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 6 }
        $response=Invoke-WebRequest @options
        if ($response.StatusCode -ne $Expected) { throw "Unexpected $Method $Path status $($response.StatusCode)." }
        if ($response.Content) { $response.Content|ConvertFrom-Json }
    }
    Request '/api/auth/login' 'POST' @{username=$state.username;password=$state.password} $true | Out-Null
    $second=Request '/api/servers' 'POST' @{name='SIMULATOR Pagination B';address='127.0.0.2';port=28960;game='iw4x'} $true 201
    $hidden=Request '/api/servers' 'POST' @{name='SIMULATOR Unpublished';address='127.0.0.3';port=28960;game='iw4x'} $true 201
    Request ('/api/servers/'+$second.id+'/publication') 'PUT' @{published=$true;chat=$true;roster=$false;profiles=$true;join=$true} $true | Out-Null
    $snapshot=Join-Path $state.fixture 'pagination.log'
    [IO.File]::WriteAllText($snapshot,"0:01 J;abc124;0;Pagination Player`n")
    $previousData=$env:HIVEOPS_DATA_DIR;$previousProvider=$env:HIVEOPS_DATABASE_PROVIDER;$previousDSN=$env:HIVEOPS_DATABASE_DSN;$previousDSNFile=$env:HIVEOPS_DATABASE_DSN_FILE;$previousConfig=$env:HIVEOPS_CONFIG_FILE
    try {
        $env:HIVEOPS_DATA_DIR=$state.fixture;$env:HIVEOPS_DATABASE_PROVIDER='sqlite';Remove-Item Env:HIVEOPS_DATABASE_DSN,Env:HIVEOPS_DATABASE_DSN_FILE,Env:HIVEOPS_CONFIG_FILE -ErrorAction SilentlyContinue
        & $binaryPath --import-log $snapshot --server-id $second.id
        if ($LASTEXITCODE -ne 0) { throw 'Pagination snapshot import failed.' }
    } finally {
        foreach ($entry in @(@('HIVEOPS_DATA_DIR',$previousData),@('HIVEOPS_DATABASE_PROVIDER',$previousProvider),@('HIVEOPS_DATABASE_DSN',$previousDSN),@('HIVEOPS_DATABASE_DSN_FILE',$previousDSNFile),@('HIVEOPS_CONFIG_FILE',$previousConfig))) {
            if ($null -eq $entry[1]) { Remove-Item ('Env:'+$entry[0]) -ErrorAction SilentlyContinue } else { Set-Item ('Env:'+$entry[0]) $entry[1] }
        }
    }
    # A list that already holds players may be a minute old, by design.
    for ($attempt=0;$attempt -lt 150;$attempt++) { $players=Request '/api/public/players?page=1&page_size=1&q=Player';if ($players.total -eq 2) { break };Start-Sleep -Milliseconds 500 }
    if ($players.total -ne 2 -or -not $players.has_next) { throw 'Player pagination not ready.' }
    $next=Request '/api/public/players?page=2&page_size=1&q=Player'
    if ($next.total -ne 2 -or $next.has_next -or $next.items[0].id -eq $players.items[0].id) { throw 'Player traversal failed.' }
    $first=Request '/api/public/servers?page=1&page_size=1';$last=Request '/api/public/servers?page=2&page_size=1'
    if ($first.total -ne 2 -or -not $first.has_next -or $last.has_next -or $first.items[0].id -eq $last.items[0].id) { throw 'Server pagination or publication filtering failed.' }
    $empty=Request '/api/public/servers?page=3&page_size=1'
    if ($empty.total -ne 2 -or $empty.items.Count -ne 0) { throw 'Empty page total missing.' }
    Request '/api/public/players?page=0' 'GET' $null $false 400 | Out-Null
    $caps=Request '/api/rcon' 'GET' $null $true
    if (-not $caps.shadow_mode) { throw 'Shadow default changed.' }
    if ($KeepRunning) { $retained=$true }
    [pscustomobject]@{Result='PASS';ServerPages=$true;PlayerSearchPages=$true;PublicationScopedTotals=$true;EmptyPageTotal=$true;ShadowDefault=$true;URL=$state.url;Fixture=$state.fixture}|ConvertTo-Json
} finally {
    if (-not $retained -and $state) { $process=Get-Process -Id $state.pid -ErrorAction SilentlyContinue;if ($process -and $process.Path -eq $binaryPath) { Stop-Process -Id $state.pid;$process.WaitForExit(5000)|Out-Null } }
}
