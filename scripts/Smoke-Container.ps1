#requires -Version 7.0
param(
    [string]$Image='hiveops-validation:local',
    [ValidateRange(1,60)][int]$RequestTimeoutSeconds=5
)
$ErrorActionPreference='Stop'
$token=[Guid]::NewGuid().ToString('N')
$label='io.hiveops.container-drill'
$volume='hiveops-container-'+$token
$network=$volume
$container=$null
$fixture=Join-Path (Split-Path -Parent $PSScriptRoot) ('bin/container-'+$token)
New-Item -ItemType Directory -Path $fixture | Out-Null
$source=Join-Path $fixture 'games.log'
[IO.File]::WriteAllText($source,"0:01 J;abc123;0;Container Fixture`n0:02 say;abc123;0;Container Fixture;container persistence test`n")
[IO.File]::WriteAllText((Join-Path $fixture 'hiveops.json'),'{"monitoring":false}')
$original=(Get-FileHash -LiteralPath $source).Hash
function Docker([string[]]$Arguments,[string]$InputText='') {
    $start=[Diagnostics.ProcessStartInfo]::new('docker')
    $start.UseShellExecute=$false
    $start.CreateNoWindow=$true
    $start.RedirectStandardInput=$true
    $start.RedirectStandardOutput=$true
    $start.RedirectStandardError=$true
    foreach($argument in $Arguments){$start.ArgumentList.Add($argument)}
    $process=[Diagnostics.Process]::Start($start)
    $stdout=$process.StandardOutput.ReadToEndAsync()
    $stderr=$process.StandardError.ReadToEndAsync()
    $process.StandardInput.Write($InputText)
    $process.StandardInput.Close()
    if(-not $process.WaitForExit(120000)){$process.Kill($true);throw 'Docker fixture operation timed out.'}
    $output=$stdout.GetAwaiter().GetResult()
    $null=$stderr.GetAwaiter().GetResult()
    if($process.ExitCode -ne 0){throw ('Docker fixture operation failed: '+$Arguments[0]+' '+($Arguments | Select-Object -Last 2) -join ' ')}
    $process.Dispose()
    return $output.Trim()
}
function Request([string]$Path,[string]$Method='GET',$Body=$null,[int]$Expected=200){
    $options=@{Uri=$url+$Path;Method=$Method;WebSession=$session;Headers=@{'X-HiveOps-Request'='1'};TimeoutSec=$RequestTimeoutSeconds;SkipHttpErrorCheck=$true}
    if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 6}
    $response=Invoke-WebRequest @options
    if($response.StatusCode -ne $Expected){throw "Container HTTP $Method $Path failed: $($response.StatusCode)."}
    if($response.Headers['Content-Type'] -like '*application/json*') {return $response.Content|ConvertFrom-Json}
    return $response.Content
}
function Healthy {
    for($attempt=0;$attempt -lt 45;$attempt++){
        $health=Docker @('inspect','--format','{{.State.Health.Status}}',$container)
        if($health -eq 'healthy'){return}
        if($health -eq 'unhealthy'){throw 'Container health check failed.'}
        Start-Sleep -Seconds 1
    }
    throw 'Container readiness timed out.'
}
try {
    $null=Docker @('volume','create','--label',"$label=$token",$volume)
    $null=Docker @('network','create','--label',"$label=$token",$network)
    $password=[Guid]::NewGuid().ToString('N')
    $null=Docker @('run','--interactive','--rm','--network','none','--label',"$label=$token",'--mount',"type=volume,source=$volume,target=/data",$Image,'--setup-admin','--username','container-owner') ($password+"`n")
    $runtime=@('run','--detach','--pull=never','--label',"$label=$token",'--network',$network,'--publish','127.0.0.1::8080','--memory=256m','--cpus=1','--pids-limit=64','--read-only','--cap-drop=ALL','--security-opt','no-new-privileges:true','--health-interval=1s','--health-start-period=1s','--mount',"type=volume,source=$volume,target=/data",'--mount',"type=bind,source=$fixture,target=/logs,readonly",'--env','HIVEOPS_CONFIG_FILE=/logs/hiveops.json',$Image)
    $container=Docker $runtime
    if($container -notmatch '^[a-f0-9]{64}$'){throw 'Invalid fixture container identity.'}
    $binding=Docker @('port',$container,'8080/tcp')
    if($binding -notmatch '^127\.0\.0\.1:\d+$'){throw 'Fixture port must be loopback only.'}
    $url='http://'+$binding
    Healthy
    if((Docker @('exec',$container,'id','-u')) -eq '0'){throw 'Image unexpectedly runs as root.'}
    # SQLite and the IW4MAdmin import need temporary files although the system is read-only.
    $null=Docker @('exec',$container,'sh','-c','file=$(mktemp) && rm "$file"')
    $session=[Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $null=Request '/api/auth/login' 'POST' @{username='container-owner';password=$password}
    $diagnostics=Request '/api/diagnostics'
    if(-not $diagnostics.shadow_mode){throw 'Image default shadow mode is disabled.'}
    $html=Request '/'
    if($html -notmatch '/assets/[^" ]+\.js'){throw 'Embedded frontend entry missing.'}
    $asset=$Matches[0]
    $null=Request $asset
    $server=Request '/api/servers' 'POST' @{name='Container Fixture';address='127.0.0.1';port=9;game='iw4x'} 201
    $null=Docker @('exec',$container,'hiveops','--import-log','/logs/games.log','--server-id',$server.id)
    $events=Request ('/api/servers/'+$server.id+'/events')
    if(@($events).Count -ne 2){throw 'Imported container event count differs.'}
    $null=Docker @('exec',$container,'hiveops','--backup-sqlite','/data/container-backup')
    $null=Docker @('exec',$container,'hiveops','--verify-backup','/data/container-backup')
    $null=Docker @('stop','--time','10',$container)
    if((Docker @('inspect','--format','{{.State.ExitCode}}',$container)) -ne '0'){throw 'Container did not shut down cleanly.'}
    $null=Docker @('start',$container)
    Healthy
    $binding=Docker @('port',$container,'8080/tcp')
    if($binding -notmatch '^127\.0\.0\.1:\d+$'){throw 'Restarted fixture port must be loopback only.'}
    $url='http://'+$binding
    $null=Request '/api/auth/me'
    if(@(Request ('/api/servers/'+$server.id+'/events')).Count -ne 2){throw 'History did not persist across restart.'}
    $null=Docker @('exec',$container,'hiveops','--import-log','/logs/games.log','--server-id',$server.id)
    if(@(Request ('/api/servers/'+$server.id+'/events')).Count -ne 2){throw 'Restart import duplicated source history.'}
    if((Get-FileHash -LiteralPath $source).Hash -ne $original){throw 'Read-only source changed.'}
    $null=Docker @('exec',$container,'sh','-c','if printf forbidden >> /logs/games.log 2>/dev/null; then exit 1; fi')
    if((Get-FileHash -LiteralPath $source).Hash -ne $original){throw 'Write rejection altered the source fixture.'}
    $imageID=Docker @('inspect','--format','{{.Image}}',$container)
    $null=Docker @('stop','--time','10',$container)
    if((Docker @('inspect','--format','{{.State.ExitCode}}',$container)) -ne '0'){throw 'Final shutdown failed.'}
    if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$container)) -ne $token){throw 'Fixture ownership changed.'}
    $null=Docker @('rm',$container)
    $container=$null
    $container=Docker $runtime
    Healthy
    $binding=Docker @('port',$container,'8080/tcp')
    if($binding -notmatch '^127\.0\.0\.1:\d+$'){throw 'Recreated fixture port must be loopback only.'}
    $url='http://'+$binding
    $null=Request '/api/auth/me'
    if(@(Request ('/api/servers/'+$server.id+'/events')).Count -ne 2){throw 'Named volume did not survive container recreation.'}
    $null=Docker @('stop','--time','10',$container)
    if((Docker @('inspect','--format','{{.State.ExitCode}}',$container)) -ne '0'){throw 'Recreated container shutdown failed.'}
    [pscustomobject]@{Result='PASS';Image=$imageID;ShadowDefault=$true;NonRoot=$true;ReadOnlyRoot=$true;ReadOnlyLogs=$true;ReadOnlyConfiguration=$true;PersistentLoginAndHistory=$true;ContainerRecreation=$true;CheckpointResume=$true;SQLiteBackup=$true;GracefulShutdown=$true}|ConvertTo-Json
} finally {
    # Inspect exact identities/ownership before removing only this invocation's resources.
    if($container -match '^[a-f0-9]{64}$'){
        if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$container)) -eq $token){$null=Docker @('rm','--force','--volumes',$container)}
    }
    if((Docker @('network','inspect','--format',('{{index .Labels "'+$label+'"}}'),$network)) -eq $token){$null=Docker @('network','rm',$network)}
    if((Docker @('volume','inspect','--format',('{{index .Labels "'+$label+'"}}'),$volume)) -eq $token){$null=Docker @('volume','rm',$volume)}
}
