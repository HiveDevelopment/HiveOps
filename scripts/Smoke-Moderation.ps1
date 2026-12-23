#requires -Version 7.0
# Isolated native check of warnings, kicks, bans and enforcement. It creates its
# own database, accounts, logs and loopback game-server stand-in under bin/, and
# stops only the processes it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-moderation-'+[Guid]::NewGuid().ToString('N'))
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
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Moderation server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    foreach($role in @('moderator','viewer')){
        $account=Request '/api/staff' 'POST' @{username="smoke-$role";password=$staffPassword;role=$role} $owner 201
        Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id;moderate=($role -eq 'moderator')})} $owner 204|Out-Null
    }
    Stop-App
    $log=Join-Path $fixture 'games.log'
    Add-Log $log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:12 J;def67890;5;Bob')
    @{sources=@(@{server_id=$a.id;path=$log})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    # Default shadow mode: everything is recorded and nothing reaches the server.
    Start-App
    $moderator=Login 'smoke-moderator' $staffPassword;$viewer=Login 'smoke-viewer' $staffPassword
    if(-not (Request '/api/diagnostics' 'GET' $null $owner).shadow_mode){throw 'Default shadow changed'}
    Wait-For {@(Request '/api/players?q=abc12345' 'GET' $null $owner).Count -eq 1} 'Player was not collected'
    $alice=@(Request '/api/players?q=abc12345' 'GET' $null $owner)[0].id;$bob=@(Request '/api/players?q=def67890' 'GET' $null $owner)[0].id
    Wait-For {(Request ('/api/player-sessions?open=true&server_id='+$a.id) 'GET' $null $owner).total -eq 2} 'Connections were not prepared'
    Penalise $viewer $alice $a.id 'warn' 0 403|Out-Null
    Penalise $moderator $alice $a.id 'ban' 0 403|Out-Null
    Penalise $moderator $alice $a.id 'warn'|Out-Null
    Penalise $owner $alice $a.id 'ban'|Out-Null
    $page=Penalties ('player_id='+$alice) $owner
    if($page.total -ne 2 -or @($page.items|Where-Object {$_.delivery.state -ne 'shadow'}).Count -ne 0){throw 'Shadow records incorrect'}
    Start-Sleep -Milliseconds 1500
    if((Commands).Count -ne 0){throw 'Shadow mode sent a command'}
    Stop-App
    # Control mode against the owned loopback peer only. The waiting ban applies.
    $env:HIVEOPS_SHADOW='false'
    Add-Log $log @('0:20 say;def67890;5;Bob;hello')
    Start-App
    Wait-For {(Penalties ('active=true&player_id='+$alice) $owner).items[0].delivery.state -eq 'confirmed'} 'Waiting ban was not enforced'
    $sent=Commands
    if(($sent -join '|') -cne 'status|clientkick 4 "You are permanently banned. Reason: Smoke test"|status'){throw ('Unexpected commands: '+($sent -join '|'))}
    # Leaving and rejoining is caught again; another player is never touched.
    Add-Log $log @('0:30 Q;abc12345;4;Alice','0:40 J;abc12345;6;Alice');Add-Content -LiteralPath $players -Value '6 abc12345 Alice'
    Wait-For {@(Commands|Where-Object {$_ -like 'clientkick 6 *'}).Count -eq 1} 'Rejoin was not enforced'
    Wait-For {(Penalties ('active=true&player_id='+$alice) $owner).items[0].delivery.state -eq 'confirmed'} 'Rejoin removal unconfirmed'
    $ban=(Penalties ('active=true&player_id='+$alice) $owner).items[0]
    Request ('/api/penalties/'+$ban.id+'/lift') 'POST' @{reason='Appeal accepted'} $moderator 403|Out-Null
    Request ('/api/penalties/'+$ban.id+'/lift') 'POST' @{reason='Appeal accepted'} $owner 204|Out-Null
    $kicks=@(Commands|Where-Object {$_ -like 'clientkick*'}).Count
    Add-Log $log @('0:50 Q;abc12345;6;Alice','1:00 J;abc12345;7;Alice');Add-Content -LiteralPath $players -Value '7 abc12345 Alice'
    Start-Sleep -Seconds 3
    if(@(Commands|Where-Object {$_ -like 'clientkick*'}).Count -ne $kicks){throw 'Lifted ban was enforced'}
    Penalise $moderator $bob $a.id 'kick'|Out-Null
    Wait-For {(Penalties ('player_id='+$bob) $owner).items[0].delivery.state -eq 'confirmed'} 'Kick was not confirmed'
    Penalise $owner $alice '' 'tempban' 60|Out-Null
    Wait-For {(Penalties ('active=true&player_id='+$alice) $owner).items[0].delivery.state -eq 'confirmed'} 'All-server ban was not enforced'
    # History survives a restart, and a finished removal is not repeated.
    $before=(Commands).Count;$total=(Penalties 'page=1' $owner).total
    Stop-App;Start-App;Start-Sleep -Seconds 2
    if((Penalties 'page=1' $owner).total -ne $total -or (Commands).Count -ne $before){throw 'Restart changed history or repeated a removal'}
    if($KeepRunning){
        Set-Content -LiteralPath $players -Value "5 def67890 Bob";Add-Log $log @('1:10 J;def67890;5;Bob')
        @{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;staff_password=$staffPassword;server_id=$a.id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/moderation-preview-state.json');$keep=$true
    }
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;ShadowSendsNothing=$true;WaitingBanEnforced=$true;RejoinEnforced=$true;LiftStopsEnforcement=$true;KickConfirmed=$true;AllServerBan=$true;RolesEnforced=$true;RestartNoRepeat=$true;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
