# Collects the source code for GitHub in dist\source. It uploads nothing.
# GitHub's page takes 100 files at a time, so there are parts to drag there one
# after the other. What is private stays here, and the script stops if it finds
# this computer's user name, an address of a mailbox or the signing key.
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
. "$PSScriptRoot\env.ps1"
$out = "$root\dist\source"
if (Test-Path $out) { Remove-Item $out -Recurse -Force }

$parts = @(
    @('internal', 'cmd', 'scripts', '.gitignore', '.gitattributes', '*.go', 'go.mod', 'go.sum', 'rsrc_windows_amd64.syso'),
    @('frontend', 'extension', 'build'),
    @('brand', 'docs', '.github', 'LICENSE', '*.md')
)
$private = 'PLAN.md', 'options.png'
$n = 0
foreach ($part in $parts) {
    $n++
    $to = "$out\part$n"
    foreach ($name in $part) {
        foreach ($item in Get-Item "$root\$name" -Force) {
            $files = if ($item.PSIsContainer) { Get-ChildItem $item.FullName -Recurse -File -Force } else { $item }
            foreach ($f in $files) {
                $path = $f.FullName.Substring($root.Length + 1)
                if ($f.Name -in $private -or $path -match '^frontend\\(node_modules|dist)\\') { continue }
                [void](New-Item -ItemType Directory -Force (Split-Path "$to\$path"))
                Copy-Item -LiteralPath $f.FullName "$to\$path"
            }
        }
    }
}

# The privacy page of the website, as a page of the project.
$html = [IO.File]::ReadAllText("$root\docs\privacy.html")
$md = [regex]::Match($html, '(?s)<main[^>]*>(.*)</main>').Groups[1].Value
$md = $md -replace '<article lang="ar" dir="rtl"[^>]*>', "<div dir=`"rtl`">`n" -replace '(?s)</article>(?=\s*$)', "`n</div>" -replace '</?article>', ''
$md = $md -replace '<h1>(.*?)</h1>', "# `$1`n" -replace '<h2>(.*?)</h2>', "## `$1`n" -replace '<li>(.*?)</li>', '- $1' -replace '</?ul>', '' -replace '<p>(.*?)</p>', "`$1`n" -replace '<a href="([^"]+)">(.*?)</a>', '[$2]($1)' -replace '<code[^>]*>(.*?)</code>', '`$1`'
if ($md -match '<(?!/?div)') { throw 'the privacy page has something that PRIVACY.md cannot show' }
[IO.File]::WriteAllText("$out\part$n\PRIVACY.md", ($md -replace '(\r?\n){3,}', "`n`n").Trim() + "`n")

$bad = @("\\$([regex]::Escape($env:USERNAME))\\", "\b$([regex]::Escape($env:USERNAME))\b", "\b$([regex]::Escape($env:COMPUTERNAME))\b", '[\w.+-]+@(gmail|outlook|hotmail|yahoo|icloud)\.')
if (Test-Path "$tools\publish-key.txt") { $bad += [regex]::Escape([IO.File]::ReadAllText("$tools\publish-key.txt").Trim()) }
# The name of the account on GitHub may contain the user name. It is public in
# the address of the project, so only there it is left out of the search.
$own = '(?!)'
if ([IO.File]::ReadAllText("$root\build\publish.json") -match 'https://github\.com/([^/"]+)/([^/"]+)/releases/') {
    $own = "(?i)https://(github\.com/$([regex]::Escape($Matches[1]))|$([regex]::Escape($Matches[1]))\.github\.io)/$([regex]::Escape($Matches[2]))\b"
}
$latin = [Text.Encoding]::GetEncoding(28591)
foreach ($f in Get-ChildItem $out -Recurse -File -Force) {
    $bytes = $latin.GetString([IO.File]::ReadAllBytes($f.FullName))
    foreach ($text in $bytes, $bytes.Replace("`0", '')) {
        $text = $text -replace $own, ''
        foreach ($b in $bad) { if ($text -match $b) { throw "$($f.FullName) holds something private: $($Matches[0].Substring(0, [Math]::Min(12, $Matches[0].Length)))" } }
    }
    if ($f.Extension -in '.md', '.html' -and $bytes -match '(github\.com/|//)NAME[/.]') { Write-Host "still without the address of the project: $($f.Name) (scripts\publish-setup.ps1 fills it in)" }
}
foreach ($d in Get-ChildItem $out -Directory) {
    $count = @(Get-ChildItem $d.FullName -Recurse -File -Force).Count
    if ($count -gt 100) { throw "$($d.Name) has $count files: divide the parts again" }
    "$($d.Name): $count files"
}