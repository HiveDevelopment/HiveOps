#requires -Version 7.0
param(
    [ValidateSet('all','postgresql','mysql','mariadb')][string]$Provider='all',
    [string]$Image='hiveops-validation:local',
    [switch]$TLS
)
$ErrorActionPreference='Stop'
$saved=@{}
foreach($name in @('HIVEOPS_CONTAINER_DATABASE_TEST','HIVEOPS_CONTAINER_TEST_IMAGE','HIVEOPS_CONTAINER_TLS_TEST')){
    $saved[$name]=[Environment]::GetEnvironmentVariable($name)
}
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $env:HIVEOPS_CONTAINER_TEST_IMAGE=$Image
    if($TLS){
        $env:HIVEOPS_CONTAINER_TLS_TEST=$Provider
        & go test ./internal/recoverytest -run '^TestContainerDatabaseTLS$' -count=1 -v -timeout 30m
    } else {
        $env:HIVEOPS_CONTAINER_DATABASE_TEST=$Provider
        & go test ./internal/recoverytest -run '^TestContainerDatabaseFiles$' -count=1 -v -timeout 30m
    }
    if($LASTEXITCODE -ne 0){throw 'Application-image database/private-file validation failed.'}
} finally {
    Pop-Location
    foreach($name in $saved.Keys){
        if($null -eq $saved[$name]){Remove-Item ('Env:'+$name) -ErrorAction SilentlyContinue}
        else{Set-Item ('Env:'+$name) $saved[$name]}
    }
}
