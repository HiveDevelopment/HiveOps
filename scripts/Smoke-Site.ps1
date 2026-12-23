#requires -Version 7.0
# Isolated native check of stage 5: roles, two-factor login, API keys, chat search,
# branding, banners, the settings file, address limit, HTTPS, the RCON console and
# the update script. It creates its own database, accounts, logs, certificate and
# loopback game-server stand-in under bin/, contacts no outside service, and stops
# only the processes it started. It never touches an existing installation.
param([string]$Binary='', [switch]$KeepRunning)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
if(-not $Binary){$Binary=Join-Path $projectRoot 'bin/hiveops.exe'}
$fixture=Join-Path $projectRoot ('bin/smoke-site-'+[Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture,(Join-Path $fixture 'data'),(Join-Path $fixture 'backups'),(Join-Path $fixture 'release') -Force|Out-Null
$binaryPath=Join-Path $fixture 'hiveops-under-test.exe'
Copy-Item -LiteralPath $Binary -Destination $binaryPath
$saved=@{}
foreach($item in Get-ChildItem Env:HIVEOPS_*){$saved[$item.Name]=$item.Value;Remove-Item ('Env:'+$item.Name)}
$listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0);$listener.Start();$port=$listener.LocalEndpoint.Port;$listener.Stop()
$script:url='http://127.0.0.1:'+$port
$headers=@{'X-HiveOps-Request'='1'}
$ownerPassword=[Guid]::NewGuid().ToString('N');$staffPassword=[Guid]::NewGuid().ToString('N')
$script:app=$null;$peer=$null;$keep=$false
$config=Join-Path $fixture 'hiveops.json';$record=Join-Path $fixture 'commands.txt';$players=Join-Path $fixture 'players.txt'
function Send([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,$Extra=@{}){
    $options=@{Uri=$script:url+$Path;Method=$Method;Headers=$headers+$Extra;TimeoutSec=10;SkipHttpErrorCheck=$true;SkipCertificateCheck=$true}
    if($Session){$options.WebSession=$Session};if($null -ne $Body){$options.ContentType='application/json';$options.Body=$Body|ConvertTo-Json -Depth 8}
    return Invoke-WebRequest @options
}
function Request([string]$Path,[string]$Method='GET',$Body=$null,$Session=$null,[int]$Expected=200,$Extra=@{}){
    $r=Send $Path $Method $Body $Session $Extra
    if($r.StatusCode -ne $Expected){throw "Unexpected $Method $Path status $($r.StatusCode), wanted $Expected"}
    if($r.Content -and $r.Headers.'Content-Type' -match 'json'){return ($r.Content|ConvertFrom-Json)}
    return $r.Content
}
function Login([string]$Username,[string]$Password,[string]$Code=''){$session=[Microsoft.PowerShell.Commands.WebRequestSession]::new();Request '/api/auth/login' 'POST' @{username=$Username;password=$Password;two_factor_code=$Code} $session|Out-Null;return $session}
function Wait-For([scriptblock]$Condition,[string]$Failure,[int]$Attempts=100){for($attempt=0;$attempt -lt $Attempts;$attempt++){try{if(& $Condition){return}}catch{};Start-Sleep -Milliseconds 150};throw $Failure}
function Stop-App {if($script:app -and -not $script:app.HasExited){Stop-Process -Id $script:app.Id;$script:app.WaitForExit(5000)|Out-Null};$script:app=$null}
function Start-App {$script:app=Start-Process -FilePath $binaryPath -ArgumentList @('--config',('"'+$config+'"')) -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $fixture ('app-'+[Guid]::NewGuid().ToString('N')+'.log'));Wait-For {(Request '/healthz').status -eq 'ok'} 'Application unavailable'}
function Set-Config([hashtable]$Change){$v=Get-Content -Raw -LiteralPath $config|ConvertFrom-Json -AsHashtable;foreach($k in $Change.Keys){if($null -eq $Change[$k]){$v.Remove($k)}else{$v[$k]=$Change[$k]}};$v|ConvertTo-Json -Depth 5|Set-Content -LiteralPath $config}
function Add-Log([string[]]$Lines){[IO.File]::AppendAllText((Join-Path $fixture 'games.log'),($Lines -join "`n")+"`n")}
function Commands {if(Test-Path -LiteralPath $record){return @(Get-Content -LiteralPath $record)};return @()}
function Totp([string]$Secret,[int]$Offset=0){
    $bits=-join($Secret.ToCharArray()|ForEach-Object{[Convert]::ToString('ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.IndexOf($_),2).PadLeft(5,'0')})
    $key=[byte[]]@(for($i=0;$i+8 -le $bits.Length;$i+=8){[Convert]::ToByte($bits.Substring($i,8),2)})
    $counter=[BitConverter]::GetBytes([long]([Math]::Floor([DateTimeOffset]::UtcNow.ToUnixTimeSeconds()/30)+$Offset));[Array]::Reverse($counter)
    $h=[Security.Cryptography.HMACSHA1]::new($key).ComputeHash($counter);$o=$h[19] -band 15
    return (((((([int]$h[$o] -band 127) -shl 24) -bor ([int]$h[$o+1] -shl 16) -bor ([int]$h[$o+2] -shl 8) -bor [int]$h[$o+3])) % 1000000).ToString('D6'))
}
try{
    $peerBinary=Join-Path $fixture 'peer.exe'
    & go build -o $peerBinary (Join-Path $projectRoot 'internal/moderation/testdata/peer.go')
    if($LASTEXITCODE -ne 0){throw 'Peer build failed'}
    Set-Content -LiteralPath $players -Value '4 abc12345 Alice@203.0.113.5'
    $peerOut=Join-Path $fixture 'peer.port'
    $peer=Start-Process -FilePath $peerBinary -WindowStyle Hidden -PassThru -RedirectStandardOutput $peerOut -ArgumentList @('-players',('"'+$players+'"'),'-record',('"'+$record+'"'))
    Wait-For {(Get-Content -LiteralPath $peerOut) -match '^\d+$'} 'Peer unavailable'
    $gamePort=[int](Get-Content -LiteralPath $peerOut)
    & $binaryPath --generate-credential-key (Join-Path $fixture 'credentials.key') 2>$null
    if($LASTEXITCODE -ne 0){throw 'Key generation failed'}
    @{listen="127.0.0.1:$port";data_dir='data';database_provider='sqlite';secure_cookies=$false;public_web=$true;credential_key_file='credentials.key'}|ConvertTo-Json|Set-Content -LiteralPath $config
    $ownerPassword|& $binaryPath --config $config --setup-admin --username smoke 2>$null|Out-Null
    if($LASTEXITCODE -ne 0){throw 'Owner setup failed'}
    Start-App
    $owner=Login 'smoke' $ownerPassword
    $a=Request '/api/servers' 'POST' @{name='SIMULATOR - Site server';address='127.0.0.1';port=$gamePort;game='iw4x'} $owner 201
    $b=Request '/api/servers' 'POST' @{name='SIMULATOR - Hidden server';address='127.0.0.1';port=9;game='iw4x'} $owner 201
    Request ('/api/servers/'+$a.id+'/rcon') 'PUT' @{transport='legacy';secret='fixture-password';accept_legacy=$true;allow_control=$true;roster_polling=$false} $owner|Out-Null
    $account=Request '/api/staff' 'POST' @{username='smoke-moderator';password=$staffPassword;role='moderator'} $owner 201
    Request ('/api/staff/'+$account.id+'/servers') 'PUT' @{servers=@(@{server_id=$a.id;moderate=$true})} $owner 204|Out-Null
    Stop-App
    Add-Log @('0:00 InitGame: \mapname\mp_rust','0:10 J;abc12345;4;Alice','0:11 J;bot00001;5;Botty','0:12 say;abc12345;4;Alice;good evening everybody','0:13 say;abc12345;4;Alice;who wants another round')
    @{sources=@(@{server_id=$a.id;path=(Join-Path $fixture 'games.log')})}|ConvertTo-Json -Depth 6|Set-Content -LiteralPath (Join-Path $fixture 'log-sources.json')
    Set-Config @{log_sources_file='log-sources.json'}
    Start-App

    # Search follows server access and the page a role may open.
    $moderator=Login 'smoke-moderator' $staffPassword
    Wait-For {(Request '/api/chat?q=evening' 'GET' $null $moderator).total -eq 1} 'Chat search found nothing'
    $message=(Request '/api/chat?q=evening' 'GET' $null $moderator).items[0]
    if(@((Request ('/api/chat/context?message='+$message.id) 'GET' $null $moderator).messages).Count -ne 2){throw 'Chat context is wrong'}
    $settings=(Request '/api/site-settings' 'GET' $null $owner).settings
    if($settings.about -or $settings.banners -or $settings.pictures -or $settings.update_check -or $settings.require_two_factor){throw 'Something optional is on by default'}
    Request '/api/site-settings' 'GET' $null $moderator 403|Out-Null
    $players1=(Request '/api/players?page=1&page_size=25' 'GET' $null $moderator).total
    $settings.name='Smoke Community';$settings.accent='#3b82f6';$settings.preset='midnight';$settings.about=$true;$settings.description='Friendly servers';$settings.banners=$true;$settings.hide_bots=$true
    $settings.links=@(@{title='Discord';url='https://example.test/invite'});$settings.roles=@{moderator=@{'players.tag'=$true;'chat.read'=$false}}
    Request '/api/site-settings' 'PUT' $settings $owner 204|Out-Null
    if((Request '/api/players?page=1&page_size=25' 'GET' $null $moderator).total -ne $players1-1){throw 'Bots are still listed'}
    Request '/api/chat' 'GET' $null $moderator 403|Out-Null
    Request '/api/tags' 'POST' @{name='VIP'} $owner 204|Out-Null
    $tag=@(Request '/api/tags' 'GET' $null $moderator)[0]
    Request ('/api/players/'+$message.player_id+'/tags/'+$tag.id) 'PUT' $null $moderator 204|Out-Null
    if(@((Request ('/api/players/'+$message.player_id) 'GET' $null $moderator).tags).Count -ne 1){throw 'Tag missing'}

    # Public pages hold only what was chosen.
    if((Request '/api/site').name -ne 'Smoke Community' -or (Request '/api/public/about').description -ne 'Friendly servers'){throw 'Branding missing'}
    Request ('/banners/'+$a.id+'.svg') 'GET' $null $null 404|Out-Null
    Request ('/api/servers/'+$a.id+'/publication') 'PUT' @{published=$true;chat=$false;roster=$false;profiles=$false;join=$false} $owner|Out-Null
    $banner=Send ('/banners/'+$a.id+'.svg')
    if($banner.StatusCode -ne 200 -or $banner.Headers.'Content-Type' -notmatch 'svg'){throw 'Banner missing'}
    Request ('/banners/'+$b.id+'.svg') 'GET' $null $null 404|Out-Null

    # API key.
    $key=(Request '/api/account/keys' 'POST' @{name='Smoke';password=$ownerPassword} $owner 201).key
    $bearer=@{Authorization='Bearer '+$key}
    if(@(Request '/api/servers' 'GET' $null $null 200 $bearer).Count -ne 2){throw 'API key cannot read servers'}
    Request '/api/restart' 'POST' $null $null 403 $bearer|Out-Null
    Request ('/api/players/'+$message.player_id+'/connections') 'GET' $null $null 403 $bearer|Out-Null

    # Shadow mode blocks the console.
    $r=Send ('/api/servers/'+$a.id+'/rcon/commands') 'POST' @{action='console';command='fast_restart';confirm=$true} $owner
    if($r.StatusCode -lt 400 -or @(Commands).Count -ne 0){throw 'Shadow mode sent a console command'}

    # Two-factor login.
    $setup=Request '/api/account/two-factor' 'POST' @{password=$ownerPassword} $owner
    $codes=(Request '/api/account/two-factor/confirm' 'POST' @{code=(Totp $setup.secret)} $owner).backup_codes
    $r=Send '/api/auth/login' 'POST' @{username='smoke';password=$ownerPassword}
    if($r.StatusCode -ne 401 -or -not ($r.Content|ConvertFrom-Json).two_factor){throw 'Login did not ask for the second factor'}
    $owner=Login 'smoke' $ownerPassword (Totp $setup.secret 1)
    $settings.require_two_factor=$true;$settings.roles=@{}
    Request '/api/site-settings' 'PUT' $settings $owner 204|Out-Null
    Request '/api/servers' 'GET' $null $moderator 403|Out-Null
    if(-not (Request '/api/auth/me' 'GET' $null $moderator).must_enroll){throw 'Requirement not shown'}
    $owner=Login 'smoke' $ownerPassword $codes[0]

    # Settings file: refuses a lock-out, applies after a restart from the website.
    Request '/api/host-settings' 'PUT' @{changes=@{web_allowlist=@('10.0.0.0/8')}} $owner 400|Out-Null
    Request '/api/host-settings' 'PUT' @{changes=@{shadow=$false}} $owner 400|Out-Null
    Request '/api/host-settings' 'PUT' @{changes=@{web_allowlist=@('127.0.0.1');trusted_proxies=@('127.0.0.1')}} $owner 204|Out-Null
    Request '/api/restart' 'POST' $null $owner 202|Out-Null
    Wait-For {(Send '/api/site' 'GET' $null $null @{'X-Forwarded-For'='198.51.100.4'}).StatusCode -eq 403} 'Address limit is not active after the restart'
    Request '/api/site'|Out-Null
    if($script:app.HasExited){throw 'The restart ended the process'}
    $settings.require_two_factor=$false;Request '/api/site-settings' 'PUT' $settings $owner 204|Out-Null
    Stop-App

    # Control mode against the owned stand-in, over HTTPS with an owned certificate.
    $rsa=[Security.Cryptography.RSA]::Create(2048)
    $requestCertificate=[Security.Cryptography.X509Certificates.CertificateRequest]::new('CN=hiveops-smoke.test',$rsa,[Security.Cryptography.HashAlgorithmName]::SHA256,[Security.Cryptography.RSASignaturePadding]::Pkcs1)
    $certificate=$requestCertificate.CreateSelfSigned([DateTimeOffset]::UtcNow.AddDays(-1),[DateTimeOffset]::UtcNow.AddDays(1))
    Set-Content -LiteralPath (Join-Path $fixture 'site.crt') -Value $certificate.ExportCertificatePem()
    Set-Content -LiteralPath (Join-Path $fixture 'site.key') -Value $rsa.ExportPkcs8PrivateKeyPem()
    Set-Config @{tls_certificate_file='site.crt';tls_key_file='site.key';shadow=$false}
    $script:url='https://127.0.0.1:'+$port
    Start-App
    & $binaryPath --config $config --healthcheck 2>$null
    if($LASTEXITCODE -ne 0){throw 'Health probe fails with HTTPS'}
    $login=Send '/api/auth/login' 'POST' @{username='smoke';password=$ownerPassword;two_factor_code=$codes[1]}
    if([string]$login.Headers.'Set-Cookie' -notmatch 'Secure'){throw 'The session cookie is not limited to HTTPS'}
    $owner=Login 'smoke' $ownerPassword $codes[2]
    $sent=Request ('/api/servers/'+$a.id+'/rcon/commands') 'POST' @{action='console';command='set g_smoke privatevalue';confirm=$true} $owner 202
    Wait-For {(Commands) -ccontains 'set g_smoke privatevalue'} 'Console command missing'
    $history=Request ('/api/servers/'+$a.id+'/rcon/commands') 'GET' $null $owner|ConvertTo-Json -Depth 6
    if($history -match 'privatevalue'){throw 'The console history holds command values'}
    if((Request '/api/audit-log?page=1&page_size=50&action=host.' 'GET' $null $owner).total -lt 2){throw 'Host changes are not in the audit log'}
    Stop-App

    # Lost phone.
    & $binaryPath --config $config --reset-two-factor --username smoke 2>$null
    if($LASTEXITCODE -ne 0){throw 'Two-factor reset failed'}

    # Update script with a local package, never a download.
    $release=Join-Path $fixture 'release';$asset=Join-Path $release 'hiveops-windows-amd64.exe'
    Copy-Item -LiteralPath $Binary -Destination $asset
    $update=@{Source=$release;Binary=$binaryPath;ConfigFile=$config;BackupFolder=(Join-Path $fixture 'backups')}
    Set-Content -LiteralPath (Join-Path $release 'SHA256SUMS') -Value (('0'*64)+'  hiveops-windows-amd64.exe')
    $refused=$false;try{& (Join-Path $PSScriptRoot 'Update-HiveOps.ps1') @update 2>$null|Out-Null}catch{$refused=$true}
    if(-not $refused){throw 'A wrong checksum was accepted'}
    # A program that cannot check its configuration has to be taken back out.
    Copy-Item -LiteralPath $peerBinary -Destination $asset -Force
    Set-Content -LiteralPath (Join-Path $release 'SHA256SUMS') -Value ((Get-FileHash -LiteralPath $asset).Hash.ToLower()+'  hiveops-windows-amd64.exe')
    $before=(Get-FileHash -LiteralPath $binaryPath).Hash;$refused=$false
    try{& (Join-Path $PSScriptRoot 'Update-HiveOps.ps1') @update 3>$null 2>$null|Out-Null}catch{$refused=$true}
    if(-not $refused -or (Get-FileHash -LiteralPath $binaryPath).Hash -ne $before){throw 'A broken program was kept'}
    Start-Sleep -Seconds 1
    [IO.File]::WriteAllBytes($asset,[byte[]]([IO.File]::ReadAllBytes((Resolve-Path $Binary).Path)+[byte[]](0,1,2,3)))
    Set-Content -LiteralPath (Join-Path $release 'SHA256SUMS') -Value ((Get-FileHash -LiteralPath $asset).Hash.ToLower()+'  hiveops-windows-amd64.exe')
    & (Join-Path $PSScriptRoot 'Update-HiveOps.ps1') @update 2>$null|Out-Null
    if((Get-FileHash -LiteralPath $binaryPath).Hash -ne (Get-FileHash -LiteralPath $asset).Hash){throw 'The update was not installed'}
    Set-Config @{tls_certificate_file=$null;tls_key_file=$null;shadow=$true;web_allowlist=$null;trusted_proxies=$null}
    $script:url='http://127.0.0.1:'+$port
    Start-App
    $owner=Login 'smoke' $ownerPassword
    if($KeepRunning){
        Request ('/api/servers/'+$a.id+'/publication') 'PUT' @{published=$true;chat=$true;roster=$true;profiles=$true;join=$true} $owner|Out-Null
        @{pid=$script:app.Id;peer_pid=$peer.Id;url=$script:url;username='smoke';password=$ownerPassword;staff_password=$staffPassword;server_id=$a.id;player_id=$message.player_id;fixture=$fixture}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $projectRoot 'bin/site-preview-state.json');$keep=$true}
    [pscustomobject]@{Result='PASS';OffByDefault=$true;ChatSearch=$true;RolePermissions=$true;BotsHidden=$true;Tags=$true;Branding=$true;Banners=$true;APIKeys=$true;TwoFactor=$true;SettingsFile=$true;RestartFromWebsite=$true;AddressLimit=$true;HTTPS=$true;Console=$true;ShadowBlocksConsole=$true;UpdateScript=$true;OutsideServicesContacted=$false;Fixture=$fixture}|ConvertTo-Json
}finally{
    if(-not $keep){Stop-App;if($peer -and -not $peer.HasExited){Stop-Process -Id $peer.Id}}
    foreach($item in Get-ChildItem Env:HIVEOPS_*){Remove-Item ('Env:'+$item.Name)}
    foreach($key in $saved.Keys){Set-Item ('Env:'+$key) $saved[$key]}
}
