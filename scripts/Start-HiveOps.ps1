#requires -Version 7.0
param([string]$CredentialKeyFile = '', [string]$Binary = '', [string]$ConfigFile = '')
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
if (-not $Binary) { $Binary = Join-Path $projectRoot 'bin/hiveops.exe' }
$binaryPath = $Binary
if (-not (Test-Path -LiteralPath $binaryPath -PathType Leaf)) { throw 'Build HiveOps first: go build -o bin/hiveops.exe ./cmd/hiveops' }
$binaryPath = (Resolve-Path -LiteralPath $binaryPath).Path
if ($env:HIVEOPS_CREDENTIAL_KEY) { throw 'An inline credential key is already configured. Use the normal application command with that environment, or explicitly switch to its matching key file.' }
if (-not $CredentialKeyFile) { $CredentialKeyFile = $env:HIVEOPS_CREDENTIAL_KEY_FILE }
if ($ConfigFile) { $ConfigFile = (Resolve-Path -LiteralPath $ConfigFile).Path }
$usingConfig = $ConfigFile -or $env:HIVEOPS_CONFIG_FILE -or (Test-Path -LiteralPath (Join-Path $projectRoot 'hiveops.json'))
if (-not $CredentialKeyFile -and -not $usingConfig) { $CredentialKeyFile = Join-Path $projectRoot 'data/private/credentials.key' }
if ($CredentialKeyFile -and -not (Test-Path -LiteralPath $CredentialKeyFile -PathType Leaf)) { throw 'Credential key file is missing. For a new credential store only, generate it using --generate-credential-key. Recover the original key if credentials already exist; never replace a lost key.' }
$credentialPath = ''
if ($CredentialKeyFile) { $credentialPath = (Resolve-Path -LiteralPath $CredentialKeyFile).Path }
$checkoutBinPrefix = (Join-Path $projectRoot 'bin') + [IO.Path]::DirectorySeparatorChar
$running = Get-Process -Name @('hiveops*',[IO.Path]::GetFileNameWithoutExtension($binaryPath)) -ErrorAction SilentlyContinue | Where-Object { $_.Path -and ($_.Path -eq $binaryPath -or $_.Path.StartsWith($checkoutBinPrefix,[StringComparison]::OrdinalIgnoreCase)) }
if ($running) { throw 'HiveOps is already running from this checkout. Stop that instance normally before starting it again.' }
$previousKeyFile = $env:HIVEOPS_CREDENTIAL_KEY_FILE
$previousShadow = $env:HIVEOPS_SHADOW
Push-Location $projectRoot
try {
    if ($credentialPath) { $env:HIVEOPS_CREDENTIAL_KEY_FILE = $credentialPath }
    $env:HIVEOPS_SHADOW = 'true'
    $arguments = @()
    if ($ConfigFile) { $arguments = @('--config', $ConfigFile) }
    & $binaryPath @arguments
    if ($LASTEXITCODE -ne 0) { throw "HiveOps exited with code $LASTEXITCODE." }
} finally {
    Pop-Location
    if ($null -eq $previousKeyFile) { Remove-Item Env:HIVEOPS_CREDENTIAL_KEY_FILE -ErrorAction SilentlyContinue } else { $env:HIVEOPS_CREDENTIAL_KEY_FILE = $previousKeyFile }
    if ($null -eq $previousShadow) { Remove-Item Env:HIVEOPS_SHADOW -ErrorAction SilentlyContinue } else { $env:HIVEOPS_SHADOW = $previousShadow }
}
