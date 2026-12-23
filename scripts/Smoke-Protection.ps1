#requires -Version 7.0
# Isolated native check of address history, ban evasion, names, VPN lists, the word
# filter, range bans, notes and ban announcements. It creates its
# own database, accounts, logs and loopback game-server stand-in under bin/, and
# stops only the processes it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-protection-'+[Guid]::NewGuid().ToString('N'))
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
function Events {Request '/api/protection/events' 'GET' $null $owner}
function Connections([string]$Player){Request ('/api/players/'+$Player+'/connections') 'GET' $null $owner}
function Commands {if(Test-Path -LiteralPath $record){return @(Get-Content -LiteralPath $record)};return @()}
function Add-Log([string]$Path,[string[]]$Lines){[IO.File]::AppendAllText($Path,($Lines -join "`n")+"`n")}
$players=Join-Path $fixture 'players.txt';$record=Join-Path $fixture 'commands.txt'
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value "4 abc12345 Alice@203.0.113.5`n5 def67890 xx@203.0.113.6"
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    $env:HIVEOPS_DATA_DIR=$fixture;$env:HIVEOPS_LISTEN='127.0.0.1:'+$port;$env:HIVEOPS_MONITORING='false';$env:HIVEOPS_SECURE_COOKIES='false';$env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE','HIVEOPS_VPN_RANGES_FILE','HIVEOPS_COUNTRY_DATABASE_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    $env:HIVEOPS_CREDENTIAL_KEY_FILE=Join-Path $fixture 'credentials.key'
    $ownerPassword|& $binaryPath --setup-admin --username smoke|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Protection server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    $account=Request '/api/staff' 'POST' @{username='smoke-moderator';password=$staffPassword;role='moderator'} $owner 201
    Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id;moderate=$true})} $owner 204|Out-Null
    $settings=(Request '/api/protection/settings' 'GET' $null $owner).settings
    if($settings.addresses.record -or $settings.evasion.enabled -or $settings.names.enabled -or $settings.language.enabled -or $settings.vpn -ne 'off' -or $settings.servers[0].enabled){throw 'Protection is on by default'}
    $settings.vpn='list';Request '/api/protection/settings' 'PUT' $settings $owner 400|Out-Null
    Stop-App
    Set-Content -LiteralPath (Join-Path $fixture 'vpn.txt') -Value "# fixture`n198.51.100.0/24"
    $env:HIVEOPS_VPN_RANGES_FILE=Join-Path $fixture 'vpn.txt'
    $log=Join-Path $fixture 'games.log'
    Add-Log $log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:12 J;def67890;5;xx')
    @{sources=@(@{server_id=$a.id;path=$log})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    # Default shadow mode: checks are recorded and nothing but status is sent.
    Start-App
    $settings=(Request '/api/protection/settings' 'GET' $null $owner).settings
    $settings.addresses.record=$true;$settings.evasion.enabled=$true;$settings.names.enabled=$true;$settings.vpn='list';$settings.announce_bans=$true
    $settings.language.enabled=$true;$settings.language.words=@('fixtureword');$settings.servers[0].enabled=$true
    Request '/api/protection/settings' 'PUT' $settings $owner 204|Out-Null
    $moderator=Login 'smoke-moderator' $staffPassword
    Request '/api/protection/settings' 'GET' $null $moderator 403|Out-Null
    Wait-For {(Events).total -eq 1} 'Shadow record missing'
    if((Events).items[0].state -ne 'shadow' -or @(Commands|Where-Object {$_ -ne 'status'}).Count -ne 0){throw 'Shadow mode acted'}
    $alice=@(Request '/api/players?q=abc12345' 'GET' $null $owner)[0].id
    Wait-For {(Connections $alice).addresses[0].address -eq '203.0.113.5'} 'Address was not recorded'
    Request ('/api/players/'+$alice+'/connections') 'GET' $null $moderator 403|Out-Null
    Request ('/api/players/'+$alice+'/notes') 'POST' @{server_id=$a.id;note='Smoke note'} $moderator 204|Out-Null
    if(@(Request ('/api/players/'+$alice+'/notes') 'GET' $null $moderator).Count -ne 1){throw 'Note missing'}
    Stop-App
    # Control mode against the owned loopback peer only.
    $env:HIVEOPS_SHADOW='false'
    Add-Log $log @('0:20 say;abc12345;4;Alice;hello')
    Start-App
    Wait-For {@(Commands|Where-Object {$_ -like 'clientkick 5 *'}).Count -eq 1} 'Short name was not removed'
    Request '/api/penalties' 'POST' @{player_id=$alice;server_id=$a.id;all_servers=$false;kind='ban';reason='afk';duration_minutes=0;confirm=$true} $owner 201|Out-Null
    Wait-For {(Commands) -ccontains 'clientkick 4 "You are permanently banned. Reason: Away from keyboard"'} 'Preset reason was not used'
    Wait-For {(Commands) -ccontains 'sayraw Alice has been banned'} 'Ban was not announced'
    # The same address with a new identity is caught, and so is a listed VPN.
    Add-Content -LiteralPath $players -Value "6 aaa11111 Again@203.0.113.5`n7 bbb22222 Hidden@198.51.100.4`n8 ccc33333 Welcome@203.0.113.9"
    Add-Log $log @('0:30 Q;abc12345;4;Alice','0:31 J;aaa11111;6;Again','0:32 J;bbb22222;7;Hidden','0:33 J;ccc33333;8;Welcome')
    Wait-For {@(Commands|Where-Object {$_ -like 'clientkick 6 *Away from keyboard*'}).Count -eq 1} 'Ban evasion was not caught'
    Wait-For {@(Commands|Where-Object {$_ -like 'clientkick 7 *VPN*'}).Count -eq 1} 'Listed VPN was not removed'
    # Unlinking lets the second identity in.
    $again=@(Request '/api/players?q=aaa11111' 'GET' $null $owner)[0].id
    if(@((Connections $again).linked_bans).Count -ne 1){throw 'Link missing'}
    Request ('/api/players/'+$again+'/exemptions') 'PUT' @{server_id=$a.id;all_servers=$false;kind='link';exempt=$true} $owner 204|Out-Null
    Add-Content -LiteralPath $players -Value '9 aaa11111 Again@203.0.113.5'
    Add-Log $log @('0:40 Q;aaa11111;6;Again','0:41 J;aaa11111;9;Again','0:42 say;ccc33333;8;Welcome;fixtureword')
    Wait-For {@((Events).items|Where-Object {$_.rule -eq 'language' -and $_.state -eq 'recorded'}).Count -eq 1} 'Word filter did not warn'
    # A banned range removes the player at the next regular check.
    Request '/api/address-bans' 'POST' @{server_id=$a.id;all_servers=$false;network='203.0.113.9/32';reason='Smoke'} $owner 204|Out-Null
    Wait-For {@(Commands|Where-Object {$_ -like 'clientkick 8 *not allowed to join*'}).Count -eq 1} 'Banned range was not enforced' 300
    if(@(Commands|Where-Object {$_ -like 'clientkick 9 *'}).Count -ne 0){throw 'Unlinked player was removed'}
    if((Get-ChildItem -LiteralPath $fixture -Filter 'app-*.log'|Get-Content -Raw) -match '203\.0\.113|198\.51\.100'){throw 'An address reached the application log'}
    if($KeepRunning){@{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;staff_password=$staffPassword;server_id=$a.id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/protection-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';OffByDefault=$true;ShadowOnlyRecords=$true;NameRemoved=$true;PresetReason=$true;BanAnnounced=$true;EvasionCaught=$true;UnlinkWorks=$true;VPNListBlocked=$true;WordFilterWarns=$true;RangeEnforced=$true;AddressesNotLogged=$true;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
