# Tells Barq where its new versions come from. Its owner runs this, once:
#   scripts\publish-setup.ps1 -GitHub https://github.com/NAME/barq
# and later, when the stores have given the extension its ids:
#   scripts\publish-setup.ps1 -ChromeId abcdefghijklmnopabcdefghijklmnop
# After it, build again: only a Barq that was built after this knows about it.
#
# The first run makes a key. Whoever has that file can give every Barq another
# program, and without it nobody can: keep a copy on another disk, and never
# upload it anywhere.
param(
    [string]$GitHub,
    [string]$ChromeId,
    [string]$EdgeId,
    [string]$KeyFile,
    [string]$Config
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
. "$PSScriptRoot\env.ps1"
if (-not $KeyFile) { $KeyFile = "$tools\publish-key.txt" }
if (-not $Config) { $Config = "$root\build\publish.json" }
$now = [IO.File]::ReadAllText($Config) | ConvertFrom-Json

if ($GitHub) {
    if ($GitHub -notmatch '^https://github\.com/([A-Za-z0-9-]+)/([\w.-]+?)(\.git)?/?$') { throw "write it like this: https://github.com/NAME/barq" }
    $now.updates = "https://github.com/$($Matches[1])/$($Matches[2])/releases/latest/download"
    $new = -not (Test-Path $KeyFile)
    Push-Location $root
    try { $key = go run ./cmd/publish key $KeyFile } finally { Pop-Location }
    if ($LASTEXITCODE -or -not $key) { throw 'the key could not be made' }
    if ($now.key -and $now.key -ne $key) { throw "Barq was built with another key. If that key is lost, nobody's Barq can be updated any more, and they have to download it again. To accept that, empty ""key"" in $Config first." }
    $now.key = "$key"
    # The README, the website and the rest link to the project's page.
    $owner, $name = $Matches[1], $Matches[2]
    foreach ($f in Get-ChildItem "$root\*.md", "$root\docs\*.html" | Where-Object Name -ne 'PLAN.md') {
        $old = [IO.File]::ReadAllText($f.FullName)
        $text = $old.Replace('https://github.com/NAME/barq', "https://github.com/$owner/$name").Replace('https://NAME.github.io/barq', "https://$($owner.ToLower()).github.io/$name")
        if ($text -cne $old) { [IO.File]::WriteAllText($f.FullName, $text); Write-Host "Address written into $($f.Name)" }
    }
    if ($new) { Write-Host "A new key was made: $KeyFile`nKeep a copy of it on another disk, and never upload it." }
}
foreach ($x in @('chrome', $ChromeId), @('edge', $EdgeId)) {
    if (-not $x[1]) { continue }
    if ($x[1] -cnotmatch '^[a-p]{32}$') { throw "$($x[1]) is not the id of an extension" }
    $now.($x[0]) = $x[1]
}
$text = "{`n" + ((@('updates', 'key', 'chrome', 'edge') | ForEach-Object { "  ""$_"": ""$($now.$_)""" }) -join ",`n") + "`n}`n"
[IO.File]::WriteAllText($Config, $text)
Write-Host $text
Write-Host 'Now run scripts\build.ps1 and then scripts\publish.ps1'
