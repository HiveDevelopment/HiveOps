#requires -Version 7.0
# Isolated native check of connection history, playtime and match presence.
# Creates its own database, accounts and synthetic logs under bin/, and stops
# only the process it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-sessions-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force|Out-Null
$saved=@{}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
$listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
$url='http://127.0.0.1:'+$port
$headers=@{'X-HiveOps-Request'='1'}
$ownerPassword=[Guid]::NewGuid().ToString('N');$viewerPassword=[Guid]::NewGuid().ToString('N')
$script:app=$null;$keep=$false
function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200){
    $options=@{Uri=$url+$Path;Method=$Method;Headers=$headers;TimeoutSec=10;SkipHttpErrorCheck=$true}
    if($Session){$options.WebSession=$Session};if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
    $r=Invoke-WebRequest @options
    if($r.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($r.StatusCode), wanted $Expected"}
    if($r.Content){return ($r.Content|ConvertFrom-Json)}
}
function Login([string]$Username,[string]$Password){$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$Username;password=$Password} $session|Out-Null;return $session}
function Wait-For([scriptblock]$Condition,[string]$Failure){for($attempt=0;$attempt -lt 80;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 150};throw $Failure}
function Stop-App {if($script:app -and -not $script:app.HasExited){Stop-Process -Id $script:app.Id;$script:app.WaitForExit(5000)|Out-Null};$script:app=$null}
function Start-App {$script:app=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('app-'+[Guid]::NewGuid().ToString('N')+'.log'));Wait-For {(Request '/healthz').status -eq 'ok'} 'Application unavailable'}
function Sessions([string]$Query,$Session){Request ('/api/player-sessions?'+$Query) 'GET' $null $Session}
function Add-Log([string]$Path,[string[]]$Lines){[IO.File]::AppendAllText($Path,($Lines -join "`n")+"`n")}
try{
    $env:HIVEOPS_DATA_DIR=$fixture;$env:HIVEOPS_LISTEN='127.0.0.1:'+$port;$env:HIVEOPS_MONITORING='false';$env:HIVEOPS_SECURE_COOKIES='false';$env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    $ownerPassword|& $binaryPath --setup-admin --username smoke|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Session server A';address='127.0.0.1';port=28960;game='iw4x'} $owner 201
    $b=Request '/api/servers' 'POST' @{name='SIMULATOR - Hidden server B';address='127.0.0.1';port=28961;game='iw4x'} $owner 201
    $account=Request '/api/staff' 'POST' @{username='session-viewer';password=$viewerPassword;role='viewer'} $owner 201
    Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id})} $owner 204|Out-Null
    Stop-App
    $logA=Join-Path $fixture 'games-a.log';$logB=Join-Path $fixture 'games-b.log'
    $writtenA=@('0:00 InitGame: \mapname\mp_rust','0:10 J;alice;0;Alice','0:20 JT;alice;0;allies;Alice','0:30 J;bob;1;Bob','1:10 Q;alice;0;Alice','1:20 J;alice;0;Alice','1:40 say;alice;0;Alice;hello')
    Add-Log $logA $writtenA
    Add-Log $logB @('0:00 InitGame: \mapname\mp_terminal','0:05 J;alice;0;Hidden Alias','0:45 Q;alice;0;Hidden Alias','0:50 J;hidden-exclusive;1;Hidden Exclusive')
    @{sources=@(@{server_id=$a.id;path=$logA},@{server_id=$b.id;path=$logB})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    Start-App
    $viewer=Login 'session-viewer' $viewerPassword
    # Durations, totals and presence come from real followed files.
    Wait-For {(Sessions ('server_id='+$a.id) $viewer).total -eq 3 -and (Sessions ('server_id='+$b.id) $owner).total -eq 2} 'Followed connections were not prepared'
    Wait-For {@((Sessions ('open=true&server_id='+$a.id) $viewer).items|Where-Object state -eq 'observed').Count -eq 2} 'Healthy live presence was not reported'
    $page=Sessions ('server_id='+$a.id) $viewer
    $aliceID=($page.items|Where-Object guid -eq 'alice')[0].player_id;$bobID=($page.items|Where-Object guid -eq 'bob')[0].player_id
    $alice=Sessions ('player_id='+$aliceID) $viewer
    if($alice.total -ne 2 -or $alice.items[1].duration_seconds -ne 60 -or $alice.items[1].end_reason -ne 'quit' -or $alice.items[0].duration_seconds -ne 20 -or $alice.items[0].current_map -ne 'mp_rust'){throw 'Reconnect history/duration incorrect'}
    if(@($alice.servers).Count -ne 1 -or $alice.servers[0].seconds -ne 80){throw 'Per-server playtime incorrect'}
    $match=Request ('/api/player-sessions/'+$alice.items[1].id+'/matches') 'GET' $null $viewer
    if(@($match.items).Count -ne 1 -or $match.items[0].team -ne 'allies' -or $match.items[0].duration_seconds -ne 60){throw 'Match presence incorrect'}
    # Hidden server rows, names and totals never reach the restricted account.
    foreach($query in @('page=1',('player_id='+$aliceID),'open=true')){if((Sessions $query $viewer|ConvertTo-Json -Depth 8).Contains('Hidden')){throw 'Hidden server data exposed'}}
    if((Sessions 'page=1' $viewer).total -ne 3){throw 'Hidden sessions counted'}
    $hidden=Sessions ('server_id='+$b.id) $owner
    $exclusive=$hidden.items|Where-Object guid -eq 'hidden-exclusive'
    Request ('/api/player-sessions?server_id='+$b.id) 'GET' $null $viewer 403|Out-Null
    Request ('/api/player-sessions?player_id='+$exclusive.player_id) 'GET' $null $viewer 404|Out-Null
    foreach($item in $hidden.items){Request ('/api/player-sessions/'+$item.id+'/matches') 'GET' $null $viewer 404|Out-Null}
    Request '/api/player-sessions' 'GET' $null $null 401|Out-Null
    $union=Sessions ('player_id='+$aliceID) $owner
    if($union.total -ne 3 -or ($union.servers|Where-Object server_id -eq $b.id).seconds -ne 40 -or ($union.servers|Where-Object server_id -eq $a.id).seconds -ne 80){throw 'Owner totals mixed servers'}
    # A map change, a late quit for a reused slot and enough reconnects to page.
    $more=@('2:00 ExitLevel: executed','0:00 InitGame: \mapname\mp_highrise','0:10 J;dave;2;Dave','0:15 J;erin;2;Erin','0:20 Q;dave;2;Dave','0:30 Q;bob;1;Bob')
    for($i=0;$i -lt 30;$i++){$second=31+2*$i;$more+=('{0}:{1:00} J;carol;3;Carol' -f [Math]::Floor($second/60),($second%60));$second++;$more+=('{0}:{1:00} Q;carol;3;Carol' -f [Math]::Floor($second/60),($second%60))}
    Add-Log $logA $more;$writtenA+=$more
    Wait-For {(Sessions ('server_id='+$a.id) $viewer).total -eq 36} 'Appended connections were not prepared'
    $bob=Sessions ('player_id='+$bobID) $viewer
    if($bob.items[0].duration_seconds -ne 120 -or $bob.items[0].match_count -ne 2 -or $bob.items[0].match_seconds -ne 120){throw 'Map transition duration incorrect'}
    $open=Sessions ('open=true&server_id='+$a.id) $viewer
    if($open.total -ne 2 -or @($open.items|Where-Object guid -eq 'erin').Count -ne 1){throw 'Late quit closed the current occupant'}
    $second=Sessions ('page=2&server_id='+$a.id) $viewer
    if(@($second.items).Count -ne 11 -or $second.has_next){throw 'Connection paging incorrect'}
    # Records written while stopped are collected once; nothing is counted twice.
    $before=(Sessions ('player_id='+$aliceID) $viewer).servers[0].seconds
    Stop-App
    $resume=@('1:40 say;alice;0;Alice;after restart');Add-Log $logA $resume;$writtenA+=$resume
    Start-App
    # Login cookies survive the restart because sessions are stored durably.
    Wait-For {(Sessions ('player_id='+$aliceID) $viewer).servers[0].seconds -gt $before} 'Restart did not resume collection'
    Start-Sleep -Milliseconds 800
    $after=Sessions ('server_id='+$a.id) $viewer;$alice=Sessions ('player_id='+$aliceID) $viewer
    # 60 closed + 40 through 2:00 + 100 in the next match.
    if($after.total -ne 36 -or $alice.total -ne 2 -or $alice.servers[0].seconds -ne 200){throw 'Restart duplicated or lost connection history'}
    Wait-For {(Sessions ('open=true&player_id='+$aliceID) $viewer).items[0].current_map -eq 'mp_highrise'} 'Presence did not recover after restart'
    if([IO.File]::ReadAllText($logA) -cne (($writtenA -join "`n")+"`n")){throw 'Collection changed source bytes'}
    if(-not (Request '/api/diagnostics' 'GET' $null $viewer).shadow_mode){throw 'Default shadow changed'}
    if($KeepRunning){@{pid=$script:app.Id;url=$url;username='smoke';password=$ownerPassword;viewer_username='session-viewer';viewer_password=$viewerPassword;server_id=$a.id;other_server_id=$b.id;log=$logA;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/sessions-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;MeasuredDurations=$true;PerServerPlaytime=$true;MatchPresence=$true;LiveObservedPresence=$true;LateQuitSafe=$true;Paging=$true;HiddenServerIsolation=$true;RestartNoDuplicates=$true;SourcesUnchanged=$true;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
