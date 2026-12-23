#requires -Version 7.0
param([string]$Binary = '')
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$fixture = Join-Path $projectRoot ('bin/smoke-live-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force | Out-Null
$savedEnvironment = @{}
foreach ($key in @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE')) { $savedEnvironment[$key] = [Environment]::GetEnvironmentVariable($key) }
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
$listener.Start()
$port = $listener.LocalEndpoint.Port
$listener.Stop()
$url = 'http://127.0.0.1:' + $port
$headers = @{ 'X-HiveOps-Request' = '1' }
$password = [Guid]::NewGuid().ToString('N')
$script:smokeProcess = $null
$script:session = $null
function Request([string]$Path, [string]$Method = 'GET', $Body = $null) {
    $options = @{ Uri = $url + $Path; Method = $Method; TimeoutSec = 3; Headers = $headers }
    if ($script:session) { $options.WebSession = $script:session }
    if ($null -ne $Body) { $options.ContentType = 'application/json'; $options.Body = $Body | ConvertTo-Json -Depth 8 -Compress }
    Invoke-RestMethod @options
}
function Start-SmokeServer {
    $script:smokeProcess = Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('server-' + [Guid]::NewGuid().ToString('N') + '.log'))
    for ($attempt = 0; $attempt -lt 30; $attempt++) {
        if ($script:smokeProcess.HasExited) { throw 'The smoke server exited during startup.' }
        try { if ((Request '/healthz').status -eq 'ok') { return } } catch { }
        Start-Sleep -Milliseconds 200
    }
    throw 'Smoke server did not become healthy.'
}
function Stop-SmokeServer {
    if ($script:smokeProcess -and -not $script:smokeProcess.HasExited) { Stop-Process -Id $script:smokeProcess.Id; $script:smokeProcess.WaitForExit(5000) | Out-Null }
    $script:smokeProcess = $null
}
function Wait-For([scriptblock]$Condition, [string]$Failure) {
    for ($attempt = 0; $attempt -lt 80; $attempt++) { if (& $Condition) { return }; Start-Sleep -Milliseconds 200 }
    throw $Failure
}
try {
    $env:HIVEOPS_DATA_DIR = $fixture
    $env:HIVEOPS_LISTEN = '127.0.0.1:' + $port
    $env:HIVEOPS_MONITORING = 'false'
    $env:HIVEOPS_SECURE_COOKIES = 'false'
    $env:HIVEOPS_DATABASE_PROVIDER = 'sqlite'
    Remove-Item Env:HIVEOPS_DATABASE_DSN,Env:HIVEOPS_DATABASE_DSN_FILE,Env:HIVEOPS_CONFIG_FILE -ErrorAction SilentlyContinue
    Remove-Item Env:HIVEOPS_LOG_SOURCES_FILE -ErrorAction SilentlyContinue
    $password | & $binaryPath --setup-admin --username smoke
    if ($LASTEXITCODE -ne 0) { throw 'Initial owner setup failed.' }
    Start-SmokeServer
    Invoke-RestMethod -Uri ($url + '/api/auth/login') -Method Post -Headers $headers -ContentType application/json -Body (@{ username='smoke'; password=$password } | ConvertTo-Json) -SessionVariable loginSession -TimeoutSec 5 | Out-Null
    $script:session = $loginSession
    $server = Request '/api/servers' 'POST' @{ name='Isolated live ingestion fixture'; address='127.0.0.1'; port=28960; game='iw4x' }
    Stop-SmokeServer
    $logPath = Join-Path $fixture 'games.log'
    [IO.File]::WriteAllText($logPath, "0:01 J;live-player;0;Live Player`n")
    @{ sources = @(@{server_id=$server.id; path='games.log'}) } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $fixture 'logs.json')
    $env:HIVEOPS_LOG_SOURCES_FILE = Join-Path $fixture 'logs.json'
    Start-SmokeServer
    Wait-For { (Request '/api/overview').processed -ge 1 } 'The first live record was not processed.'
    [IO.File]::AppendAllText($logPath, '0:02 J;partial-player;1;Par')
    Start-Sleep -Milliseconds 1200
    if ((Request '/api/players?q=partial-player').Count -ne 0) { throw 'An incomplete line was processed before its newline.' }
    [IO.File]::AppendAllText($logPath, "tial Player`n")
    Wait-For { (Request '/api/players?q=partial-player').Count -eq 1 } 'The completed partial line was not processed.'
    Move-Item -LiteralPath $logPath -Destination ($logPath + '.1')
    [IO.File]::WriteAllText($logPath, "0:03 J;rotated-player;2;Rotated Player`n")
    Wait-For { (Request '/api/players?q=rotated-player').Count -eq 1 } 'The replacement log was not followed.'
    Wait-For { (Request '/api/overview').pending -eq 0 } 'Durable work did not drain.'
    $before = Request '/api/overview'
    $activity = Request '/api/activity'
    if ($before.processed -ne 4 -or $before.players -ne 3 -or $activity.Count -ne 4) { throw 'Unexpected event/player totals after rotation.' }
    if (@($activity | Where-Object kind -eq 'LogStreamReset').Count -ne 1) { throw 'The stream transition was not recorded exactly once.' }
    if ($activity | Where-Object { $_.payload -match 'raw_base64' }) { throw 'Live activity unnecessarily exposed full source bytes.' }
    Stop-SmokeServer
    Start-SmokeServer
    Start-Sleep -Milliseconds 1200
    $after = Request '/api/overview'
    if ($after.processed -ne $before.processed -or $after.pending -ne 0) { throw 'Restart duplicated durable records.' }
    $source = (Request '/api/log-sources').PSObject.Properties[$server.id].Value
    if ($source.status -ne 'following') { throw 'Log collection did not resume after restart.' }
    [pscustomobject]@{ Result='PASS'; Processed=$after.processed; Players=$after.players; Pending=$after.pending; SourceState=$source.status; Fixture=$fixture } | ConvertTo-Json
} finally {
    Stop-SmokeServer
    foreach ($key in $savedEnvironment.Keys) { if ($null -eq $savedEnvironment[$key]) { Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue } else { Set-Item ('Env:'+$key) $savedEnvironment[$key] } }
}
