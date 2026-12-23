#requires -Version 7.0
$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$token=[Guid]::NewGuid().ToString('N')
$label='io.hiveops.storage-drill'
$fixture=Join-Path $root ('bin/storage-'+$token)
New-Item -ItemType Directory -Path $fixture | Out-Null
$saved=@{}
foreach($name in @('GOOS','GOARCH','CGO_ENABLED')){$saved[$name]=[Environment]::GetEnvironmentVariable($name)}
$container=$null
Push-Location $root
try {
    $env:GOOS='linux';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
    & go test -c -o (Join-Path $fixture 'recovery.test') ./internal/recoverytest
    if($LASTEXITCODE -ne 0){throw 'Cannot compile isolated storage-failure test.'}
    & go build -o (Join-Path $fixture 'hiveops') ./cmd/hiveops
    if($LASTEXITCODE -ne 0){throw 'Cannot compile maintenance CLI for storage-failure drill.'}
    $container= & docker create --platform linux/amd64 --label "$label=$token" --network none --read-only --memory 512m --cpus 2 --pids-limit 64 --cap-drop ALL --security-opt no-new-privileges:true --tmpfs /tmp:rw,size=64m,mode=1777 --tmpfs /failure:rw,size=1m,mode=1777 --mount "type=bind,source=$fixture,target=/tests,readonly" --env HIVEOPS_STORAGE_FAILURE_TEST=1 --env HIVEOPS_STORAGE_TEST_BINARY=/tests/hiveops --entrypoint /tests/recovery.test alpine:3.23 '-test.run=^TestSQLiteStorageFailures$' '-test.v' '-test.timeout=2m'
    if($LASTEXITCODE -ne 0 -or $container -notmatch '^[a-f0-9]{64}$'){throw 'Cannot create isolated storage-failure container.'}
    & docker start --attach $container
    if($LASTEXITCODE -ne 0){throw 'Storage-failure drill failed.'}
    $exitCode= & docker inspect --format '{{.State.ExitCode}}' $container
    if($LASTEXITCODE -ne 0 -or $exitCode -ne '0'){throw 'Storage-failure test did not pass.'}
} finally {
    Pop-Location
    foreach($name in $saved.Keys){if($null -eq $saved[$name]){Remove-Item ('Env:'+$name) -ErrorAction SilentlyContinue}else{Set-Item ('Env:'+$name) $saved[$name]}}
    if($container -match '^[a-f0-9]{64}$'){
        $owner= & docker inspect --format ('{{index .Config.Labels "'+$label+'"}}') $container
        if($LASTEXITCODE -eq 0 -and $owner -eq $token){ & docker rm --force --volumes $container | Out-Null }
    }
}
