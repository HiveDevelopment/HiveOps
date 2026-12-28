# Installs HiveOps on Windows inside this checkout, or updates it. Start it with
# install.cmd:
#
#   install.cmd                    install or update, then start HiveOps
#   install.cmd -Port 8090         use another port for a new installation
#   install.cmd -StartWithWindows  also start HiveOps when you sign in to Windows
#
# The program goes to bin, your data to data and your settings to hiveops.json. Git
# ignores all three. Existing settings and data are never replaced. A new
# installation is in shadow mode, so it only watches your game servers.
param([ValidateRange(1024, 65535)][int]$Port = 8080, [switch]$StartWithWindows, [switch]$NoStart)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = $PSScriptRoot
$program = Join-Path $root 'bin\hiveops.exe'
$config = Join-Path $root 'hiveops.json'
function Fail($text) { Write-Host "`nSTOPPED: $text" -ForegroundColor Red; exit 1 }
function Check($text) { if ($LASTEXITCODE -ne 0) { Fail $text } }
function Write-Text($path, $text) { [IO.File]::WriteAllText($path, $text) } # UTF-8 without a byte order mark
Set-Location -LiteralPath $root
$architecture = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
$architecture = switch ($architecture) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { Fail "HiveOps has no build for $architecture" } }
$running = Get-Process -Name 'hiveops*' -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path.StartsWith((Join-Path $root 'bin') + '\', [StringComparison]::OrdinalIgnoreCase) }
if ($running) { Fail 'HiveOps is running. Close its window first, then run this again.' }

$version = (Select-String -LiteralPath (Join-Path $root 'go.mod') -Pattern '^go (\S+)').Matches[0].Groups[1].Value
$go = ''
$found = Get-Command go.exe -ErrorAction SilentlyContinue
if ($found -and ((& $found.Source env GOVERSION) -match '^go(\d+\.\d+(\.\d+)?)') -and [version]$Matches[1] -ge [version]$version) { $go = $found.Source }
if (-not $go) {
    $tools = Join-Path $root 'bin\build-tools'
    $go = Join-Path $tools "go-$version\go\bin\go.exe"
    if (-not (Test-Path -LiteralPath $go)) {
        Write-Host "Downloading Go $version, which builds HiveOps. It stays in bin\build-tools."
        New-Item -ItemType Directory -Force $tools | Out-Null
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
        $file = "go$version.windows-$architecture.zip"; $zip = Join-Path $tools $file
        Invoke-WebRequest -UseBasicParsing "https://dl.google.com/go/$file" -OutFile $zip
        Invoke-WebRequest -UseBasicParsing "https://dl.google.com/go/$file.sha256" -OutFile "$zip.sha256"
        if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne ([IO.File]::ReadAllText("$zip.sha256")).Trim().Substring(0, 64)) { Fail 'the download of Go is damaged. Run this again.' }
        Write-Host 'Unpacking it.'
        $unpack = Join-Path $tools 'unpack'
        if (Test-Path -LiteralPath $unpack) { Remove-Item -LiteralPath $unpack -Recurse -Force }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::ExtractToDirectory($zip, $unpack)
        Move-Item -LiteralPath $unpack -Destination (Join-Path $tools "go-$version")
        Remove-Item -LiteralPath $zip, "$zip.sha256"
    }
}
Write-Host 'Building HiveOps. The first time takes a few minutes.'
$new = Join-Path $root 'bin\hiveops-new.exe'
$env:CGO_ENABLED = '0'
# When Go's download site refuses a file, it comes from the project itself.
if (-not $env:GOPROXY) { $env:GOPROXY = 'https://proxy.golang.org|direct' }
& $go build -trimpath -buildvcs=false -ldflags='-s -w' -o $new ./cmd/hiveops
Check 'HiveOps could not be built'

