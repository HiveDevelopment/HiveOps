#requires -Version 7.0
param(
    [ValidateSet('all','postgresql','mysql','mariadb')][string]$Provider='all',
    [string]$Report=''
)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
$saved=@{}
foreach($name in @('HIVEOPS_EXTERNAL_RESTORE_TEST','HIVEOPS_EXTERNAL_RESTORE_REPORT')){
    $saved[$name]=[Environment]::GetEnvironmentVariable($name)
}
Push-Location $projectRoot
try {
    # Docker must already be running with the selected official images cached.
    # The test accepts no external DSNs and removes only its labelled fixtures.
    $env:HIVEOPS_EXTERNAL_RESTORE_TEST=$Provider
    if($Report){$env:HIVEOPS_EXTERNAL_RESTORE_REPORT=[IO.Path]::GetFullPath($Report)}
    else{Remove-Item Env:HIVEOPS_EXTERNAL_RESTORE_REPORT -ErrorAction SilentlyContinue}
    & go test ./internal/recoverytest -run '^TestExternalBackupRestore$' -count=1 -v -timeout 35m
    if($LASTEXITCODE -ne 0){throw 'External database recovery validation failed.'}
} finally {
    Pop-Location
    foreach($name in $saved.Keys){
        if($null -eq $saved[$name]){Remove-Item ('Env:'+$name) -ErrorAction SilentlyContinue}
        else{Set-Item ('Env:'+$name) $saved[$name]}
    }
}
