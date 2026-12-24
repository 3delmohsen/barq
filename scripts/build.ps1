# Builds the release into dist\Barq, and makes dist\Barq-Setup.exe and
# dist\Barq-<version>.zip out of it
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
. "$PSScriptRoot\env.ps1"
$out = "$root\dist\Barq"
function Test-Exit { if ($LASTEXITCODE) { throw "failed with exit code $LASTEXITCODE" } }

Push-Location "$root\frontend"
try { npx.cmd --no-install vite build; Test-Exit } finally { Pop-Location }

Push-Location $root
try {
    $version = [regex]::Match([IO.File]::ReadAllText("$root\main.go"), 'version = "([^"]+)"').Groups[1].Value
    if ([IO.File]::ReadAllText("$root\extension\manifest.json") -notmatch ('"version": "' + [regex]::Escape($version) + '"')) { throw "extension\manifest.json does not say $version" }
    go run ./cmd/mkicon ; Test-Exit # icons, and the version inside Barq.exe
    New-Item -ItemType Directory -Force $out | Out-Null
    go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -H windowsgui" -o "$out\Barq.exe" . ; Test-Exit
    go build -trimpath -buildvcs=false -ldflags="-w -s" -o "$out\barq-host.exe" ./cmd/barq-host ; Test-Exit
    if (Test-Path "$out\extension") { Remove-Item "$out\extension" -Recurse -Force }
    Copy-Item "$root\extension" $out -Recurse
    Copy-Item "$PSScriptRoot\README.txt" $out -Force
    Copy-Item "$root\LICENSE" "$out\LICENSE.txt" -Force
    # yt-dlp comes from its official releases, together with the list of checksums.
    # The unpacked edition: the single file unpacks itself at every start, which takes seconds.
    Add-Type -AssemblyName System.IO.Compression, System.IO.Compression.FileSystem
    $want = [regex]::Match([IO.File]::ReadAllText("$tools\yt-dlp\SHA2-256SUMS"), '(?m)^([0-9a-f]{64})\s+\*?yt-dlp_win\.zip\s*$').Groups[1].Value
    if (-not $want -or (Get-FileHash "$tools\yt-dlp\yt-dlp_win.zip" -Algorithm SHA256).Hash -ne $want) { throw "yt-dlp_win.zip does not match its checksum" }
    if (Test-Path "$out\yt-dlp") { Remove-Item "$out\yt-dlp" -Recurse -Force }
    [IO.Compression.ZipFile]::ExtractToDirectory("$tools\yt-dlp\yt-dlp_win.zip", "$out\yt-dlp")
    $page = (([IO.File]::ReadAllText("$root\build\publish.json") | ConvertFrom-Json).updates -split '/releases/')[0]
    $text = New-Object Text.StringBuilder "Barq is free software under the GNU General Public License, version 3 (LICENSE.txt).`r`n$(if ($page) { "Source code: $page`r`n" })`r`nIt uses the following open source software.`r`n"
    $parts = @(go list -tags production -deps -f '{{with .Module}}{{if .Dir}}{{.Path}}|{{.Dir}}{{end}}{{end}}' . ./cmd/barq-host | Sort-Object -Unique | Where-Object { $_ -notlike 'barq|*' })
    $parts += "Svelte|$root\frontend\node_modules\svelte", "Go|$(go env GOROOT)"
    foreach ($p in $parts) {
        $name, $dir = $p -split '\|', 2
        $file = Get-ChildItem $dir -File | Where-Object Name -match '^(LICEN[SC]E|COPYING)' | Select-Object -First 1
        if (-not $file) { throw "no license file for $name" }
        [void]$text.Append("`r`n===== $name =====`r`n`r`n" + [IO.File]::ReadAllText($file.FullName))
    }
    [void]$text.Append("`r`n===== yt-dlp =====`r`n`r`nA separate program that Barq starts to read video pages. The folder yt-dlp holds the unchanged files of the official release.`r`nIts own code is in the public domain (Unlicense). The program also contains other parts and is, as a whole, under the`r`nGNU General Public License, version 3 or later.`r`nSource code: https://github.com/yt-dlp/yt-dlp`r`nLicenses of its parts: yt-dlp\_internal\THIRD_PARTY_LICENSES.txt`r`n")
    [IO.File]::WriteAllText("$out\licenses.txt", $text.ToString())
    # If Barq is open, Go moves its file to Barq.exe~, which stays until it is closed.
    Get-ChildItem $out -Filter '*.exe~' | ForEach-Object { try { Remove-Item -LiteralPath $_.FullName -ErrorAction Stop } catch { Write-Host "$($_.TargetObject) is still in use" } }
    # Up to 0.4.0 yt-dlp was a single file here. A Barq of that time which is still open needs it.
    $single = "$out\yt-dlp.exe"
    if ((Test-Path $single) -and -not (Test-Path "$out\*.exe~")) { Remove-Item -LiteralPath $single }
    # What an update adds next to Barq.exe has to be known to the uninstaller.
    $known = [IO.File]::ReadAllText("$root\setup_windows.go")
    foreach ($f in Get-ChildItem $out -Force | Where-Object { $_.Name -notlike '*~' -and $_.Name -notlike '.barq-*' -and $_.FullName -ne $single }) {
        if (-not $known.Contains("""$($f.Name)""")) { throw "$($f.Name) is missing in the list 'packed' in setup_windows.go" }
    }
    $pack = "$root\dist\Barq-$version.zip"
    if (Test-Path $pack) { Remove-Item $pack }
    $zip = [IO.Compression.ZipFile]::Open($pack, 'Create')
    try {
        foreach ($f in Get-ChildItem $out -Recurse -File | Where-Object { $_.Name -notlike '*~' -and $_.FullName -ne $single -and $_.FullName -notlike "$out\.barq-*" }) {
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $f.FullName, 'Barq/' + $f.FullName.Substring($out.Length + 1).Replace('\', '/'), 'Optimal')
        }
    } finally { $zip.Dispose() }
    $setup = "$root\dist\Barq-Setup.exe"
    if (Test-Path $setup) { Remove-Item $setup }
    $inno = Get-ChildItem "$tools\inno\7*\ISCC.exe" -ErrorAction SilentlyContinue | Sort-Object { $_.VersionInfo.FileVersionRaw } | Select-Object -Last 1
    if ($inno) {
        & $inno.FullName /Q "/DVersion=$version" "/DPage=$page" "$PSScriptRoot\installer.iss" ; Test-Exit
    } else { Write-Host "no Barq-Setup.exe: Inno Setup 7 is not in $tools\inno" }
    Get-Item "$out\Barq.exe", $pack, "$root\dist\Barq-Setup*.exe" | Select-Object Name, Length
} finally { Pop-Location }