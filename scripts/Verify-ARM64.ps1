#requires -Version 7.0
param([switch]$SkipBuild,[switch]$SkipFunctionalTests)
$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$token=[Guid]::NewGuid().ToString('N')
$label='io.hiveops.arm64-drill'
$fixture=Join-Path $root ('bin/arm64-'+$token)
New-Item -ItemType Directory -Path $fixture | Out-Null
$image='hiveops-validation:arm64'
$helper='hiveops-arm64-emulation:'+ $token
$extract=$null
$saved=@{}
foreach($name in @('GOOS','GOARCH','CGO_ENABLED')){$saved[$name]=[Environment]::GetEnvironmentVariable($name)}
function Docker([string[]]$Arguments,[int]$TimeoutSeconds=600){
    $start=[Diagnostics.ProcessStartInfo]::new('docker')
    $start.UseShellExecute=$false;$start.CreateNoWindow=$true
    $start.RedirectStandardOutput=$true;$start.RedirectStandardError=$true
    foreach($argument in $Arguments){$start.ArgumentList.Add($argument)}
    $process=[Diagnostics.Process]::Start($start)
    $stdout=$process.StandardOutput.ReadToEndAsync();$stderr=$process.StandardError.ReadToEndAsync()
    if(-not $process.WaitForExit($TimeoutSeconds*1000)){$process.Kill($true);throw 'ARM64 validation Docker operation timed out.'}
    $output=$stdout.GetAwaiter().GetResult();$errorOutput=$stderr.GetAwaiter().GetResult()
    if($process.ExitCode -ne 0){throw ('ARM64 validation failed: '+$Arguments[0]+"`n"+$output+"`n"+$errorOutput)}
    $process.Dispose()
    return $output.Trim()
}
Push-Location $root
try {
    $engineArchitecture=Docker @('info','--format','{{.Architecture}}')
    if($engineArchitecture -notin @('x86_64','amd64')){throw 'This explicit QEMU runner requires an AMD64 Docker engine. On native ARM64, run Smoke-Container.ps1 against the ARM64 production image directly.'}
    if(-not $SkipBuild){$null=Docker @('build','--platform','linux/arm64','--tag',$image,'.')}
    $platform=Docker @('image','inspect','--format','{{.Os}}/{{.Architecture}}',$image)
    if($platform -ne 'linux/arm64'){throw 'Production image is not Linux ARM64.'}
    $imageID=Docker @('image','inspect','--format','{{.Id}}',$image)
    $extract=Docker @('create','--platform','linux/arm64','--label',"$label=$token",$image)
    $binary=Join-Path $fixture 'hiveops-linux-arm64'
    $null=Docker @('cp',($extract+':/usr/local/bin/hiveops'),$binary)
    $header=[IO.File]::ReadAllBytes($binary)
    if($header.Length -lt 64 -or $header[0] -ne 127 -or $header[1] -ne 69 -or $header[2] -ne 76 -or $header[3] -ne 70 -or $header[4] -ne 2 -or $header[5] -ne 1 -or [BitConverter]::ToUInt16($header,18) -ne 183){throw 'Executable is not little-endian ELF64/AArch64.'}
    $binaryHash=(Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    $null=Docker @('build','--platform','linux/amd64','--file','deploy/validation/Dockerfile.arm64-emulation','--build-arg',"ARM64_IMAGE=$image",'--label',"$label=$token",'--tag',$helper,'.')
    $emulator=Docker @('run','--rm','--network=none','--entrypoint=/usr/bin/qemu-aarch64',$helper,'--version')
    # This helper is AMD64; only its application and test executables are ARM64.
    & (Join-Path $PSScriptRoot 'Smoke-Container.ps1') -Image $helper -RequestTimeoutSeconds 30
    $packages=@('chat','config','database','game/iw4x','httpapi','ingestion','moderation','monitor','pipeline','rcon','roster','security','web','cmd/hiveops')
    $executed=0
    if(-not $SkipFunctionalTests){
        $env:GOOS='linux';$env:GOARCH='arm64';$env:CGO_ENABLED='0'
        foreach($package in $packages){
            $name=$package.Replace('/','-')+'.test'
            $path=Join-Path $fixture $name
            $packagePath=if($package -eq 'web'){'./web'}elseif($package -eq 'cmd/hiveops'){'./cmd/hiveops'}else{'./internal/'+$package}
            & go test -c -o $path $packagePath
            if($LASTEXITCODE -ne 0){throw ('ARM64 test compilation failed: '+$package)}
            $null=Docker @('run','--rm','--label',"$label=$token",'--network=none','--memory=1g','--cpus=2','--pids-limit=128','--env','HIVEOPS_TEST_EMULATED=1','--mount',"type=bind,source=$fixture,target=/tests,readonly",'--entrypoint=/usr/bin/qemu-aarch64',$helper,('/tests/'+$name),'-test.timeout=5m') 360
            $executed++
            Write-Output ('PASS ARM64 emulated suite: '+$package)
        }
    }
    [pscustomobject]@{Result='PASS';Image=$imageID;ImagePlatform=$platform;ExecutableSHA256=$binaryHash;ExecutableMachine='ELF64/AArch64';Execution='QEMU user-mode on AMD64';EngineArchitecture=$engineArchitecture;Emulator=($emulator -split "`n")[0];NativeARM64Hardware=$false;FunctionalSuites=$executed;PluginPrograms='not run under emulation; see the native ARM64 job';ShadowDefault=$true}|ConvertTo-Json
} finally {
    Pop-Location
    foreach($name in $saved.Keys){if($null -eq $saved[$name]){Remove-Item ('Env:'+$name) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$name) $saved[$name]}}
    if($extract -match '^[a-f0-9]{64}$'){
        if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$extract)) -eq $token){$null=Docker @('rm','--volumes',$extract)}
    }
    # Also own shutdown after a host-side timeout of a functional-test client.
    $remaining=Docker @('ps','--all','--quiet','--filter',"label=$label=$token")
    foreach($id in ($remaining -split '\s+' | Where-Object {$_})){
        if((Docker @('inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$id)) -eq $token){$null=Docker @('rm','--force','--volumes',$id)}
    }
    $exists=Docker @('image','ls','--quiet',$helper)
    if($exists -and (Docker @('image','inspect','--format',('{{index .Config.Labels "'+$label+'"}}'),$helper)) -eq $token){$null=Docker @('image','rm',$helper)}
}
