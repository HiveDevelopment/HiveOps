#requires -Version 7.0
param([string]$Binary='')
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary=Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$fixture=Join-Path $projectRoot ('bin/smoke-config-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture -Force | Out-Null
$savedEnvironment=@{}
Get-ChildItem Env: | Where-Object Name -Like 'HIVEOPS_*' | ForEach-Object { $savedEnvironment[$_.Name]=$_.Value;Remove-Item ('Env:'+$_.Name) }
$native=$null
try {
    $configPath=Join-Path $fixture 'hive ops.json'
    $keyPath=Join-Path $fixture 'credential.key'
    & $binaryPath --generate-credential-key $keyPath
    if ($LASTEXITCODE -ne 0) { throw 'Fixture key generation failed.' }
    @{listen='127.0.0.1:0';data_dir='private-data';monitoring=$false;credential_key_file='credential.key';public_web=$false}|ConvertTo-Json|Set-Content -LiteralPath $configPath
    $checkLog=Join-Path $fixture 'check.log'
    & $binaryPath --config $configPath --check-config *> $checkLog
    if ($LASTEXITCODE -ne 0 -or (Test-Path -LiteralPath (Join-Path $fixture 'private-data'))) { throw 'Configuration check failed or opened the database.' }
    $dsnPath=Join-Path $fixture 'fixture.dsn'
    $testSecret='synthetic-config-secret-never-log'
    [IO.File]::WriteAllText($dsnPath,'user:'+ $testSecret+'@tcp(127.0.0.1:1)/unused')
    $externalConfig=Join-Path $fixture 'external.json'
    @{database_provider='mysql';database_dsn_file='fixture.dsn'}|ConvertTo-Json|Set-Content -LiteralPath $externalConfig
    & $binaryPath --config $externalConfig --check-config *> $checkLog
    if ($LASTEXITCODE -ne 0) { throw 'Offline DSN-file validation failed.' }
    $invalidConfig=Join-Path $fixture 'invalid.json'
    [IO.File]::WriteAllText($invalidConfig,'{"database_dsn":"'+$testSecret+'"}')
    & $binaryPath --config $invalidConfig --check-config *> $checkLog
    if ($LASTEXITCODE -eq 0 -or (Get-Content -LiteralPath $checkLog -Raw).Contains($testSecret)) { throw 'Invalid inline secret accepted or reflected.' }
    $env:HIVEOPS_CONFIG_FILE=$invalidConfig
    & $binaryPath --config $configPath --check-config *> $checkLog
    if ($LASTEXITCODE -ne 0) { throw 'Explicit configuration did not override environment file selection.' }
    $env:HIVEOPS_CONFIG_FILE=$configPath
    & $binaryPath --check-config --setup-admin *> $checkLog
    if ($LASTEXITCODE -eq 0) { throw 'Conflicting command modes accepted.' }
    $unexpectedKey=Join-Path $fixture 'must-not-exist.key'
    & $binaryPath --config $configPath --generate-credential-key $unexpectedKey *> $checkLog
    if ($LASTEXITCODE -eq 0 -or (Test-Path -LiteralPath $unexpectedKey)) { throw 'Configuration was silently ignored by standalone key mode.' }
    $password=[Guid]::NewGuid().ToString('N')
    $password | & $binaryPath --config $configPath --setup-admin --username smoke
    if ($LASTEXITCODE -ne 0) { throw 'Setup with application configuration failed.' }
    $listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
    $env:HIVEOPS_LISTEN='127.0.0.1:'+$port
    $url='http://127.0.0.1:'+$port
    # Environment-selected configuration, started from an unrelated directory.
    $native=Start-Process -FilePath $binaryPath -WorkingDirectory $env:TEMP -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture 'server.log')
    $ready=$false
    for ($attempt=0;$attempt -lt 50;$attempt++) {
        try { Invoke-RestMethod -Uri ($url+'/healthz') -TimeoutSec 2|Out-Null;$ready=$true;break } catch { if ($native.HasExited) { throw 'Configuration fixture exited.' };Start-Sleep -Milliseconds 100 }
    }
    if (-not $ready) { throw 'Configuration fixture did not start.' }
    $headers=@{'X-HiveOps-Request'='1'}
    Invoke-RestMethod -Uri ($url+'/api/auth/login') -Method Post -Headers $headers -ContentType application/json -Body (@{username='smoke';password=$password}|ConvertTo-Json) -SessionVariable session -TimeoutSec 5|Out-Null
    $diagnostics=Invoke-RestMethod -Uri ($url+'/api/diagnostics') -WebSession $session -TimeoutSec 5
    $caps=Invoke-RestMethod -Uri ($url+'/api/rcon') -WebSession $session -TimeoutSec 5
    $public=Invoke-RestMethod -Uri ($url+'/api/public') -TimeoutSec 5
    if (-not $diagnostics.shadow_mode -or $diagnostics.game_monitoring -or -not $caps.key_available -or $public.enabled) { throw 'Effective settings did not match the configuration and safe defaults.' }
    if (-not (Test-Path -LiteralPath (Join-Path $fixture 'private-data/hiveops.db'))) { throw 'Config-relative database path was lost.' }
    $log=Get-Content -LiteralPath (Join-Path $fixture 'server.log') -Raw
    if ($log.Contains($testSecret) -or $log.Contains($password)) { throw 'Credentials appeared in application logs.' }
    [pscustomobject]@{Result='PASS';OfflineValidationNoDatabase=$true;ExplicitAndEnvironmentSelection=$true;RelativePaths=$true;SecretReferences=$true;ShadowDefault=$true;Fixture=$fixture}|ConvertTo-Json
} finally {
    if ($native -and -not $native.HasExited) { Stop-Process -Id $native.Id;$native.WaitForExit(5000)|Out-Null }
    Get-ChildItem Env: | Where-Object Name -Like 'HIVEOPS_*' | ForEach-Object { Remove-Item ('Env:'+$_.Name) }
    foreach ($key in $savedEnvironment.Keys) { Set-Item ('Env:'+$key) $savedEnvironment[$key] }
}
