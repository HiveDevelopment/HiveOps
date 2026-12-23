#requires -Version 7.0
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-remote-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force|Out-Null
$saved=@{}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
function Free-Port {$l=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$l.Start();$port=$l.LocalEndpoint.Port;$l.Stop();return $port}
$appPort=Free-Port;$relayPort=Free-Port
while($relayPort -eq $appPort){$relayPort=Free-Port}
$url='http://127.0.0.1:'+$appPort
$relayURL='http://127.0.0.1:'+$relayPort
$password=[Guid]::NewGuid().ToString('N')
$headers=@{'X-HiveOps-Request'='1'}
$script:app=$null;$script:relay=$null;$script:session=$null;$keep=$false
function Request([string]$Path,[string]$Method='GET',$Body=$null){
    $options=@{Uri=$url+$Path;Method=$Method;TimeoutSec=5;Headers=$headers}
    if($script:session){$options.WebSession=$script:session}
    if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 6}
    Invoke-RestMethod @options
}
function Wait-For([scriptblock]$Condition,[string]$Failure){for($attempt=0;$attempt -lt 80;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 200};throw $Failure}
function Stop-App {if($script:app -and -not $script:app.HasExited){Stop-Process -Id $script:app.Id;$script:app.WaitForExit(5000)|Out-Null};$script:app=$null}
function Stop-Relay {if($script:relay -and -not $script:relay.HasExited){Stop-Process -Id $script:relay.Id;$script:relay.WaitForExit(5000)|Out-Null};$script:relay=$null}
function Start-App {$script:app=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('app-'+[Guid]::NewGuid().ToString('N')+'.log'));Wait-For {(Request '/healthz').status -eq 'ok'} 'Application unavailable'}
function Start-Relay {
    $script:relay=Start-Process -FilePath $binaryPath -ArgumentList @('--log-relay','--relay-sources',('"'+$relayConfig+'"'),'--relay-token-file',('"'+$tokenFile+'"'),'--relay-listen',('127.0.0.1:'+$relayPort)) -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('relay-'+[Guid]::NewGuid().ToString('N')+'.log'))
    Wait-For { $r=Invoke-WebRequest -Uri ($relayURL+'/v1/logs/'+$server.id) -SkipHttpErrorCheck -TimeoutSec 2; $r.StatusCode -eq 401 } 'Relay unavailable/authentication not enforced'
}
try{
    $env:HIVEOPS_DATA_DIR=$fixture;$env:HIVEOPS_LISTEN='127.0.0.1:'+$appPort;$env:HIVEOPS_MONITORING='false';$env:HIVEOPS_SECURE_COOKIES='false';$env:HIVEOPS_DATABASE_PROVIDER='sqlite';$env:HIVEOPS_PUBLIC_WEB='true';$env:HIVEOPS_PUBLIC_CHAT='true'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    $password|& $binaryPath --setup-admin --username smoke
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    Invoke-RestMethod -Uri ($url+'/api/auth/login') -Method Post -Headers $headers -ContentType application/json -Body (@{username='smoke';password=$password}|ConvertTo-Json) -SessionVariable ownerSession|Out-Null
    $script:session=$ownerSession
    $server=Request '/api/servers' 'POST' @{name='Isolated remote log fixture';address='127.0.0.1';port=28960;game='iw4x'}
    Request ('/api/servers/'+$server.id+'/publication') 'PUT' @{published=$true;chat=$true;roster=$true;profiles=$true;join=$true} | Out-Null
    Stop-App
    $gameLog=Join-Path $fixture 'games.log';$tokenFile=Join-Path $fixture 'relay.token';$relayConfig=Join-Path $fixture 'relay-sources.json'
    [IO.File]::WriteAllText($gameLog,"0:01 J;remote-player;0;Remote Player`n0:02 say;remote-player;0;Remote Player;remote hello`n")
    $originalHash=(Get-FileHash -LiteralPath $gameLog).Hash
    @{sources=@(@{server_id=$server.id;path=$gameLog})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath $relayConfig
    & $binaryPath --generate-log-token $tokenFile
    if($LASTEXITCODE -ne 0){throw 'Token generation failed'}
    Start-Relay
    @{sources=@(@{server_id=$server.id;url=$relayURL+'/v1/logs/'+$server.id;token_file=$tokenFile})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    $env:HIVEOPS_LOG_SOURCES_FILE=Join-Path $fixture 'log-sources.json'
    Start-App
    $detailPath='/api/public/servers/'+$server.id
    Wait-For { @((Request $detailPath).activity|Where-Object message -eq 'remote hello').Count -eq 1 } 'Remote chat did not publish'
    if((Get-FileHash -LiteralPath $gameLog).Hash -ne $originalHash){throw 'Reader changed source bytes'}
    [IO.File]::AppendAllText($gameLog,'0:03 say;remote-player;0;Remote Player;partial')
    Start-Sleep -Milliseconds 1200
    if(@((Request $detailPath).activity|Where-Object message -eq 'partial complete').Count -ne 0){throw 'Partial chat published early'}
    [IO.File]::AppendAllText($gameLog," complete`n")
    Wait-For { @((Request $detailPath).activity|Where-Object message -eq 'partial complete').Count -eq 1 } 'Partial chat did not complete'
    Stop-Relay
    [IO.File]::AppendAllText($gameLog,"0:04 say;remote-player;0;Remote Player;after outage`n")
    Wait-For { (Request '/api/log-sources').PSObject.Properties[$server.id].Value.status -eq 'error' } 'Outage did not pause collection'
    Start-Relay
    Wait-For { @((Request $detailPath).activity|Where-Object message -eq 'after outage').Count -eq 1 } 'Outage recovery lost chat'
    Move-Item -LiteralPath $gameLog -Destination ($gameLog+'.1')
    [IO.File]::WriteAllText($gameLog,"0:05 say;remote-player;0;Remote Player;after rotation`n0:06 sayteam;remote-player;0;Remote Player;private team text`n0:07 say;remote-player;0;Remote Player;!private command`n")
    Wait-For { @((Request $detailPath).activity|Where-Object message -eq 'after rotation').Count -eq 1 } 'Rotation lost chat'
    Wait-For { (Request '/api/overview').pending -eq 0 -and (Request '/api/log-sources').PSObject.Properties[$server.id].Value.status -eq 'following' } 'Collection did not catch up'
    $before=Request '/api/overview';Stop-App;Start-App;Start-Sleep -Milliseconds 1400
    if((Request '/api/overview').processed -ne $before.processed){throw 'Restart duplicated events'}
    $details=Request $detailPath
    if(@($details.activity|Where-Object kind -eq 'chat').Count -ne 4 -or ($details|ConvertTo-Json -Depth 8).Contains('private')){throw 'Public chat filtering/count failed'}
    if(-not (Request '/api/diagnostics').shadow_mode){throw 'Default shadow changed'}
    $token=(Get-Content -LiteralPath $tokenFile -Raw).Trim()
    foreach($log in Get-ChildItem -LiteralPath $fixture -Filter '*.log'){if($log.Name -ne 'games.log' -and (Get-Content $log.FullName -Raw).Contains($token)){throw 'Token leaked to application logs'}}
    if($KeepRunning){@{pid=$script:app.Id;relay_pid=$script:relay.Id;url=$url;username='smoke';password=$password;server_id=$server.id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/remote-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;RemoteChat=$true;OutageResume=$true;Rotation=$true;RestartNoDuplicates=$true;SourceUnchanged=$true;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;Stop-Relay}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
