#requires -Version 7.0
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$state=$null;$keep=$false;$saved=@{}
foreach($key in @('HIVEOPS_DATA_DIR','HIVEOPS_DATABASE_PROVIDER','HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){$saved[$key]=[Environment]::GetEnvironmentVariable($key)}
try{
    & (Join-Path $PSScriptRoot 'Smoke-ServerAccess.ps1') -Binary $binaryPath -KeepRunning
    $state=Get-Content -LiteralPath (Join-Path $projectRoot 'bin/access-preview-state.json') -Raw|ConvertFrom-Json
    $url=$state.url;$headers=@{'X-HiveOps-Request'='1'}
    function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200){
        $options=@{Uri=$url+$Path;Method=$Method;Headers=$headers;TimeoutSec=10;SkipHttpErrorCheck=$true}
        if($Session){$options.WebSession=$Session};if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
        $r=Invoke-WebRequest @options
        if($r.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($r.StatusCode), wanted $Expected"}
        if($r.Content){return ($r.Content|ConvertFrom-Json)}
    }
    function Login([string]$Username,[string]$Password){$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$Username;password=$Password} $session|Out-Null;return $session}
    function Wait-For([scriptblock]$Condition,[string]$Failure){for($attempt=0;$attempt -lt 80;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 200};throw $Failure}
    $owner=Login $state.username $state.password
    $viewer=Login $state.viewer_username $state.viewer_password
    $env:HIVEOPS_DATA_DIR=$state.fixture;$env:HIVEOPS_DATABASE_PROVIDER='sqlite'
    foreach($key in @('HIVEOPS_DATABASE_DSN','HIVEOPS_DATABASE_DSN_FILE','HIVEOPS_CONFIG_FILE','HIVEOPS_LOG_SOURCES_FILE','HIVEOPS_CREDENTIAL_KEY','HIVEOPS_CREDENTIAL_KEY_FILE')){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}
    $sourceA=Join-Path $state.fixture 'profile-a.snapshot'
    $sourceB=Join-Path $state.fixture 'profile-b.snapshot'
    [IO.File]::WriteAllText($sourceA,"0:01 J;shared-profile;0;Visible First`n0:02 say;shared-profile;0;Visible Current;fixture chat`n")
    [IO.File]::WriteAllText($sourceB,"0:01 J;shared-profile;0;Hidden Alias`n0:02 say;shared-profile;0;Hidden Newest;fixture chat`n0:03 J;hidden-exclusive;1;Visible Current`n")
    $beforeA=(Get-FileHash -LiteralPath $sourceA).Hash;$beforeB=(Get-FileHash -LiteralPath $sourceB).Hash
    & $binaryPath --import-log $sourceA --server-id $state.server_id
    if($LASTEXITCODE -ne 0){throw 'Server A fixture import failed'}
    & $binaryPath --import-log $sourceB --server-id $state.other_server_id
    if($LASTEXITCODE -ne 0){throw 'Server B fixture import failed'}
    Wait-For { @(Request '/api/players?q=hidden-exclusive' 'GET' $null $owner).Count -eq 1 } 'Player attribution did not finish'
    $players=@(Request '/api/players?q=shared-profile' 'GET' $null $viewer)
    if($players.Count -ne 1 -or $players[0].name -ne 'Visible Current' -or $players[0].observations -ne 2 -or $players[0].server_count -ne 1){throw 'Viewer received cross-server name/counts'}
    $id=$players[0].id
    if(@(Request '/api/players?q=Visible%20First' 'GET' $null $viewer).Count -ne 1){throw 'Visible alias not searchable'}
    if(@(Request '/api/players?q=Hidden' 'GET' $null $viewer).Count -ne 0){throw 'Hidden aliases were searchable'}
    $profile=Request ('/api/players/'+$id) 'GET' $null $viewer
    if(@($profile.aliases).Count -ne 2 -or @($profile.servers).Count -ne 1 -or ($profile|ConvertTo-Json -Depth 8).Contains('Hidden')){throw 'Hidden profile metadata exposed'}
    $ownerProfile=Request ('/api/players/'+$id) 'GET' $null $owner
    if($ownerProfile.player.observations -ne 4 -or @($ownerProfile.servers).Count -ne 2){throw 'Owner profile union incorrect'}
    $serverProfile=Request ('/api/players/'+$id+'?server_id='+$state.server_id) 'GET' $null $owner
    if($serverProfile.player.name -ne 'Visible Current' -or $serverProfile.player.observations -ne 2){throw 'Owner server filter mixed names'}
    Request ('/api/players/'+$id+'?server_id='+$state.other_server_id) 'GET' $null $viewer 403|Out-Null
    $hidden=@(Request '/api/players?q=hidden-exclusive' 'GET' $null $owner)
    Request ('/api/players/'+$hidden[0].id) 'GET' $null $viewer 404|Out-Null
    $before=@(Request '/api/players?q=shared-profile' 'GET' $null $owner)[0].observations
    & $binaryPath --import-log $sourceA --server-id $state.server_id
    if($LASTEXITCODE -ne 0){throw 'Replay fixture import failed'}
    Start-Sleep -Milliseconds 400
    if(@(Request '/api/players?q=shared-profile' 'GET' $null $owner)[0].observations -ne $before){throw 'Replayed source doubled observations'}
    if((Get-FileHash -LiteralPath $sourceA).Hash -ne $beforeA -or (Get-FileHash -LiteralPath $sourceB).Hash -ne $beforeB){throw 'Snapshot bytes changed'}
    if(-not (Request '/api/diagnostics' 'GET' $null $viewer).shadow_mode){throw 'Default shadow changed'}
    if($KeepRunning){$state|Add-Member -NotePropertyName profile_id -NotePropertyValue $id;$state|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/player-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;ScopedNamesAndAliases=$true;Profiles=$true;OwnerFilter=$true;NoDuplicateReplay=$true;SourcesUnchanged=$true;Fixture=$state.fixture}|ConvertTo-Json
}finally{
    if(-not $keep -and $state){foreach($key in @('pid','relay_pid')){$owned=Get-Process -Id $state.$key -ErrorAction SilentlyContinue;if($owned -and $owned.Path -eq $binaryPath){Stop-Process -Id $owned.Id;$owned.WaitForExit(5000)|Out-Null}}}
    foreach($key in $saved.Keys){if($null -eq $saved[$key]){Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$key) $saved[$key]}}
}
