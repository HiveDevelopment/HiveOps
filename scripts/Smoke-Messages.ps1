#requires -Version 7.0
# Isolated native check of timed, welcome, streak and offline messages, server
# alerts, announcements and the Discord settings. It never contacts Discord and
# sends no news feed request. It creates its
# own database, accounts, logs and loopback game-server stand-in under bin/, and
# stops only the processes it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-messages-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force|Out-Null
$saved=@{}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE','HIVEOPS_VPN_RANGES_FILE','HIVEOPS_COUNTRY_DATABASE_FILE')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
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
function Wait-For([scriptblock]$Condition,[string]$Failure,[int]$Attempts=80){for($attempt=0;$attempt -lt $Attempts;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 150};throw $Failure}
function Stop-App {if($script:app -and -not $script:app.HasExited){Stop-Process -Id $script:app.Id;$script:app.WaitForExit(5000)|Out-Null};$script:app=$null}
function Start-App {$script:app=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('app-'+[Guid]::NewGuid().ToString('N')+'.log'));Wait-For {(Request '/healthz').status -eq 'ok'} 'Application unavailable'}
function Commands {if(Test-Path -LiteralPath $record){return @(Get-Content -LiteralPath $record)};return @()}
function Add-Log([string]$Path,[string[]]$Lines){[IO.File]::AppendAllText($Path,($Lines -join "`n")+"`n")}
$players=Join-Path $fixture 'players.txt';$record=Join-Path $fixture 'commands.txt'
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value "4 abc12345 Alice@203.0.113.5"
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    $env:HIVEOPS_DATA_DIR=$fixture;$env:HIVEOPS_LISTEN='127.0.0.1:'+$port;$env:HIVEOPS_MONITORING='true';$env:HIVEOPS_SECURE_COOKIES='false';$env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE','HIVEOPS_VPN_RANGES_FILE','HIVEOPS_COUNTRY_DATABASE_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    $env:HIVEOPS_CREDENTIAL_KEY_FILE=Join-Path $fixture 'credentials.key'
    $ownerPassword|& $binaryPath --setup-admin --username smoke|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Message server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    $account=Request '/api/staff' 'POST' @{username='smoke-moderator';password=$staffPassword;role='moderator'} $owner 201
    Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id;moderate=$true})} $owner 204|Out-Null
    $settings=(Request '/api/message-settings' 'GET' $null $owner).settings
    if($settings.servers[0].enabled -or $settings.timed.messages.Count -or $settings.welcome.player -or $settings.streaks.kills.Count){throw 'Messages are on by default'}
    Request '/api/message-settings' 'GET' $null (Login 'smoke-moderator' $staffPassword) 403|Out-Null
    Stop-App
    $log=Join-Path $fixture 'games.log'
    Add-Log $log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice')
    @{sources=@(@{server_id=$a.id;path=$log})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    # Default shadow mode: alerts and announcements work, the game hears nothing.
    Start-App
    $settings.servers[0].enabled=$true;$settings.servers[0].messages=@('Staff: {{ADMINS}}')
    $settings.timed.seconds=60;$settings.timed.messages=@("Next map {{NEXTMAP}}`nSeen {{TOTALPLAYERS}}")
    $settings.welcome.player='Hi {{ClientName}}, visit {{TimesConnected}}';$settings.welcome.everyone='{{ClientName}} joined from {{ClientLocation}}'
    $settings.streaks.kills=@(@{count=2;text='Two in a row'});$settings.streaks.suicide='Careful'
    $settings.alerts.failed_checks=1
    Request '/api/message-settings' 'PUT' $settings $owner 204|Out-Null
    $chat=(Request '/api/chat-settings' 'GET' $null $owner).settings
    $chat.servers[0].enabled=$true;Request '/api/chat-settings' 'PUT' $chat $owner 204|Out-Null
    $moderator=Login 'smoke-moderator' $staffPassword
    Add-Log $log @('0:12 J;ddd44444;9;Shadowed')
    # The stand-in answers RCON but no information query, so it counts as lost.
    Wait-For {(Request '/api/alerts' 'GET' $null $moderator).items[0].kind -eq 'lost'} 'Lost server alert missing' 300
    Request '/api/alerts/dismiss' 'POST' @{all=$true} $moderator 204|Out-Null
    if((Request '/api/alerts' 'GET' $null $moderator).total -ne 0 -or (Request '/api/alerts' 'GET' $null $owner).total -ne 1){throw 'Dismissal is not personal'}
    Request '/api/announcements' 'POST' @{all_servers=$true;title='Smoke cup';content='Friday';active=$true} $owner 204|Out-Null
    Request '/api/announcements' 'POST' @{server_id=$a.id;title='Private server';content='x';active=$true} $owner 204|Out-Null
    $public=@(Request '/api/public/announcements')
    if($public.Count -ne 1 -or $public[0].title -ne 'Smoke cup'){throw 'Public announcements are wrong'}
    Request '/api/discord-channels' 'POST' @{all_servers=$true;name='Bad';topics=@('servers');webhook='https://example.invalid/api/webhooks/1/x'} $owner 400|Out-Null
    if(@(Commands).Count -ne 0){throw 'Shadow mode sent something'}
    Stop-App
    # Control mode against the owned loopback peer only.
    $env:HIVEOPS_SHADOW='false'
    Start-App
    if((Request '/api/alerts' 'GET' $null $owner).total -ne 1){throw 'A restart repeated the alert'}
    Request '/api/ranks' 'PUT' @{player_id=@(Request '/api/players?q=abc12345' 'GET' $null $owner)[0].id;server_id=$a.id;all_servers=$false;rank=3} $owner 204|Out-Null
    Add-Content -LiteralPath $players -Value '6 bbb22222 Bob@203.0.113.7'
    Add-Log $log @('0:30 J;bbb22222;6;Bob')
    Wait-For {(Commands) -ccontains 'tellraw 6 Hi Bob, visit 1st'} 'Private welcome missing'
    Wait-For {(Commands) -ccontains 'sayraw Bob joined from an unknown location'} 'Public welcome missing'
    Add-Log $log @('0:31 K;abc12345;4;axis;Alice;bbb22222;6;allies;Bob;m4_mp;30;MOD_RIFLE_BULLET;torso','0:32 K;abc12345;4;axis;Alice;bbb22222;6;allies;Bob;m4_mp;30;MOD_RIFLE_BULLET;torso')
    Wait-For {(Commands) -ccontains 'tellraw 6 Two in a row'} 'Streak message missing'
    # A map change repeats the join and must not greet anybody again.
    Add-Log $log @('0:33 ShutdownGame:','0:00 InitGame: \mapname\mp_rust','0:01 J;bbb22222;6;Bob','0:01 J;abc12345;4;Alice')
    # Leave a message for a player who is gone and read it after the return.
    Set-Content -LiteralPath $players -Value '4 abc12345 Alice@203.0.113.5'
    Add-Log $log @('0:40 Q;bbb22222;6;Bob')
    Start-Sleep -Milliseconds 1500
    Add-Log $log @('0:41 say;abc12345;4;Alice;!om @bbb22222 See you Friday')
    Wait-For {@(Commands|Where-Object {$_ -clike 'tellraw 4 Bob can read your message*'}).Count -eq 1} 'Offline message was not stored'
    Add-Content -LiteralPath $players -Value '7 bbb22222 Bob@203.0.113.7'
    Add-Log $log @('0:50 J;bbb22222;7;Bob')
    Wait-For {(Commands) -ccontains 'tellraw 7 You have unread messages: 1. Type !readmessage to read them'} 'Unread hint missing'
    if(@(Commands|Where-Object {$_ -clike '*Hi Bob*'}).Count -ne 2 -or -not ((Commands) -ccontains 'tellraw 7 Hi Bob, visit 2nd')){throw 'Greeting count is wrong'}
    Add-Log $log @('0:51 say;bbb22222;7;Bob;!rm')
    Wait-For {(Commands) -ccontains 'tellraw 7 See you Friday'} 'Offline message was not shown'
    $board=Request '/api/staff-board' 'GET' $null $moderator
    if(@($board.staff).Count -ne 1 -or $board.staff[0].name -ne 'Alice'){throw 'Staff board is wrong'}
    $delay=(Request '/api/server-delays' 'GET' $null $moderator).($a.id)
    if($delay.rcon.ms -le 0 -or $delay.last_log_at -le 0){throw 'Delay was not measured'}
    Wait-For {(Commands) -ccontains 'sayraw Staff: Alice'} 'Server message missing' 500
    Wait-For {((Commands) -ccontains 'sayraw Next map Terminal with Team Deathmatch') -and ((Commands) -ccontains 'sayraw Seen 3')} 'Global message missing' 500
    if((Request '/api/chat-commands/history' 'GET' $null $owner|ConvertTo-Json -Depth 6) -match 'Friday'){throw 'Message text in the command record'}
    if($KeepRunning){@{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;staff_password=$staffPassword;server_id=$a.id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/messages-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';OffByDefault=$true;ShadowSendsNothing=$true;LostAlert=$true;PersonalDismissal=$true;PublicAnnouncements=$true;Welcomes=$true;NoRepeatAfterMapChange=$true;Streaks=$true;OfflineMessages=$true;StaffBoard=$true;Delay=$true;TimedMessages=$true;DiscordContacted=$false;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
