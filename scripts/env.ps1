# Dot-source this first: . .\scripts\env.ps1
# What the build needs lies in one removable folder. A Go in there, with its
# caches, is used before the one that is installed.
$tools = if ($env:BARQ_TOOLS) { $env:BARQ_TOOLS } else { Join-Path $env:USERPROFILE 'barq-tools' }
if (Test-Path "$tools\go\bin\go.exe") {
    $env:GOROOT  = "$tools\go"
    $env:GOPATH  = "$tools\gopath"
    $env:GOCACHE = "$tools\gocache"
    $env:PATH    = "$tools\go\bin;$env:PATH"
}
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
$ProjectRoot     = Split-Path -Parent $PSScriptRoot