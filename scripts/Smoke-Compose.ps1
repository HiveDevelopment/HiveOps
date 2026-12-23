#requires -Version 7.0
param([string]$BaselineImage='hiveops-validation:local')
$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$token=[Guid]::NewGuid().ToString('N')
$project='hiveops-compose-'+$token
$label='io.hiveops.compose-drill'
$fixture=Join-Path $root ('bin/compose-'+$token)
New-Item -ItemType Directory -Path $fixture | Out-Null
$override=Join-Path $fixture 'compose.override.yaml'
$candidate='hiveops-compose-candidate:'+ $token
$container=$null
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
function Compose([string[]]$Arguments,[string]$InputText='') {
    return Docker (@('compose','--project-name',$project,'--file',(Join-Path $root 'compose.yaml'),'--file',$override)+$Arguments) $InputText
}
function WriteOverride([string]$Image) {
    $mount=($fixture.Replace('\','/')+':/fixtures:ro')|ConvertTo-Json -Compress
    $imageText=$Image|ConvertTo-Json -Compress
    @"
services:
  hiveops:
    image: $imageText
    ports: !override
      - "127.0.0.1::8080"
    environment:
      HIVEOPS_CONFIG_FILE: /fixtures/hiveops.json
    volumes:
      - $mount
    labels:
      ${label}: "$token"
    healthcheck:
      interval: 1s
      start_period: 1s
volumes:
  hiveops-data:
    labels:
      ${label}: "$token"
networks:
  default:
    labels:
      ${label}: "$token"
"@ | Set-Content -LiteralPath $override
}
function Endpoint {
    $script:container=Compose @('ps','--quiet','hiveops')
    if($container -notmatch '^[a-f0-9]{64}$'){throw 'Expected exactly one Compose fixture instance.'}
    if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$container)) -ne $token){throw 'Compose fixture ownership mismatch.'}
    $binding=Compose @('port','hiveops','8080')
    if($binding -notmatch '^127\.0\.0\.1:\d+$'){throw 'Compose port is not loopback-only.'}
    $script:url='http://'+$binding
}
function Request([string]$Path,[string]$Method='GET',$Body=$null,[int]$Expected=200){
    $options=@{Uri=$url+$Path;Method=$Method;WebSession=$session;Headers=@{'X-HiveOps-Request'='1'};TimeoutSec=5;SkipHttpErrorCheck=$true}
    if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 6}
    $response=Invoke-WebRequest @options
    if($response.StatusCode -ne $Expected){throw "Compose HTTP $Method $Path failed: $($response.StatusCode)."}
    if($response.Headers['Content-Type'] -like '*application/json*'){return $response.Content|ConvertFrom-Json}
    return $response.Content
}
function Login {
    $script:session=[Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $null=Request '/api/auth/login' 'POST' @{username='compose-owner';password=$password}
}
function AssertState {
    $null=Request '/api/auth/me'
    if(-not (Request '/api/diagnostics').shadow_mode){throw 'Compose shadow mode was disabled.'}
    if(@(Request ('/api/servers/'+$server.id+'/events')).Count -ne 2){throw 'Compose history changed.'}
    if((Docker @('exec',$container,'id','-u')) -eq '0'){throw 'Compose app runs as root.'}
    if((Docker @('inspect','--format','{{.HostConfig.ReadonlyRootfs}}',$container)) -ne 'true'){throw 'Compose root filesystem is writable.'}
}
$source=Join-Path $fixture 'games.log'
[IO.File]::WriteAllText($source,"0:01 J;abc123;0;Compose Fixture`n0:02 say;abc123;0;Compose Fixture;upgrade preserves history`n")
[IO.File]::WriteAllText((Join-Path $fixture 'hiveops.json'),'{"monitoring":false,"shadow":false}')
$sourceHash=(Get-FileHash -LiteralPath $source).Hash
$password=[Guid]::NewGuid().ToString('N')
$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new()
try {
    WriteOverride $BaselineImage
    $null=Compose @('config','--quiet')
    $baselineID=Docker @('image','inspect','--format','{{.Id}}',$BaselineImage)
    # Install the owner first: no HTTP instance or concurrent migrations exist yet.
    $null=Compose @('run','--rm','--no-deps','--pull','never','-T','hiveops','--setup-admin','--username','compose-owner') ($password+"`n")
    $null=Compose @('up','--detach','--no-build','--pull','never','--wait','--wait-timeout','60')
    Endpoint
    Login
    if(-not (Request '/api/diagnostics').shadow_mode){throw 'Compose did not override shadow=false in fixture JSON.'}
    $html=Request '/'
    if($html -notmatch '/assets/[^" ]+\.js'){throw 'Compose frontend missing.'}
    $null=Request $Matches[0]
    $server=Request '/api/servers' 'POST' @{name='Compose Fixture';address='127.0.0.1';port=9;game='iw4x'} 201
    $null=Compose @('exec','-T','hiveops','hiveops','--import-log','/fixtures/games.log','--server-id',$server.id)
    AssertState
    $installedContainer=$container
    $null=Compose @('stop','--timeout','10','hiveops')
    if((Docker @('inspect','--format','{{.State.ExitCode}}',$container)) -ne '0'){throw 'Pre-upgrade shutdown failed.'}
    $null=Compose @('run','--rm','--no-deps','--pull','never','-T','hiveops','--backup-sqlite','/data/pre-upgrade')
    $null=Compose @('run','--rm','--no-deps','--pull','never','-T','hiveops','--verify-backup','/data/pre-upgrade')
    # A genuinely rebuilt, distinct image; this is a current-schema replacement,
    # not an invented historical release or a claim about every schema upgrade.
    $null=Docker @('build','--label',"$label=$token",'--tag',$candidate,$root)
    $candidateID=Docker @('image','inspect','--format','{{.Id}}',$candidate)
    if($candidateID -eq $baselineID){throw 'Candidate image was not distinct.'}
    WriteOverride $candidate
    $null=Compose @('up','--detach','--no-build','--pull','never','--wait','--wait-timeout','60')
    Endpoint
    if($container -eq $installedContainer){throw 'Compose did not replace the installed container.'}
    if((Docker @('inspect','--format','{{.Image}}',$container)) -ne $candidateID){throw 'Candidate image not running.'}
    AssertState
    Login
    $null=Compose @('exec','-T','hiveops','hiveops','--import-log','/fixtures/games.log','--server-id',$server.id)
    AssertState
    $null=Compose @('exec','-T','hiveops','hiveops','--verify-backup','/data/pre-upgrade')
    $null=Compose @('stop','--timeout','10','hiveops')
    if((Docker @('inspect','--format','{{.State.ExitCode}}',$container)) -ne '0'){throw 'Candidate shutdown failed.'}
    # Roll back only between these same-schema images; never downgrade a migrated DB.
    WriteOverride $BaselineImage
    $null=Compose @('up','--detach','--no-build','--pull','never','--wait','--wait-timeout','60')
    Endpoint
    AssertState
    if((Docker @('inspect','--format','{{.Image}}',$container)) -ne $baselineID){throw 'Baseline rollback image not running.'}
    # A normal down/up must preserve the volume (no --volumes during upgrades).
    $null=Compose @('down','--timeout','10')
    $container=$null
    $null=Compose @('up','--detach','--no-build','--pull','never','--wait','--wait-timeout','60')
    Endpoint
    AssertState
    $null=Compose @('exec','-T','hiveops','hiveops','--verify-backup','/data/pre-upgrade')
    if((Get-FileHash -LiteralPath $source).Hash -ne $sourceHash){throw 'Compose source log changed.'}
    [pscustomobject]@{Result='PASS';BaselineImage=$baselineID;CandidateImage=$candidateID;FreshInstall=$true;ComposeShadowOverride=$true;BackupVerified=$true;ImageReplacement=$true;PersistedLoginAndHistory=$true;CheckpointResume=$true;SameSchemaRollback=$true;DownUpPersistence=$true}|ConvertTo-Json
} finally {
    # Never use down --volumes on a caller-selected project. This project name is
    # generated here; additionally verify custom labels on every owned resource.
    $ids=Docker @('ps','--all','--quiet','--filter',"label=com.docker.compose.project=$project")
    foreach($id in ($ids -split '\s+' | Where-Object {$_})){
        if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$id)) -ne $token){throw 'Refusing cleanup of an unowned Compose container.'}
    }
    foreach($kind in @('volume','network')){
        $names=Docker @($kind,'ls','--quiet','--filter',"label=com.docker.compose.project=$project")
        foreach($name in ($names -split '\s+' | Where-Object {$_})){
            if((Docker @($kind,'inspect','--format',('{{index .Labels "'+$label+'"}}'),$name)) -ne $token){throw 'Refusing cleanup of an unowned Compose resource.'}
        }
    }
    $null=Compose @('down','--volumes','--remove-orphans','--timeout','10')
    $exists=Docker @('image','ls','--quiet',$candidate)
    if($exists){
        if((Docker @('image','inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$candidate)) -eq $token){$null=Docker @('image','rm',$candidate)}
    }
}
