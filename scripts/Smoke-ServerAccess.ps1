#requires -Version 7.0
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$binaryPath=(Resolve-Path -LiteralPath $Binary).Path
$state=$null;$keep=$false
try{
    & (Join-Path $PSScriptRoot 'Smoke-RemoteLogs.ps1') -Binary $binaryPath -KeepRunning
    $state=Get-Content -LiteralPath (Join-Path $projectRoot 'bin/remote-preview-state.json') -Raw|ConvertFrom-Json
    $url=$state.url;$headers=@{'X-HiveOps-Request'='1'}
    function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200){
        $options=@{Uri=$url+$Path;Method=$Method;Headers=$headers;TimeoutSec=10;SkipHttpErrorCheck=$true}
        if($Session){$options.WebSession=$Session}
        if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
        $r=Invoke-WebRequest @options
        if($r.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($r.StatusCode), wanted $Expected"}
        if($r.Content){return ($r.Content|ConvertFrom-Json)}
    }
    function Login([string]$Username,[string]$Password){$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$Username;password=$Password} $session|Out-Null;return $session}
    $ownerSession=Login $state.username $state.password
    $adminPassword=[Guid]::NewGuid().ToString('N');$viewerPassword=[Guid]::NewGuid().ToString('N')
    $admin=Request '/api/staff' 'POST' @{username='scoped-admin';password=$adminPassword;role='admin'} $ownerSession 201
    $viewer=Request '/api/staff' 'POST' @{username='scoped-viewer';password=$viewerPassword;role='viewer'} $ownerSession 201
    $other=Request '/api/servers' 'POST' @{name='SIMULATOR - Unassigned server';address='127.0.0.1';port=28962;game='iw4x'} $ownerSession 201
    $adminSession=Login 'scoped-admin' $adminPassword
    $viewerSession=Login 'scoped-viewer' $viewerPassword
    if(@(Request '/api/servers' 'GET' $null $adminSession).Count -ne 0){throw 'New staff received implicit access'}
    Request ('/api/staff/'+$admin.id+'/servers') 'PUT' @{servers=@(@{server_id=$state.server_id;manage=$true;rcon_read=$true;rcon_execute=$true})} $ownerSession 204|Out-Null
    Request '/api/auth/me' 'GET' $null $adminSession 401|Out-Null
    $adminSession=Login 'scoped-admin' $adminPassword
    $list=@(Request '/api/servers' 'GET' $null $adminSession)
    if($list.Count -ne 1 -or $list[0].id -ne $state.server_id -or -not $list[0].permissions.rcon_execute){throw 'Scoped server list/capabilities failed'}
    Request ('/api/servers/'+$other.id+'/events') 'GET' $null $adminSession 403|Out-Null
    Request ('/api/servers/'+$other.id+'/rcon/commands') 'GET' $null $adminSession 403|Out-Null
    Request ('/api/servers/'+$other.id) 'PUT' @{name='Forbidden';address='127.0.0.1';port=28962;game='iw4x'} $adminSession 403|Out-Null
    Request '/api/servers' 'POST' @{} $adminSession 403|Out-Null
    Request '/api/players' 'GET' $null $adminSession 200|Out-Null
    Request ('/api/servers/'+$state.server_id+'/rcon') 'PUT' @{} $adminSession 403|Out-Null
    Request ('/api/servers/'+$state.server_id+'/rcon/commands') 'POST' @{action='map';map='mp_rust';confirm=$true} $adminSession 409|Out-Null
    if(-not (Request '/api/diagnostics' 'GET' $null $adminSession).shadow_mode){throw 'Default shadow changed'}
    if((Request '/api/overview' 'GET' $null $adminSession).players -ne 1){throw 'Scoped player total incorrect'}
    Request ('/api/staff/'+$viewer.id+'/servers') 'PUT' @{servers=@(@{server_id=$state.server_id;rcon_read=$true})} $ownerSession 400|Out-Null
    Request ('/api/staff/'+$viewer.id+'/servers') 'PUT' @{servers=@(@{server_id=$state.server_id})} $ownerSession 204|Out-Null
    Request '/api/auth/me' 'GET' $null $viewerSession 401|Out-Null
    $viewerSession=Login 'scoped-viewer' $viewerPassword
    $events=@(Request ('/api/servers/'+$state.server_id+'/events') 'GET' $null $viewerSession)
    if($events.Count -lt 1){throw 'Granted viewer cannot inspect collected events'}
    Request ('/api/servers/'+$other.id+'/events') 'GET' $null $viewerSession 403|Out-Null
    Request ('/api/servers/'+$state.server_id+'/rcon') 'GET' $null $viewerSession 403|Out-Null
    Request ('/api/staff/'+$admin.id+'/servers') 'PUT' @{servers=@()} $ownerSession 204|Out-Null
    Request '/api/auth/me' 'GET' $null $adminSession 401|Out-Null
    $adminSession=Login 'scoped-admin' $adminPassword
    if(@(Request '/api/activity' 'GET' $null $adminSession).Count -ne 0){throw 'Revoked activity remained visible'}
    Request ('/api/servers/'+$state.server_id+'/events') 'GET' $null $adminSession 403|Out-Null
    # Leave a read-only RCON grant for optional browser inspection.
    Request ('/api/staff/'+$admin.id+'/servers') 'PUT' @{servers=@(@{server_id=$state.server_id;rcon_read=$true})} $ownerSession 204|Out-Null
    $audit=Request '/api/audit-log' 'GET' $null $ownerSession
    if(@($audit|Where-Object action -eq 'staff.access.update').Count -lt 4){throw 'Access changes were not audited'}
    if($KeepRunning){$state|Add-Member -NotePropertyName admin_username -NotePropertyValue 'scoped-admin';$state|Add-Member -NotePropertyName admin_password -NotePropertyValue $adminPassword;$state|Add-Member -NotePropertyName viewer_username -NotePropertyValue 'scoped-viewer';$state|Add-Member -NotePropertyName viewer_password -NotePropertyValue $viewerPassword;$state|Add-Member -NotePropertyName admin_id -NotePropertyValue $admin.id;$state|Add-Member -NotePropertyName other_server_id -NotePropertyValue $other.id;$state|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/access-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';ShadowDefault=$true;DefaultDeny=$true;RoleCeiling=$true;CrossServerIsolation=$true;SessionRevocation=$true;ScopedRead=$true;Fixture=$state.fixture}|ConvertTo-Json
}finally{
    if(-not $keep -and $state){foreach($key in @('pid','relay_pid')){$owned=Get-Process -Id $state.$key -ErrorAction SilentlyContinue;if($owned -and $owned.Path -eq $binaryPath){Stop-Process -Id $owned.Id;$owned.WaitForExit(5000)|Out-Null}}}
}
