#requires -Version 7.0
param([string]$Distribution = 'Ubuntu')
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$outputDirectory = Join-Path $projectRoot 'bin/linux-tests'
New-Item -ItemType Directory -Path $outputDirectory -Force | Out-Null
$savedEnvironment = @{}
foreach ($key in @('GOOS','GOARCH','CGO_ENABLED')) { $savedEnvironment[$key] = [Environment]::GetEnvironmentVariable($key) }
Push-Location $projectRoot
try {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $packages = @('chat','config','database','game/iw4x','gamescript','httpapi','ingestion','lang','moderation','monitor','notify','pipeline','plugin','protection','rcon','roster','security','site','web','cmd/hiveops')
    foreach ($package in $packages) {
        $target = Join-Path $outputDirectory ($package.Replace('/','-') + '.test')
        $packagePath=if($package -eq 'web'){'./web'}elseif($package -eq 'cmd/hiveops'){'./cmd/hiveops'}else{'./internal/'+$package}
        & go test -c -o $target $packagePath
        if ($LASTEXITCODE -ne 0) { throw ('Linux test compilation failed: ' + $package) }
        $translation = & wsl.exe -d $Distribution --exec wslpath -u $target
        if ($LASTEXITCODE -ne 0 -or -not $translation) { throw 'Cannot resolve the test binary inside WSL.' }
        $linuxTarget = ($translation -join "`n").Trim()
        & wsl.exe -d $Distribution --exec $linuxTarget '-test.v' '-test.timeout=60s'
        if ($LASTEXITCODE -ne 0) { throw ('Linux tests failed: ' + $package) }
    }
    [pscustomobject]@{ Result='PASS'; Platform='linux/amd64'; Packages=$packages.Count; Distribution=$Distribution; RaceDetector=$false } | ConvertTo-Json
} finally {
    Pop-Location
    foreach ($key in $savedEnvironment.Keys) { if ($null -eq $savedEnvironment[$key]) { Remove-Item ('Env:'+$key) -ErrorAction SilentlyContinue } else { Set-Item ('Env:'+$key) $savedEnvironment[$key] } }
}
