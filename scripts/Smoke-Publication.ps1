#requires -Version 7.0
# Run Smoke-Roster.ps1 -KeepRunning first. This only accepts its local fixture.
param([string]$Binary = '', [string]$StateFile = '')
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
if (-not $StateFile) { $StateFile = Join-Path $projectRoot 'bin/rcon-preview-state.json' }
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$state = Get-Content -LiteralPath $StateFile -Raw | ConvertFrom-Json
$fixturePath = (Resolve-Path -LiteralPath $state.fixture).Path
$fixturePrefix = (Join-Path $projectRoot 'bin/smoke-rcon-')
$uri = [Uri]$state.url
if (-not $fixturePath.StartsWith($fixturePrefix, [StringComparison]::OrdinalIgnoreCase) -or $uri.Host -ne '127.0.0.1' -or $uri.Scheme -ne 'http' -or $state.username -ne 'smoke') { throw 'Only the isolated loopback RCON fixture is accepted.' }
$process = Get-Process -Id $state.pid
if ($process.Path -ne $binaryPath) { throw 'Fixture process does not match the supplied executable.' }
$session = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
function Request([string]$Path, [string]$Method = 'GET', $Body = $null, [bool]$Authenticated = $false, [int]$Expected = 200) {
    $options = @{Uri=$state.url+$Path; Method=$Method; Headers=@{'X-HiveOps-Request'='1'}; TimeoutSec=5; SkipHttpErrorCheck=$true}
    if ($Authenticated) { $options.WebSession = $session }
    if ($null -ne $Body) { $options.ContentType='application/json'; $options.Body=$Body | ConvertTo-Json -Depth 6 }
    $response=Invoke-WebRequest @options
    if ($response.StatusCode -ne $Expected) { throw "Unexpected $Method $Path response: $($response.StatusCode)." }
    if ($response.Content) { $response.Content | ConvertFrom-Json }
}
Request '/api/auth/login' 'POST' @{username=$state.username;password=$state.password} $true | Out-Null
$path='/api/servers/'+$state.server_id+'/publication'
$before=Request $path 'GET' $null $true
$eventsBefore=Request ('/api/servers/'+$state.server_id+'/events') 'GET' $null $true | ConvertTo-Json -Depth 10 -Compress
try {
    $detail=Request ('/api/public/servers/'+$state.server_id)
    if ($detail.roster.status -ne 'ready' -or -not $detail.roster.players[0].profile_id) { throw 'Start the ready roster fixture before this check.' }
    Request $path 'PUT' @{published=$true;chat=$false;roster=$true;profiles=$false;join=$false} $true | Out-Null
    $detail=Request ('/api/public/servers/'+$state.server_id)
    if ($detail.roster.status -ne 'ready' -or @($detail.roster.players | Where-Object profile_id).Count -ne 0 -or @($detail.activity | Where-Object player_id).Count -ne 0 -or @($detail.activity | Where-Object kind -eq 'chat').Count -ne 0) { throw 'Cached roster links or disabled chat were exposed.' }
    $servers=@(Request '/api/public/servers')
    if (@($servers | Where-Object join_url).Count -ne 0) { throw 'Disabled Join URL exposed.' }
    Request ('/api/public/players/'+$state.player_id) 'GET' $null $false 404 | Out-Null
    Request $path 'PUT' @{published=$true;chat=$false;roster=$false;profiles=$false;join=$false} $true | Out-Null
    $detail=Request ('/api/public/servers/'+$state.server_id)
    if ($detail.roster.status -ne 'disabled' -or $detail.roster.players.Count -ne 0) { throw 'Disabled cached roster exposed.' }
    Request $path 'PUT' @{published=$false;chat=$true;roster=$true;profiles=$true;join=$true} $true | Out-Null
    Request ('/api/public/servers/'+$state.server_id) 'GET' $null $false 404 | Out-Null
    if (@(Request '/api/public/servers').Count -ne 0 -or @(Request '/api/public/players').Count -ne 0) { throw 'Unpublished fixture remained public.' }
    $eventsAfter=Request ('/api/servers/'+$state.server_id+'/events') 'GET' $null $true | ConvertTo-Json -Depth 10 -Compress
    if ($eventsAfter -ne $eventsBefore) { throw 'Publication changed staff source history.' }
    $caps=Request '/api/rcon' 'GET' $null $true
    if (-not $caps.shadow_mode) { throw 'Shadow default changed.' }
    [pscustomobject]@{Result='PASS';CachedRosterRevocation=$true;PublicProfilesHidden=$true;JoinAndChatHidden=$true;PrivateHistoryPreserved=$true;ShadowDefault=$true} | ConvertTo-Json
} finally { Request $path 'PUT' $before $true | Out-Null }
