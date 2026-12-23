#requires -Version 7.0
param([string]$Binary = '', [switch]$KeepRunning)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath = (Resolve-Path -LiteralPath $Binary).Path
$fixture = Join-Path $projectRoot ('bin/smoke-passwords-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force | Out-Null
$savedEnvironment = @{}
$keys = @('HIVEOPS_DATA_DIR','HIVEOPS_LISTEN','HIVEOPS_MONITORING','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SECURE_COOKIES','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_SHADOW','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')
foreach ($key in $keys) { $savedEnvironment[$key] = [Environment]::GetEnvironmentVariable($key) }
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
$listener.Start(); $port = $listener.LocalEndpoint.Port; $listener.Stop()
$url = 'http://127.0.0.1:' + $port
$headers = @{ 'X-HiveOps-Request' = '1' }
$oldPassword = [Guid]::NewGuid().ToString('N')
$resetPassword = [Guid]::NewGuid().ToString('N')
$newPassword = [Guid]::NewGuid().ToString('N')
$smokeProcess = $null
$keep = $false
function Request([string]$Path, [string]$Method = 'GET', $Body = $null, $Session = $null, [int]$Expected = 200) {
    $options = @{ Uri=$url+$Path; Method=$Method; Headers=$headers; TimeoutSec=10; SkipHttpErrorCheck=$true }
    if ($Session) { $options.WebSession=$Session }
    if ($null -ne $Body) { $options.ContentType='application/json'; $options.Body=$Body | ConvertTo-Json -Compress }
    $response = Invoke-WebRequest @options
    if ($response.StatusCode -ne $Expected) { throw "Unexpected HTTP status for $Path : $($response.StatusCode)" }
    if ($response.Content) { return ($response.Content | ConvertFrom-Json) }
}
function Login([string]$Password) {
    $session = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $user = Request '/api/auth/login' 'POST' @{username='admin'; password=$Password} $session
    if ($user.role -ne 'owner') { throw 'Account role changed.' }
    return $session
}
try {
    $env:HIVEOPS_DATA_DIR=$fixture
    $env:HIVEOPS_LISTEN='127.0.0.1:'+$port
    $env:HIVEOPS_MONITORING='false'
    $env:HIVEOPS_SECURE_COOKIES='false'
    $env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach ($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_SHADOW','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')) { Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue }
    $oldPassword | & $binaryPath --setup-admin --username admin
    if ($LASTEXITCODE -ne 0) { throw 'Initial setup failed.' }
    $smokeProcess=Start-Process -FilePath $binaryPath -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture 'server.log')
    $healthy=$false
    for ($attempt=0; $attempt -lt 40; $attempt++) {
        if ($smokeProcess.HasExited) { throw 'Fixture exited during startup.' }
        try { if ((Request '/healthz').status -eq 'ok') { $healthy=$true; break } } catch {}
        Start-Sleep -Milliseconds 200
    }
    if (-not $healthy) { throw 'Fixture did not start.' }
    $oldSession=Login $oldPassword
    $server=Request '/api/servers' 'POST' @{name='Password fixture';address='127.0.0.1';port=28960;game='iw4x'} $oldSession 201
    $oldPassword | & $binaryPath --reset-password --username missing
    if ($LASTEXITCODE -eq 0) { throw 'Unknown account reset accepted.' }
    Request '/api/auth/me' 'GET' $null $oldSession | Out-Null
    'short' | & $binaryPath --reset-password --username admin
    if ($LASTEXITCODE -eq 0) { throw 'Short password accepted.' }
    $resetPassword | & $binaryPath --reset-password --username admin
    if ($LASTEXITCODE -ne 0) { throw 'Local reset failed.' }
    Request '/api/auth/me' 'GET' $null $oldSession 401 | Out-Null
    Request '/api/auth/login' 'POST' @{username='admin';password=$oldPassword} $null 401 | Out-Null
    $session=Login $resetPassword
    Request '/api/account/password' 'POST' @{current_password='wrong';new_password=$newPassword} $session 403 | Out-Null
    Request '/api/account/password' 'POST' @{current_password=$resetPassword;new_password=$newPassword} $session 204 | Out-Null
    Request '/api/auth/me' 'GET' $null $session 401 | Out-Null
    Request '/api/auth/login' 'POST' @{username='admin';password=$resetPassword} $null 401 | Out-Null
    $session=Login $newPassword
    if (-not (Request '/api/diagnostics' 'GET' $null $session).shadow_mode) { throw 'Default shadow mode changed.' }
    $servers=@(Request '/api/servers' 'GET' $null $session)
    if ($servers.Count -ne 1 -or $servers[0].id -ne $server.id) { throw 'Reset affected server data.' }
    $audit=Request '/api/audit-log' 'GET' $null $session
    if (@($audit | Where-Object action -eq 'auth.password.reset').Count -ne 1 -or @($audit | Where-Object action -eq 'auth.password.change').Count -ne 1) { throw 'Missing password audit records.' }
    if (($audit | Where-Object action -eq 'auth.password.reset').actor_name -ne 'Local console') { throw 'Local reset audit actor is unclear.' }
    foreach ($secret in @($oldPassword,$resetPassword,$newPassword)) {
        if ((Get-Content (Join-Path $fixture 'server.log') -Raw).Contains($secret)) { throw 'Password leaked into logs.' }
        if (($audit | ConvertTo-Json -Depth 8).Contains($secret)) { throw 'Password leaked into audit.' }
    }
    if ($KeepRunning) {
        @{url=$url;username='admin';password=$newPassword;pid=$smokeProcess.Id;fixture=$fixture} | ConvertTo-Json | Set-Content (Join-Path $projectRoot 'bin/password-preview-state.json')
        $keep=$true
    }
    [pscustomobject]@{Result='PASS';ShadowMode=$true;LocalReset=$true;SelfChange=$true;SessionRevocation=$true;Fixture=$fixture} | ConvertTo-Json
} finally {
    if (-not $keep -and $smokeProcess -and -not $smokeProcess.HasExited) { Stop-Process -Id $smokeProcess.Id; $smokeProcess.WaitForExit(5000) | Out-Null }
    foreach ($key in $savedEnvironment.Keys) { if ($null -eq $savedEnvironment[$key]) { Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue } else { Set-Item ('Env:'+$key) $savedEnvironment[$key] } }
}
