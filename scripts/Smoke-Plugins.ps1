#requires -Version 7.0
# Isolated native check of plugins: off by default, owner only, shadow mode, a text
# command, !plugins, server access, renamed commands and restarts. It creates its own
# database, accounts, logs and loopback game-server stand-in under bin/, contacts no
# outside service, and stops only the processes it started.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$fixture=Join-Path $projectRoot ('bin/smoke-plugins-'+[Guid]::NewGuid().ToString('N'))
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
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value @('4 abc12345 Alice','6 bcd12345 Bob')
    Add-Log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:11 J;bcd12345;6;Bob')
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    @{listen="127.0.0.1:$port";data_dir='data';database_provider='sqlite';secure_cookies=$false;credential_key_file='credentials.key'}|ConvertTo-Json|Set-Content -LiteralPath $config
    $ownerPassword|& $binaryPath --config $config --setup-admin --username smoke 2>$null|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Plugin server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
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
    Request '/api/plugins' 'GET' $null $moderator 403|Out-Null
    $plugin=(Request '/api/plugins' 'GET' $null $owner).plugins|Where-Object id -eq 'text-commands'
    if($plugin.running -or @($plugin.servers).Count){throw 'A plugin is on by default'}
    $change=@{servers=@($a.id);settings=@{commands=@(@{name='discord';answer='Join us at example.com/chat';rank='0'},@{name='staffinfo';answer='Staff meet on Sunday';rank='3'})}}
    Request '/api/plugins/text-commands' 'PUT' $change $moderator 403|Out-Null
    $taken=@{servers=@($a.id);settings=@{commands=@(@{name='kick';answer='x';rank='0'})}}
    Request '/api/plugins/text-commands' 'PUT' $taken $owner 400|Out-Null
    Request '/api/plugins/text-commands' 'PUT' $change $owner 204|Out-Null
    $document=(Request '/api/chat-settings' 'GET' $null $owner).settings
    foreach($server in $document.servers){$server.enabled=$true}
    Request '/api/chat-settings' 'PUT' $document $owner 204|Out-Null

    # Shadow mode records the command and sends nothing.
    Wait-For {(Request ('/api/players?page=1&page_size=25') 'GET' $null $owner).total -eq 2} 'Players missing'
    Start-Sleep -Seconds 1
    Add-Log @('1:00 say;abc12345;4;Alice;!discord')
    Wait-For {(Request '/api/chat-commands/history' 'GET' $null $owner).items[0].state -eq 'shadow'} 'Shadow command missing'
    if(@(Commands).Count -ne 0){throw 'Shadow mode sent something'}
    # Staff without access to the server do not learn about its plugin command.
    if((Request '/api/chat-commands' 'GET' $null $moderator|ConvertTo-Json -Depth 6) -match 'example.com'){throw 'A plugin command crossed server access'}
    if((Request '/api/chat-commands' 'GET' $null $owner|ConvertTo-Json -Depth 6) -notmatch 'example.com'){throw 'The plugin command is not listed'}

    # Control mode against the owned stand-in; the choice survives the restart.
    Stop-App;Set-Config @{shadow=$false};Start-App
    $owner=Login 'smoke' $ownerPassword
    Wait-For {((Request '/api/plugins' 'GET' $null $owner).plugins|Where-Object id -eq 'text-commands').running} 'The plugin did not start again'
    $found=(Request '/api/players?page=1&page_size=25' 'GET' $null $owner).items|Where-Object name -eq 'Alice'
    Start-Sleep -Seconds 2
    Add-Log @('2:00 say;abc12345;4;Alice;!discord')
    Wait-For {@(Commands|Where-Object {$_ -like 'tellraw 4 *example.com/chat*'}).Count -eq 1} 'The plugin did not answer'
    Add-Log @('2:05 say;abc12345;4;Alice;!staffinfo')
    Wait-For {@(Commands|Where-Object {$_ -like 'tellraw 4 *needs the Moderator rank*'}).Count -eq 1} 'The rank was not checked'
    Request '/api/ranks' 'PUT' @{player_id=$found.id;all_servers=$true;server_id='';rank=6} $owner 204|Out-Null
    Add-Log @('2:10 say;abc12345;4;Alice;!plugins')
    Wait-For {@(Commands|Where-Object {$_ -like 'tellraw 4 *Text commands 1.0 by HiveSoftware*'}).Count -eq 1} '!plugins did not list the plugin'

    # Turned off again, the command is unknown and its settings stay.
    $change.servers=@()
    Request '/api/plugins/text-commands' 'PUT' $change $owner 204|Out-Null
    Add-Log @('2:20 say;abc12345;4;Alice;!discord')
    Wait-For {@(Commands|Where-Object {$_ -like 'tellraw 4 *There is no command called discord*'}).Count -eq 1} 'The plugin still answers'
    $plugin=(Request '/api/plugins' 'GET' $null $owner).plugins|Where-Object id -eq 'text-commands'
    if($plugin.running -or @($plugin.settings.commands).Count -ne 2){throw 'Turning the plugin off lost its settings'}
    $change.servers=@($a.id);Request '/api/plugins/text-commands' 'PUT' $change $owner 204|Out-Null
    if($KeepRunning){@{pid=$script:app.Id;peer_pid=$peer.Id;url=$url;username='smoke';password=$ownerPassword;server_id=$a.id;player_id=$found.player_id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/plugins-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';OffByDefault=$true;OwnerOnly=$true;ShadowOnlyRecords=$true;TextCommand=$true;RankChecked=$true;ListPlugins=$true;ServerAccess=$true;SettingsKept=$true;RealGameTested=$false;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($item in Get-ChildItem Env:HIVEOPS_*){Remove-Item ('Env:'+$item.Name)}
    foreach($key in $saved.Keys){Set-Item ('Env:'+$key) $saved[$key]}
}
