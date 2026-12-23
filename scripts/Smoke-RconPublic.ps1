#requires -Version 7.0
param([string]$Binary = '', [switch]$KeepRunning)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$fixture = Join-Path $projectRoot ('bin/smoke-rcon-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force | Out-Null
$savedEnvironment = @{}
foreach ($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE','HIVEOPS_SHADOW','HIVEOPS_PUBLIC_WEB','HIVEOPS_PUBLIC_CHAT','HIVEOPS_MAP_ASSETS_DIR')) { $savedEnvironment[$key] = [Environment]::GetEnvironmentVariable($key) }
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
$listener.Start(); $port = $listener.LocalEndpoint.Port; $listener.Stop()
$udp = [Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Loopback,0))
$url = 'http://127.0.0.1:' + $port
$password = [Guid]::NewGuid().ToString('N')
$headers = @{ 'X-HiveOps-Request' = '1' }
$previewProcess = $null
$retained = $false
$script:rconSmokeSession = $null
function Request([string]$Path, [string]$Method='GET', $Body=$null) {
    $options = @{ Uri=$url+$Path; Method=$Method; Headers=$headers; TimeoutSec=5 }
    if ($script:rconSmokeSession) { $options.WebSession = $script:rconSmokeSession }
    if ($null -ne $Body) { $options.ContentType='application/json'; $options.Body=$Body|ConvertTo-Json -Depth 8 -Compress }
    Invoke-RestMethod @options
}
function Verify-Status([string]$ServerID,[string]$WirePrefix,[string]$Reply) {
    $received = $udp.ReceiveAsync()
    $command = Request ('/api/servers/'+$ServerID+'/rcon/commands') 'POST' @{action='status'}
    if (-not $received.Wait(5000)) { throw 'No synthetic RCON packet received.' }
    $packet = $received.Result
    $text = [Text.Encoding]::Latin1.GetString($packet.Buffer)
    if (-not $text.StartsWith(([string][char]255)*4+$WirePrefix)) { throw 'Unexpected RCON framing.' }
    # The four prefix bytes must remain raw 0xff rather than UTF-8 text.
    $replyBytes = [byte[]](@(255,255,255,255) + [Text.Encoding]::UTF8.GetBytes('print'+"`n"+$Reply))
    $udp.Send($replyBytes,$replyBytes.Length,$packet.RemoteEndPoint)|Out-Null
    for ($attempt=0;$attempt -lt 40;$attempt++) {
        $result = Request ('/api/servers/'+$ServerID+'/rcon/commands/'+$command.id)
        if ($result.completion_recorded) {
            if ($result.state -ne 'response_received') { throw 'Synthetic command did not capture the response.' }
            return $result
        }
        Start-Sleep -Milliseconds 100
    }
    throw 'Synthetic RCON result did not finish.'
}
try {
    $env:HIVEOPS_DATA_DIR=$fixture; $env:HIVEOPS_LISTEN='127.0.0.1:'+$port; $env:HIVEOPS_MONITORING='false'; $env:HIVEOPS_SECURE_COOKIES='false'; $env:HIVEOPS_DATABASE_PROVIDER='sqlite'; $env:HIVEOPS_PUBLIC_WEB='true'
    $env:HIVEOPS_PUBLIC_CHAT='true'; Remove-Item Env:HIVEOPS_MAP_ASSETS_DIR -ErrorAction SilentlyContinue
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_SHADOW')) { Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue }
    $keyFile = Join-Path $fixture 'credentials.key'
    & $binaryPath --generate-credential-key $keyFile
    if ($LASTEXITCODE -ne 0) { throw 'Credential key generation failed.' }
    $env:HIVEOPS_CREDENTIAL_KEY_FILE=$keyFile
    $rconKeys = Join-Path $fixture 'server-keys'
    & $binaryPath --generate-rcon-key $rconKeys
    if ($LASTEXITCODE -ne 0) { throw 'RCON key pair generation failed.' }
    $password | & $binaryPath --setup-admin --username smoke
    if ($LASTEXITCODE -ne 0) { throw 'Owner setup failed.' }
    $previewProcess=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture 'server.log')
    $healthy=$false
    for($attempt=0;$attempt -lt 30;$attempt++) { try {if((Request '/healthz').status -eq 'ok'){$healthy=$true;break}}catch{};Start-Sleep -Milliseconds 200 }
    if(-not $healthy){throw 'Fixture server did not become healthy.'}
    Invoke-RestMethod -Uri ($url+'/api/auth/login') -Method Post -Headers $headers -ContentType application/json -Body (@{username='smoke';password=$password}|ConvertTo-Json) -SessionVariable loginSession -TimeoutSec 5|Out-Null
    $script:rconSmokeSession=$loginSession
    if(-not (Request '/api/rcon').shadow_mode){throw 'Shadow was not the default.'}
    $server=Request '/api/servers' 'POST' @{name='Local RCON fixture';address='127.0.0.1';port=$udp.Client.LocalEndPoint.Port;game='iw4x'}
    Request ('/api/servers/'+$server.id+'/publication') 'PUT' @{published=$true;chat=$true;roster=$true;profiles=$true;join=$true} | Out-Null
    $base='/api/servers/'+$server.id+'/rcon'
    Request $base 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true}|Out-Null
    $blocked=Invoke-WebRequest -Uri ($url+$base+'/commands') -Method Post -Headers $headers -WebSession $loginSession -ContentType application/json -Body '{"action":"map","map":"mp_rust","confirm":true}' -SkipHttpErrorCheck
    if($blocked.StatusCode -ne 409 -or $udp.Available -ne 0){throw 'Default shadow mode did not block map change.'}
    $legacy=Verify-Status $server.id "rcon`nfixture-password status" 'Synthetic status fixture-password'
    if($legacy.response.output.Contains('fixture-password')){throw 'Legacy credential was not redacted.'}
    $private=Get-Content -Raw -LiteralPath (Join-Path $rconKeys 'rcon-private.pem')
    Request $base 'PUT' @{transport='safe';secret=$private;allow_control=$false}|Out-Null
    $safe=Verify-Status $server.id "rconSafe`n" 'Synthetic signed request response'
    $logPath=Join-Path $fixture 'games.log'
    [IO.File]::WriteAllText($logPath,"0:01 J;abc123;0;Example Player`n0:02 say;abc123;0;Example Player;Hello from the local test fixture!`n0:03 sayteam;abc123;0;Example Player;private team message`n0:04 say;abc123;0;Example Player;!private-command`n")
    & $binaryPath --import-log $logPath --server-id $server.id
    if($LASTEXITCODE -ne 0){throw 'Synthetic public profile import failed.'}
    $publicPlayers=@()
    for($attempt=0;$attempt -lt 40;$attempt++){$publicPlayers=Invoke-RestMethod -Uri ($url+'/api/public/players') -TimeoutSec 3;if($publicPlayers.Count -gt 0){break};Start-Sleep -Milliseconds 100}
    if($publicPlayers.Count -ne 1){throw 'Public player projection unavailable.'}
    $publicProfile=Invoke-RestMethod -Uri ($url+'/api/public/players/'+$publicPlayers[0].id) -TimeoutSec 3
    if($publicProfile.name -ne 'Example Player' -or ($publicProfile|ConvertTo-Json).Contains('abc123')){throw 'Public profile projection failed.'}
    $publicServers=Invoke-RestMethod -Uri ($url+'/api/public/servers') -TimeoutSec 3
    if($publicServers.Count -ne 1 -or $publicServers[0].PSObject.Properties.Name -contains 'address'){throw 'Public server projection failed.'}
    $details=Invoke-RestMethod -Uri ($url+'/api/public/servers/'+$server.id) -TimeoutSec 3
    $publicChat=@($details.activity|Where-Object kind -eq 'chat')
    if($publicChat.Count -ne 1 -or ($details|ConvertTo-Json -Depth 8).Contains('private')){throw 'Public chat projection failed.'}
    if($KeepRunning){@{pid=$previewProcess.Id;url=$url;username='smoke';password=$password;fixture=$fixture;server_id=$server.id;game_port=$server.port;player_id=$publicProfile.id}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/rcon-preview-state.json');$retained=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;LegacySingleSend=$true;SignedFraming=$true;PublicUnauthenticated=$true;Fixture=$fixture;URL=$url;KeptRunning=[bool]$KeepRunning}|ConvertTo-Json
}finally{
    $udp.Dispose()
    if(-not $retained -and $previewProcess -and -not $previewProcess.HasExited){Stop-Process -Id $previewProcess.Id;$previewProcess.WaitForExit(5000)|Out-Null}
    foreach($key in $savedEnvironment.Keys){if($null -eq $savedEnvironment[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $savedEnvironment[$key]}}
}
