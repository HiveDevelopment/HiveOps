#requires -Version 7.0
param([ValidateSet('all','sqlite','postgresql','mysql','mariadb')][string]$Provider='all')
$ErrorActionPreference='Stop'
$saved=[Environment]::GetEnvironmentVariable('HIVEOPS_CONCURRENT_BACKUP_TEST')
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $env:HIVEOPS_CONCURRENT_BACKUP_TEST=$Provider
    $tests=if($Provider -eq 'sqlite'){'^TestSQLiteConcurrentBackup$'}elseif($Provider -eq 'all'){'^(TestSQLiteConcurrentBackup|TestExternalConcurrentBackup)$'}else{'^TestExternalConcurrentBackup$'}
    & go test ./internal/recoverytest -run $tests -count=1 -v -timeout 25m
    if($LASTEXITCODE -ne 0){throw 'Disposable concurrent-write backup validation failed.'}
} finally {
    Pop-Location
    if($null -eq $saved){Remove-Item Env:HIVEOPS_CONCURRENT_BACKUP_TEST -ErrorAction SilentlyContinue}
    else{$env:HIVEOPS_CONCURRENT_BACKUP_TEST=$saved}
}
