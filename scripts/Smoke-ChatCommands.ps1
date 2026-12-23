#requires -Version 7.0
# Isolated native check of chat commands, in-game ranks, reports and mutes. It creates its
# own database, accounts, logs and loopback game-server stand-in under bin/, and
# stops only the processes it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-chat-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force|Out-Null
$saved=@{}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
$listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
$url='http://127.0.0.1:'+$port
$headers=@{'X-HiveOps-Request'='1'}
$ownerPassword=[Guid]::NewGuid().ToString('N');$staffPassword=[Guid]::NewGuid().ToString('N')
$script:app=$null;$peer=$null;$keep=$false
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
function Penalties([string]$Query,$Session){Request ('/api/penalties?'+$Query) 'GET' $null $Session}
function Commands {if(Test-Path -LiteralPath $record){return @(Get-Content -LiteralPath $record)};return @()}
function Penalise($Session,[string]$Player,[string]$Server,[string]$Kind,[int]$Minutes=0,[int]$Expected=201){Request '/api/penalties' 'POST' @{player_id=$Player;server_id=$Server;all_servers=($Server -eq '');kind=$Kind;reason='Smoke test';duration_minutes=$Minutes;confirm=$true} $Session $Expected}
function Add-Log([string]$Path,[string[]]$Lines){[IO.File]::AppendAllText($Path,($Lines -join "`n")+"`n")}
$players=Join-Path $fixture 'players.txt';$record=Join-Path $fixture 'commands.txt'
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value "4 abc12345 Alice`n5 def67890 Bob"
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    $env:HIVEOPS_DATA_DIR=$fixture;$env:HIVEOPS_LISTEN='127.0.0.1:'+$port;$env:HIVEOPS_MONITORING='false';$env:HIVEOPS_SECURE_COOKIES='false';$env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    $env:HIVEOPS_CREDENTIAL_KEY_FILE=Join-Path $fixture 'credentials.key'
    $ownerPassword|& $binaryPath --setup-admin --username smoke|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Chat server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    foreach($role in @('moderator','viewer')){
        $account=Request '/api/staff' 'POST' @{username="smoke-$role";password=$staffPassword;role=$role} $owner 201
        Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id;moderate=($role -eq 'moderator')})} $owner 204|Out-Null
    }
    Stop-App
    $log=Join-Path $fixture 'games.log'
    Add-Log $log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:12 J;def67890;5;Bob','0:13 say;abc12345;4;Alice;!fastrestart')
    @{sources=@(@{server_id=$a.id;path=$log})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    function Say([string]$Guid,[int]$Slot,[string]$Name,[string]$Text){$script:clock++;Add-Log $log @(('{5}:{0:d2} say;{1};{2};{3};{4}' -f ($script:clock%60),$Guid,$Slot,$Name,$Text,(2+[int][Math]::Floor($script:clock/60))))}
    function Typed {(Request '/api/chat-commands/history?page_size=100' 'GET' $null $owner).items}
    function Expect-Result([string]$Command,[string]$State){Wait-For {$v=@(Typed)[0];$v.command -eq $Command -and $v.state -eq $State} "$Command did not end as $State"}
    function Expect-Sent([string]$Pattern){Wait-For {@(Commands|Where-Object {$_ -like $Pattern}).Count -gt 0} "Never sent: $Pattern"}
    $script:clock=0
    # Shadow mode is the default and commands are off until an owner enables them.
    Start-App
    $moderator=Login 'smoke-moderator' $staffPassword;$viewer=Login 'smoke-viewer' $staffPassword
    if(-not (Request '/api/diagnostics' 'GET' $null $owner).shadow_mode){throw 'Default shadow changed'}
    Wait-For {(Request ('/api/player-sessions?open=true&server_id='+$a.id) 'GET' $null $owner).total -eq 2} 'Connections were not prepared'
    $alice=@(Request '/api/players?q=abc12345' 'GET' $null $owner)[0].id;$bob=@(Request '/api/players?q=def67890' 'GET' $null $owner)[0].id
    Say 'def67890' 5 'Bob' '!whoami';Start-Sleep -Seconds 1
    if(@(Typed).Count -ne 0){throw 'A disabled server recorded a command'}
    Request '/api/chat-settings' 'GET' $null $moderator 403|Out-Null
    $settings=(Request '/api/chat-settings' 'GET' $null $owner).settings
    $settings.servers[0].enabled=$true;$settings.rules=@('Be kind')
    Request '/api/chat-settings' 'PUT' $settings $owner 204|Out-Null
    Request '/api/ranks' 'PUT' @{player_id=$alice;all_servers=$true;server_id='';rank=6} $moderator 403|Out-Null
    Request '/api/ranks' 'PUT' @{player_id=$alice;all_servers=$true;server_id='';rank=6} $owner 204|Out-Null
    Say 'abc12345' 4 'Alice' '!quit';Expect-Result 'quit' 'shadow'
    if((Commands).Count -ne 0){throw 'Shadow mode sent a command'}
    if($script:app.HasExited){throw 'Shadow mode carried out quit'}
    Stop-App
    # Control mode, against the owned loopback peer only.
    $env:HIVEOPS_SHADOW='false'
    Say 'abc12345' 4 'Alice' '!fastrestart'
    Start-App;Start-Sleep -Seconds 2
    if(@(Commands|Where-Object {$_ -ne 'status'}).Count -ne 0){throw 'A line written while HiveOps was stopped was run'}
    Say 'def67890' 5 'Bob' '!whoami';Expect-Sent 'tellraw 5 You are Bob*rank User*'
    Say 'def67890' 5 'Bob' '!kick alice spam';Expect-Result 'kick' 'refused'
    Say 'def67890' 5 'Bob' '!report alice spam';Expect-Result 'report' 'done'
    $reports=Request '/api/reports?open=true' 'GET' $null $moderator
    if($reports.total -ne 1 -or $reports.items[0].reason -ne 'spam'){throw 'Report missing'}
    Request ('/api/reports/'+$reports.items[0].id+'/clear') 'POST' $null $viewer 403|Out-Null
    Request ('/api/reports/'+$reports.items[0].id+'/clear') 'POST' $null $moderator 204|Out-Null
    Say 'abc12345' 4 'Alice' '!nextmap';Expect-Sent 'tellraw 4 The next map is Terminal*'
    Say 'abc12345' 4 'Alice' '!tempmute bob 1h shouting';Expect-Sent 'muteClient 5'
    Wait-For {(Penalties ('kind=tempmute&player_id='+$bob) $owner).items[0].delivery.state -eq 'sent'} 'Mute was not recorded as sent'
    Add-Log $log @('2:40 Q;def67890;5;Bob','2:41 J;def67890;6;Bob');Set-Content -LiteralPath $players -Value "4 abc12345 Alice`n6 def67890 Bob"
    Expect-Sent 'muteClient 6'
    $script:clock=41
    Say 'abc12345' 4 'Alice' '!unmute bob';Expect-Sent 'unmute 6'
    Say 'abc12345' 4 'Alice' '!setlevel bob moderator';Expect-Result 'setlevel' 'done'
    if(@((Request '/api/ranks' 'GET' $null $owner).ranks).Count -ne 2){throw 'Rank missing'}
    # A linked staff account logs in with a code from the website.
    $settings.require_login=$true;Request '/api/chat-settings' 'PUT' $settings $owner 204|Out-Null
    $staff=@(Request '/api/staff' 'GET' $null $owner)|Where-Object {$_.username -eq 'smoke-moderator'}
    Request '/api/account/game-code' 'POST' $null $moderator 409|Out-Null
    Request ('/api/staff/'+$staff.id+'/player') 'PUT' @{player_id=$bob} $owner 204|Out-Null
    Say 'def67890' 6 'Bob' '!list';Expect-Result 'list' 'refused'
    $code=(Request '/api/account/game-code' 'POST' $null $moderator).code
    Say 'def67890' 6 'Bob' "!login $code";Expect-Result 'login' 'done'
    Say 'def67890' 6 'Bob' '!list';Expect-Result 'list' 'done'
    if((Typed|ConvertTo-Json -Depth 5) -match $code){throw 'A code was stored'}
    $settings.require_login=$false;Request '/api/chat-settings' 'PUT' $settings $owner 204|Out-Null
    # Restart keeps the process, history and settings; quit ends it.
    $process=$script:app.Id;$count=@(Typed).Count
    Say 'abc12345' 4 'Alice' '!restart';Start-Sleep -Seconds 2
    Wait-For {(Request '/healthz').status -eq 'ok' -and (Request '/api/diagnostics' 'GET' $null $owner).uptime_seconds -lt 20} 'Restart did not finish'
    if($script:app.HasExited -or $script:app.Id -ne $process -or @(Typed).Count -ne $count+1){throw 'Restart lost the process or history'}
    Start-Sleep -Seconds 2
    Say 'abc12345' 4 'Alice' '!uptime';Expect-Result 'uptime' 'done'
    if(-not $KeepRunning){
        Say 'abc12345' 4 'Alice' '!quit'
        if(-not $script:app.WaitForExit(15000) -or $script:app.ExitCode -ne 0){throw 'Quit did not stop HiveOps cleanly'}
    }
    if($KeepRunning){
        @{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;staff_password=$staffPassword;server_id=$a.id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/chat-preview-state.json');$keep=$true
    }
    [pscustomobject]@{Result='PASS';ShadowSendsNothing=$true;OffByDefault=$true;OldLinesNeverRun=$true;RanksEnforced=$true;ReportsHandled=$true;MuteFollowsPlayer=$true;LoginCodes=$true;RestartAndQuit=$true;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
