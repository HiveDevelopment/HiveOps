#requires -Version 7.0
param([string]$Binary='')
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary=Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$saved=@{};Get-ChildItem Env:|Where-Object Name -Like 'HIVEOPS_*'|ForEach-Object{$saved[$_.Name]=$_.Value;Remove-Item ('Env:'+$_.Name)}
$state=$null;$restoredProcess=$null;$udp=$null
try {
    & (Join-Path $PSScriptRoot 'Smoke-Pagination.ps1') -Binary $binaryPath -KeepRunning | Out-Null
    $state=Get-Content (Join-Path $projectRoot 'bin/rcon-preview-state.json') -Raw|ConvertFrom-Json
    $url=$state.url;$headers=@{'X-HiveOps-Request'='1'}
    function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200) {
        $options=@{Uri=$url+$Path;Method=$Method;Headers=$headers;TimeoutSec=5;SkipHttpErrorCheck=$true}
        if($Session){$options.WebSession=$Session}
        if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
        $response=Invoke-WebRequest @options
        if($response.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($response.StatusCode)."}
        if($response.Content){$response.Content|ConvertFrom-Json}
    }
    function Login(){ $session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$state.username;password=$state.password} $session|Out-Null;return $session }
    function Ready(){for($attempt=0;$attempt -lt 50;$attempt++){try{Request '/healthz'|Out-Null;return}catch{if($restoredProcess.HasExited){throw 'Restored fixture exited.'};Start-Sleep -Milliseconds 100}};throw 'Restored fixture did not become healthy.'}
    $owner=Login
    $staff=Request '/api/staff' 'POST' @{username='backup-viewer';password=[Guid]::NewGuid().ToString('N');role='viewer'} $owner 201
    Request ('/api/staff/'+$staff.id+'/servers') 'PUT' @{servers=@(@{server_id=$state.server_id})} $owner 204|Out-Null
    $rconPath='/api/servers/'+$state.server_id+'/rcon'
    $fixtureSecret='fixture-backup-password'
    Request $rconPath 'PUT' @{transport='legacy';secret=$fixtureSecret;accept_legacy=$true;allow_control=$false;roster_polling=$false} $owner|Out-Null
    $historyPath='/api/servers/'+$state.server_id+'/events'
    $historyBefore=Request $historyPath 'GET' $null $owner|ConvertTo-Json -Depth 12 -Compress
    $backupConfig=Join-Path $state.fixture 'backup-source.json'
    @{data_dir=$state.fixture;monitoring=$false;credential_key_file=(Join-Path $state.fixture 'credentials.key')}|ConvertTo-Json|Set-Content -LiteralPath $backupConfig
    $bundle=Join-Path $state.fixture 'verified bundle'
    & $binaryPath --config $backupConfig --backup-sqlite $bundle
    if($LASTEXITCODE -ne 0){throw 'Live WAL backup failed.'}
    & $binaryPath --verify-backup $bundle
    if($LASTEXITCODE -ne 0){throw 'Backup verification failed.'}
    $manifest=Get-Content (Join-Path $bundle 'manifest.json') -Raw|ConvertFrom-Json
    if($manifest.rows.events -ne 5 -or $manifest.rows.users -ne 2 -or $manifest.rows.server_access -ne 1 -or $manifest.rows.rcon_settings -ne 1){throw 'Backup manifest missed fixture records.'}
    if(-not (Get-Acl -LiteralPath $bundle).AreAccessRulesProtected -or -not (Get-Acl -LiteralPath (Join-Path $bundle 'hiveops.db')).AreAccessRulesProtected){throw 'Windows backup ACLs are not protected.'}
    if(@(Get-ChildItem -LiteralPath $bundle).Count -ne 2){throw 'Backup unexpectedly included keys or configuration.'}
    $restored=Join-Path $state.fixture 'restored-data'
    & $binaryPath --restore-sqlite $bundle --restore-dir $restored
    if($LASTEXITCODE -ne 0){throw 'Restore failed.'}
    $report=Get-Content (Join-Path $restored 'restore-report.json') -Raw|ConvertFrom-Json
    if($report.sessions_revoked -lt 1){throw 'Restored sessions were not revoked.'}
    $failureLog=Join-Path $state.fixture 'expected-failure.log'
    & $binaryPath --restore-sqlite $bundle --restore-dir $state.fixture *> $failureLog
    if($LASTEXITCODE -eq 0){throw 'Restore accepted an existing installation.'}
    & $binaryPath --config $backupConfig --backup-sqlite $bundle *> $failureLog
    if($LASTEXITCODE -eq 0){throw 'Backup overwrote a completed bundle.'}
    # The original fixture remains running and authenticated throughout.
    Request '/api/auth/me' 'GET' $null $owner|Out-Null
    $sourceHistory=Request $historyPath 'GET' $null $owner|ConvertTo-Json -Depth 12 -Compress
    if($sourceHistory -ne $historyBefore){throw 'Backup/restore changed the source history.'}
    $listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
    $env:HIVEOPS_CONFIG_FILE=Join-Path $restored 'hiveops-restore.json';$env:HIVEOPS_LISTEN='127.0.0.1:'+$port
    $url='http://127.0.0.1:'+$port
    $restoreLog=Join-Path $state.fixture 'restored-server.log'
    $restoredProcess=Start-Process -FilePath $binaryPath -WorkingDirectory $env:TEMP -WindowStyle Hidden -PassThru -RedirectStandardError $restoreLog
    Ready
    Request '/api/auth/me' 'GET' $null $owner 401|Out-Null
    $restoredOwner=Login
    $health=Request '/api/diagnostics' 'GET' $null $restoredOwner
    $public=Request '/api/public'
    if(-not $health.shadow_mode -or $health.game_monitoring -or $health.live_log_sources -ne 0 -or $public.enabled){throw 'Restore rehearsal enabled external collection or public data.'}
    $historyAfter=Request $historyPath 'GET' $null $restoredOwner|ConvertTo-Json -Depth 12 -Compress
    if($historyAfter -ne $historyBefore){throw 'Restored raw records differ.'}
    $grants=Request ('/api/staff/'+$staff.id+'/servers') 'GET' $null $restoredOwner
    if($grants.servers.Count -ne 1 -or $grants.servers[0].server_id -ne $state.server_id){throw 'Staff server grants changed.'}
    $policy=Request ('/api/servers/'+$state.server_id+'/publication') 'GET' $null $restoredOwner
    if(-not $policy.published){throw 'Publication policy was lost.'}
    $players=@(Request '/api/players' 'GET' $null $restoredOwner)
    if($players.Count -ne 2){throw 'Scoped player observations were lost.'}
    $meta=Request $rconPath 'GET' $null $restoredOwner
    if(-not $meta.configured -or $meta.key_available){throw 'Encrypted credential or separate-key behavior changed.'}
    # Restore the original fixture key explicitly, never copy it into the bundle.
    Stop-Process -Id $restoredProcess.Id;$restoredProcess.WaitForExit(5000)|Out-Null
    $env:HIVEOPS_CREDENTIAL_KEY_FILE=Join-Path $state.fixture 'credentials.key'
    $restoredProcess=Start-Process -FilePath $binaryPath -WorkingDirectory $env:TEMP -WindowStyle Hidden -PassThru -RedirectStandardError $restoreLog
    Ready;$restoredOwner=Login
    $udp=[Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Loopback,$state.game_port))
    $received=$udp.ReceiveAsync()
    $command=Request ($rconPath+'/commands') 'POST' @{action='status'} $restoredOwner 202
    if(-not $received.Wait(5000)){throw 'Restored credential could not dispatch to the fixture peer.'}
    $packet=$received.Result;$wire=[Text.Encoding]::ASCII.GetString($packet.Buffer)
    if(-not $wire.Contains($fixtureSecret+' status')){throw 'Restored credential decryption did not match.'}
    $reply=[byte[]](255,255,255,255)+[Text.Encoding]::UTF8.GetBytes("print`nRestored fixture status")
    $udp.Send($reply,$reply.Length,$packet.RemoteEndPoint)|Out-Null
    $result=$null
    for($attempt=0;$attempt -lt 40;$attempt++){$result=Request ($rconPath+'/commands/'+$command.id) 'GET' $null $restoredOwner;if($result.response){break};Start-Sleep -Milliseconds 100}
    if($result.response.output -ne 'Restored fixture status'){throw 'Restored RCON response was not captured.'}
    Request ($rconPath+'/commands') 'POST' @{action='map';map='mp_rust';confirm=$true} $restoredOwner 409|Out-Null
    # Same immutable snapshot/path resumes from its restored checkpoint.
    & $binaryPath --import-log (Join-Path $state.fixture 'games.log') --server-id $state.server_id
    if($LASTEXITCODE -ne 0){throw 'Restored checkpoint could not be resumed.'}
    $historyFinal=Request $historyPath 'GET' $null $restoredOwner|ConvertTo-Json -Depth 12 -Compress
    if($historyFinal -ne $historyBefore){throw 'Checkpoint replay duplicated original records.'}
    & $binaryPath --verify-backup $bundle
    if($LASTEXITCODE -ne 0){throw 'Rehearsal changed the original backup.'}
    if((Get-Content -LiteralPath $restoreLog -Raw).Contains($fixtureSecret)){throw 'Restored credential appeared in logs.'}
    [pscustomobject]@{Result='PASS';LiveWALSnapshot=$true;AccountsGrantsHistory=$true;SessionsRevoked=$true;EncryptedCredentialRecovered=$true;CheckpointResumeNoDuplicates=$true;NoOverwrite=$true;ShadowDefault=$true;Fixture=$state.fixture}|ConvertTo-Json
} finally {
    if($udp){$udp.Dispose()}
    if($restoredProcess -and -not $restoredProcess.HasExited){Stop-Process -Id $restoredProcess.Id;$restoredProcess.WaitForExit(5000)|Out-Null}
    if($state){$sourceProcess=Get-Process -Id $state.pid -ErrorAction SilentlyContinue;if($sourceProcess -and $sourceProcess.Path -eq $binaryPath){Stop-Process -Id $state.pid;$sourceProcess.WaitForExit(5000)|Out-Null}}
    Get-ChildItem Env:|Where-Object Name -Like 'HIVEOPS_*'|ForEach-Object{Remove-Item ('Env:'+$_.Name)}
    foreach($key in $saved.Keys){Set-Item ('Env:'+$key) $saved[$key]}
}
