#requires -Version 7.0
# Isolated native check of stage 6: the game script settings, health, log delay,
# live radar, cheat detection and one in-game teleport. It creates its own database,
# accounts, logs and loopback game-server stand-in under bin/, contacts no outside
# service, and stops only the processes it started. The stand-in answers like the
# script would; the script itself is not run, because that needs a real game.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$fixture=Join-Path $projectRoot ('bin/smoke-script-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture,(Join-Path $fixture 'data') -Force|Out-Null
$binaryPath=Join-Path $fixture 'hiveops-under-test.exe'
Copy-Item -LiteralPath $Binary -Destination $binaryPath
$saved=@{}
foreach($item in Get-ChildItem Env:HIVEOPS_*){$saved[$item.Name]=$item.Value;Remove-Item ('Env:'+$item.Name)}
$listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
$url='http://127.0.0.1:'+$port
$headers=@{'X-HiveOps-Request'='1'}
$ownerPassword=[Guid]::NewGuid().ToString('N');$staffPassword=[Guid]::NewGuid().ToString('N')
$script:app=$null;$peer=$null;$keep=$false
$config=Join-Path $fixture 'hiveops.json';$record=Join-Path $fixture 'commands.txt';$players=Join-Path $fixture 'players.txt';$log=Join-Path $fixture 'games.log'
function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200){
    $options=@{Uri=$url+$Path;Method=$Method;Headers=$headers;TimeoutSec=10;SkipHttpErrorCheck=$true}
    if($Session){$options.WebSession=$Session};if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
    $r=Invoke-WebRequest @options
    if($r.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($r.StatusCode), wanted $Expected"}
    if($r.Content -and $r.Headers.'Content-Type' -match 'json'){return ($r.Content|ConvertFrom-Json)}
    return $r.Content
}
function Login([string]$Username,[string]$Password){$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$Username;password=$Password} $session|Out-Null;return $session}
function Wait-For([scriptblock]$Condition,[string]$Failure,[int]$Attempts=150){for($attempt=0;$attempt -lt $Attempts;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 150};throw $Failure}
function Stop-App {if($script:app -and -not $script:app.HasExited){Stop-Process -Id $script:app.Id;$script:app.WaitForExit(5000)|Out-Null};$script:app=$null}
function Start-App {$script:app=Start-Process -FilePath $binaryPath -ArgumentList @('--config',('"'+$config+'"')) -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('app-'+[Guid]::NewGuid().ToString('N')+'.log'));Wait-For {(Request '/healthz').status -eq 'ok'} 'Application unavailable'}
function Set-Config([hashtable]$Change){$v=Get-Content -Raw -LiteralPath $config|ConvertFrom-Json -AsHashtable;foreach($k in $Change.Keys){$v[$k]=$Change[$k]};$v|ConvertTo-Json -Depth 5|Set-Content -LiteralPath $config}
function Add-Log([string[]]$Lines){[IO.File]::AppendAllText($log,($Lines -join "`n")+"`n")}
function Commands {if(Test-Path -LiteralPath $record){return @(Get-Content -LiteralPath $record)};return @()}
# A hit whose attack button was never pressed, in the form the script writes.
function Hit([int]$Number,[string]$Guid){"$(10+$Number):00 HIVEOPS;H;1;D;$Guid;bcd12345;ak47_mp;torso_lower;MOD_RIFLE_BULLET;$(10000+$Number*2000);600;0;2,40,0.1;1.8,39.8,0.1;1.9,39.9,0.1;2,40,0.1;2.1,40.1,0.1;2.2,40.2,0.1"}
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value @('4 abc12345 Alice','6 bcd12345 Bob')
    Add-Log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:11 J;bcd12345;6;Bob')
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'),'-script',('"'+$log+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    @{listen="127.0.0.1:$port";data_dir='data';database_provider='sqlite';secure_cookies=$false;credential_key_file='credentials.key'}|ConvertTo-Json|Set-Content -LiteralPath $config
    $ownerPassword|& $binaryPath --config $config --setup-admin --username smoke 2>$null|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Script server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    $b=Request '/api/servers' 'POST' @{name='SIMULATOR - Other server';address='127.0.0.1';port=9;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    $account=Request '/api/staff' 'POST' @{username='smoke-moderator';password=$staffPassword;role='moderator'} $owner 201
    Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$b.id;moderate=$true})} $owner 204|Out-Null
    Stop-App
    @{sources=@(@{server_id=$a.id;path=$log})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    Set-Config @{log_sources_file='log-sources.json'}
    Start-App

    # Off by default, and only an owner turns it on.
    $moderator=Login 'smoke-moderator' $staffPassword
    Request '/api/script-settings' 'GET' $null $moderator 403|Out-Null
    $settings=(Request '/api/script-settings' 'GET' $null $owner).settings
    if($settings.action -ne 'record' -or @($settings.servers|Where-Object {$_.enabled -or $_.detection}).Count){throw 'The game script is on by default'}
    foreach($server in $settings.servers){if($server.server_id -eq $a.id){$server.enabled=$true;$server.detection=$true}}
    $settings.action='flag'
    Request '/api/script-settings' 'PUT' $settings $owner 204|Out-Null

    # Shadow mode: the checks read the log and only record, and nothing is sent.
    Wait-For {(Request ('/api/players?page=1&page_size=25') 'GET' $null $owner).total -eq 2} 'Players missing'
    Start-Sleep -Seconds 1
    Add-Log @((Hit 1 'abc12345'),(Hit 2 'abc12345'),(Hit 3 'bot00001'))
    Wait-For {(Request '/api/detections' 'GET' $null $owner).total -eq 1} 'No cheat detection result'
    $found=(Request '/api/detections' 'GET' $null $owner).items[0]
    if($found.state -ne 'shadow' -or $found.check -ne 'button' -or $found.name -ne 'Alice'){throw 'Wrong cheat detection result'}
    if((Request '/api/detections' 'GET' $null $moderator).total -ne 0){throw 'A result crossed server access'}
    if((Request ('/api/servers/'+$a.id+'/radar') 'GET' $null $owner).state -ne 'error'){throw 'Radar works in shadow mode'}
    if((Request ('/api/servers/'+$a.id+'/events') 'GET' $null $owner|ConvertTo-Json -Depth 6) -match 'ScriptReport'){throw 'Script reports fill the activity list'}
    if(@(Commands).Count -ne 0){throw 'Shadow mode sent something'}

    # Control mode against the owned stand-in.
    Stop-App;Set-Config @{shadow=$false};Start-App
    $owner=Login 'smoke' $ownerPassword;$moderator=Login 'smoke-moderator' $staffPassword
    Wait-For {(Request '/api/script-settings' 'GET' $null $owner).health.($a.id).version -eq '4'} 'The script was not found'
    Wait-For {(Request '/api/server-delays' 'GET' $null $owner).($a.id).log.measured_at -gt 0} 'No log delay' 600
    $delay=(Request '/api/server-delays' 'GET' $null $owner).($a.id).log.ms
    if($delay -le 0 -or $delay -gt 10000){throw 'Log delay is out of range'}
    if(@(Commands|Where-Object {$_ -like '*hiveops_radar*'}).Count){throw 'The radar was read without a viewer'}
    Request ('/api/servers/'+$a.id+'/radar') 'GET' $null $moderator 403|Out-Null
    Wait-For {$v=Request ('/api/servers/'+$a.id+'/radar') 'GET' $null $owner;$v.state -eq 'live' -and @($v.players).Count -eq 2} 'No live radar'
    if((Request ('/api/servers/'+$a.id+'/radar') 'GET' $null $owner).players[0].name -ne 'Alice'){throw 'Radar name is wrong'}
    Add-Log @((Hit 5 'abc12345'))
    Wait-For {(Request '/api/detections' 'GET' $null $owner).items[0].state -eq 'flagged'} 'The player was not flagged'

    # One chat command through the script.
    $document=(Request '/api/chat-settings' 'GET' $null $owner).settings
    foreach($server in $document.servers){if($server.server_id -eq $a.id){$server.enabled=$true}}
    Request '/api/chat-settings' 'PUT' $document $owner 204|Out-Null
    Request '/api/ranks' 'PUT' @{player_id=$found.player_id;all_servers=$true;server_id='';rank=6} $owner 204|Out-Null
    Add-Log @('20:00 say;abc12345;4;Alice;!gotoplayer bob')
    Wait-For {@(Commands|Where-Object {$_ -match '^set hiveops_command "[0-9a-f]{8}\|to\|4\|abc12345\|6,bcd12345"$'}).Count -eq 1} 'Teleport was not sent'
    Wait-For {@(Commands|Where-Object {$_ -like 'tellraw 4 *Teleported to Bob*'}).Count -eq 1} 'Teleport was not confirmed'
    $history=Request ('/api/servers/'+$a.id+'/rcon/commands') 'GET' $null $owner|ConvertTo-Json -Depth 6
    if($history -match '"script"'){throw 'Polling fills the command history'}
    if($KeepRunning){@{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;server_id=$a.id;player_id=$found.player_id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/script-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';OffByDefault=$true;ShadowOnlyRecords=$true;ScriptFound=$true;LogDelayMilliseconds=[Math]::Round($delay);RadarOnlyWhileWatched=$true;CheatDetection=$true;Teleport=$true;ServerAccess=$true;RealGameTested=$false;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($item in Get-ChildItem Env:HIVEOPS_*){Remove-Item ('Env:'+$item.Name)}
    foreach($key in $saved.Keys){Set-Item ('Env:'+$key) $saved[$key]}
}
