#requires -Version 7.0
param([Parameter(Mandatory)][string]$Archive,[switch]$ReplaceExisting)
$ErrorActionPreference='Stop'
$projectRoot=Split-Path -Parent $PSScriptRoot
$destination=[IO.Path]::GetFullPath((Join-Path $projectRoot 'web/public/map-gallery'))
$catalog=Get-Content -Raw -LiteralPath (Join-Path $projectRoot 'web/maps/catalog.json')|ConvertFrom-Json
$expected=@($catalog.artwork|Sort-Object -Unique)
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip=[IO.Compression.ZipFile]::OpenRead((Resolve-Path -LiteralPath $Archive).Path)
try{
    if($zip.Entries.Count -gt 256){throw 'Map archive has too many entries.'}
    $files=@{};$total=0
    foreach($entry in $zip.Entries){
        if($entry.FullName -in @('map-gallery/','Maps/') -and $entry.Length -eq 0){continue}
        if($entry.FullName -match '^map-gallery/([a-z0-9-]+\.jpg)$'){$name=$Matches[1]}
        elseif($entry.FullName -match '^Maps/art_([a-z0-9_]+)\.jpg$'){
            $mapID=$Matches[1];$mapping=@($catalog|Where-Object id -eq $mapID)
            if($mapping.Count -ne 1){throw ('Map artwork has no catalog identifier: '+$mapID)}
            $name=$mapping[0].artwork
        }else{throw ('Unsupported map archive path: '+$entry.FullName)}
        if($files.ContainsKey($name) -or $entry.Length -lt 3 -or $entry.Length -gt 8MB){throw 'Duplicate or oversized map image.'}
        if($expected -notcontains $name){throw ('Map artwork has no catalog mapping: '+$name)}
        $stream=$entry.Open();$memory=[IO.MemoryStream]::new()
        try{ $buffer=[byte[]]::new(8192);$length=0;while(($n=$stream.Read($buffer,0,$buffer.Length)) -gt 0){$length+=$n;if($length -gt 8MB){throw 'Map image exceeds its size limit.'};$memory.Write($buffer,0,$n)};$body=$memory.ToArray() }finally{$stream.Dispose();$memory.Dispose()}
        if($body.Length -ne $entry.Length -or $body[0] -ne 255 -or $body[1] -ne 216 -or $body[2] -ne 255){throw 'Invalid JPEG image in map archive.'}
        $total+=$body.Length;if($total -gt 64MB){throw 'Map archive exceeds its total size limit.'};$files[$name]=$body
    }
    foreach($name in $expected){if(-not $files.ContainsKey($name)){throw ('Missing map image: '+$name)}}
    # Validate all paths and existing files before writing any new images.
    foreach($name in $files.Keys){$target=Join-Path $destination $name;if(Test-Path -LiteralPath $target){$existing=[IO.File]::ReadAllBytes($target);if(-not $ReplaceExisting -and [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($existing)) -ne [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($files[$name]))){throw ('Existing map image differs; preserved: '+$name)}}}
    New-Item -ItemType Directory -Path $destination -Force|Out-Null
    $imported=0
    foreach($name in $files.Keys){$target=Join-Path $destination $name;if((Test-Path -LiteralPath $target) -and -not $ReplaceExisting){continue};$mode=if($ReplaceExisting){[IO.FileMode]::Create}else{[IO.FileMode]::CreateNew};$output=[IO.File]::Open($target,$mode,[IO.FileAccess]::Write,[IO.FileShare]::None);try{$output.Write($files[$name]);$imported++}finally{$output.Dispose()}}
    [pscustomobject]@{Result='PASS';Images=$files.Count;Imported=$imported;Bytes=$total;CatalogEntries=$catalog.Count;Destination=$destination}|ConvertTo-Json
}finally{$zip.Dispose()}
