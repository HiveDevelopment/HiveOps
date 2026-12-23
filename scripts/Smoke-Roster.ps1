#requires -Version 7.0
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
& (Join-Path $PSScriptRoot 'Smoke-RconPublic.ps1') -Binary $binaryPath -KeepRunning | Out-Null
$stateFile=Join-Path $projectRoot 'bin/rcon-preview-state.json'
$state=Get-Content -Raw -LiteralPath $stateFile|ConvertFrom-Json
$native=$null;$peer=$null;$retained=$false;$saved=@{}
$headers=@{'X-HiveOps-Request'='1'}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_CREDENTIAL_KEY_FILE','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_MAP_ASSETS_DIR')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
try{
    Invoke-RestMethod -Uri ($state.url+'/api/auth/login') -Method Post -Headers $headers -ContentType application/json -Body (@{username=$state.username;password=$state.password}|ConvertTo-Json) -SessionVariable ownerSession -TimeoutSec 5|Out-Null
    Invoke-RestMethod -Uri ($state.url+'/api/servers/'+$state.server_id+'/rcon') -Method Put -Headers $headers -WebSession $ownerSession -ContentType application/json -Body (@{transport='legacy';secret='fixture-password';accept_legacy=$true;roster_polling=$true;allow_control=$false}|ConvertTo-Json) -TimeoutSec 5|Out-Null
    Invoke-RestMethod -Uri ($state.url+'/api/servers/'+$state.server_id) -Method Put -Headers $headers -WebSession $ownerSession -ContentType application/json -Body (@{name='SIMULATOR - Current match roster';address='127.0.0.1';port=$state.game_port;game='iw4x'}|ConvertTo-Json) -TimeoutSec 5|Out-Null
    $owned=Get-Process -Id $state.pid
    if($owned.Path -ne $binaryPath){throw 'Unexpected preview process.'}
    Stop-Process -Id $owned.Id;$owned.WaitForExit(5000)|Out-Null
    $peerBinary=Join-Path $state.fixture 'community-peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/monitor/testdata/community_peer.go')
    if($LASTEXITCODE -ne 0){throw 'Fixture peer compilation failed.'}
    $peer=Start-Process -FilePath $peerBinary -ArgumentList @('-port',[string]$state.game_port) -WindowStyle Hidden -PassThru -RedirectStandardOutput (Join-Path $state.fixture 'peer.stdout') -RedirectStandardError (Join-Path $state.fixture 'peer.log')
    $logPath=Join-Path $state.fixture 'match-live.log'
    [IO.File]::WriteAllText($logPath,"0:01 InitGame: \mapname\mp_terminal`n0:02 J;abc12345;0;Same Name`n0:02 J;def67890;1;Same Name`n0:03 K;def67890;1;axis;Same Name;abc12345;0;allies;Same Name;ak47_mp;100;MOD_RIFLE_BULLET;head`n")
    $mapping=Join-Path $state.fixture 'live-sources.json'
    @{sources=@(@{server_id=$state.server_id;path=$logPath})}|ConvertTo-Json -Depth 4|Set-Content -LiteralPath $mapping
    $env:HIVEOPS_DATA_DIR=$state.fixture;$env:HIVEOPS_LISTEN=([Uri]$state.url).Authority;$env:HIVEOPS_MONITORING='true';$env:HIVEOPS_DATABASE_PROVIDER='sqlite';$env:HIVEOPS_CREDENTIAL_KEY_FILE=Join-Path $state.fixture 'credentials.key';$env:HIVEOPS_LOG_SOURCES_FILE=$mapping;$env:HIVEOPS_PUBLIC_WEB='true';$env:HIVEOPS_PUBLIC_CHAT='true'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_MAP_ASSETS_DIR')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    $native=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $state.fixture 'roster-server.log')
    $ready=$false
    for($attempt=0;$attempt -lt 210;$attempt++){
        try{$details=Invoke-RestMethod -Uri ($state.url+'/api/public/servers/'+$state.server_id) -TimeoutSec 3;if($details.roster.status -eq 'ready' -and $details.roster.players.Count -eq 2 -and $null -ne $details.roster.players[0].kills){$ready=$true;break}}catch{}
        if($native.HasExited){throw 'Roster fixture exited.'};Start-Sleep -Milliseconds 200
    }
    if(-not $ready){throw 'Complete native roster did not become available.'}
    $players=$details.roster.players
    if($players[0].score -ne 1800 -or $players[0].ping -ne 42 -or $players[0].kills -ne 1 -or $players[0].deaths -ne 0 -or $players[1].kills -ne 0 -or $players[1].deaths -ne 1){throw 'Score/ping or GUID-associated K/D did not match the fixture.'}
    if($players[0].profile_id -eq $players[1].profile_id -or -not $players[0].profile_id){throw 'Same-name players were conflated.'}
    $json=$details.roster|ConvertTo-Json -Depth 6
    if($json.Contains('abc12345') -or $json.Contains('192.0.2.1') -or $json.Contains('fixture-password')){throw 'Private status data leaked.'}
    $caps=Invoke-RestMethod -Uri ($state.url+'/api/rcon') -WebSession $ownerSession -TimeoutSec 3
    if(-not $caps.shadow_mode){throw 'Shadow default changed.'}
    if($KeepRunning){$state.pid=$native.Id;$state|Add-Member -NotePropertyName peer_pid -NotePropertyValue $peer.Id -Force;$state|ConvertTo-Json|Set-Content -LiteralPath $stateFile;$retained=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;RosterPlayers=2;ScoreAndPing=$true;GUIDMatchedKD=$true;SameNameIsolation=$true;URL=$state.url;Fixture=$state.fixture}|ConvertTo-Json
}finally{
    if(-not $retained){foreach($process in @($native,$peer)){if($process -and -not $process.HasExited){Stop-Process -Id $process.Id;$process.WaitForExit(5000)|Out-Null}};$initial=Get-Process -Id $state.pid -ErrorAction SilentlyContinue;if($initial -and $initial.Path -eq $binaryPath){Stop-Process -Id $initial.Id}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