$installed = (Test-Path -LiteralPath $config) -and (Test-Path -LiteralPath $program)
if ($installed -and (Get-FileHash -LiteralPath $new).Hash -eq (Get-FileHash -LiteralPath $program).Hash) {
    Remove-Item -LiteralPath $new
    Write-Host 'This version is installed already.'
} elseif ($installed) {
    Write-Host 'Updating.'
    $stamp = Get-Date -Format 'yyyyMMdd-HHmmss'; $backups = Join-Path $root 'backups'
    New-Item -ItemType Directory -Force $backups | Out-Null
    if ((Get-Content -Raw -LiteralPath $config | ConvertFrom-Json).database_provider -in $null, 'sqlite') {
        & $program --backup-sqlite (Join-Path $backups "database-$stamp")
        Check 'the backup failed, so nothing was changed'
    } else { Write-Host 'HiveOps backs up only SQLite. Back up your database with its own tools before you start the new version.' -ForegroundColor Yellow }
    & $new --check-config
    Check 'the new version does not accept hiveops.json, so the old one stays'
    Copy-Item -LiteralPath $program -Destination (Join-Path $backups "hiveops-$stamp.exe")
    Move-Item -Force -LiteralPath $new -Destination $program
    Write-Host "Updated. The old program and a backup of the database are in $backups."
} else {
    Move-Item -Force -LiteralPath $new -Destination $program
    if (-not (Test-Path -LiteralPath $config)) {
        $text = [IO.File]::ReadAllText((Join-Path $root 'hiveops.example.json')).Replace('127.0.0.1:8080', "127.0.0.1:$Port")
        if (Test-Path -LiteralPath data\hiveops.db) {
            Write-Host 'Using the data that is here already.'
        } else {
            New-Item -ItemType Directory -Force data\private | Out-Null
            if (-not (Test-Path -LiteralPath data\private\credentials.key)) { & $program --generate-credential-key data/private/credentials.key; Check 'the key for stored passwords could not be created' }
        }
        $lines = ''
        if (Test-Path -LiteralPath data\private\credentials.key) { $lines += "  `"credential_key_file`": `"./data/private/credentials.key`",`n" }
        if (-not (Test-Path -LiteralPath log-sources.json)) { Write-Text (Join-Path $root 'log-sources.json') "{`n  `"sources`": [`n  ]`n}`n" }
        $lines += "  `"log_sources_file`": `"./log-sources.json`",`n"
        Write-Text $config $text.Replace('  "shadow"', $lines + '  "shadow"')
    }
    & $program --check-config
    Check 'hiveops.json is not valid'
}
$settings = Get-Content -Raw -LiteralPath $config | ConvertFrom-Json
$address = 'http://' + $(if ($settings.listen) { $settings.listen } else { '127.0.0.1:8080' })
# Without a password this changes nothing. It says so when an owner exists.
$ErrorActionPreference = 'Continue'
$answer = '' | & $program --setup-admin --username admin 2>&1 | Out-String
$ErrorActionPreference = 'Stop'
if ($answer -notmatch 'already exists') {
    Write-Host "`nYour owner account for the website."
    $made = $false
    foreach ($try in 1..3) {
        $name = Read-Host 'Username [admin]'
        if (-not $name) { $name = 'admin' }
        & $program --setup-admin --username $name
        if ($LASTEXITCODE -eq 0) { $made = $true; break }
    }
    if (-not $made) { Fail 'the account could not be created. Run this again.' }
}
if ($StartWithWindows) {
    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Startup')) 'HiveOps.lnk'))
    $shortcut.TargetPath = $program; $shortcut.WorkingDirectory = $root; $shortcut.WindowStyle = 7; $shortcut.Save()
    Write-Host 'HiveOps will start when you sign in to Windows. Delete the shortcut HiveOps in shell:startup to stop that.'
}
Write-Host "`nHiveOps is installed. New installations are in shadow mode: HiveOps only watches your game servers.`n"
Write-Host "  Open it here:         $address"
Write-Host "  Follow game logs:     add your servers on the website, then their logs to log-sources.json"
Write-Host "  Start it later:       run bin\hiveops.exe from this folder"
Write-Host "  Update:               git pull, then .\install.cmd"
if ($NoStart) { exit 0 }
Start-Process -FilePath $program -WorkingDirectory $root
foreach ($i in 1..60) { & $program --healthcheck 2>$null; if ($LASTEXITCODE -eq 0) { break }; Start-Sleep 1 }
if ($LASTEXITCODE -ne 0) { Fail 'HiveOps did not start. Run bin\hiveops.exe from this folder to see why.' }
Start-Process $address
