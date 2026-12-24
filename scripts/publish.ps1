# Prepares what is uploaded for a new version, in dist\upload. It uploads nothing.
#   github\   the setup, the package and its signed update.json, for a release on GitHub
#   barq-firefox-<version>.zip  for Mozilla
#   barq-chrome-<version>.zip   for the stores of Chrome and Edge
param([string]$KeyFile)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
. "$PSScriptRoot\env.ps1"
if (-not $KeyFile) { $KeyFile = "$tools\publish-key.txt" }
$out = "$root\dist\upload"
$version = [regex]::Match([IO.File]::ReadAllText("$root\main.go"), 'version = "([^"]+)"').Groups[1].Value
if (Test-Path $out) { Remove-Item $out -Recurse -Force }
Push-Location $root
try {
    go run ./cmd/editions $out
    if ($LASTEXITCODE) { throw 'the extension could not be packed' }
    $config = [IO.File]::ReadAllText("$root\build\publish.json") | ConvertFrom-Json
    if ($config.updates) {
        $package = "$root\dist\Barq-$version.zip"
        if (-not (Test-Path $package)) { throw "$package is missing: run scripts\build.ps1 first" }
        # What is handed out must know where the version after it will come from.
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $zip = [IO.Compression.ZipFile]::OpenRead($package)
        try {
            $in = $zip.GetEntry('Barq/Barq.exe').Open(); $mem = New-Object IO.MemoryStream; $in.CopyTo($mem); $in.Dispose()
        } finally { $zip.Dispose() }
        if (-not [Text.Encoding]::ASCII.GetString($mem.ToArray()).Contains($config.key)) { throw 'this package was built before scripts\publish-setup.ps1: run scripts\build.ps1 again' }
        $setup = Get-Item "$root\dist\Barq-Setup.exe" -ErrorAction SilentlyContinue
        if (-not $setup -or $setup.VersionInfo.FileVersion.Trim() -ne "$version.0" -or $setup.LastWriteTime -lt (Get-Item $package).LastWriteTime) { throw "dist\Barq-Setup.exe is missing or old: run scripts\build.ps1 again, with Inno Setup 7 in $tools\inno" }
        go run ./cmd/publish sign $KeyFile $package "$out\github"
        if ($LASTEXITCODE) { throw 'the update could not be signed' }
        Copy-Item $setup.FullName "$out\github"
        $page = $config.updates -replace '/releases/latest/download$', '/releases/new'
        Write-Host "Make a release with the tag v$version on $page and give it the three files of $out\github: scripts\upload.ps1 -Release does it"
    } else {
        Write-Host 'Updates are not set up, so there is nothing for GitHub yet: scripts\publish-setup.ps1'
    }
    Get-ChildItem $out -Recurse -File | Select-Object Length, FullName | Format-Table -AutoSize
} finally { Pop-Location }
