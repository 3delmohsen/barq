# Puts the source of dist\source and the version of dist\upload\github on GitHub,
# as the account that GitHub CLI (gh) is signed in with. For the maintainer:
#   scripts\upload.ps1 -Message "What changed"             the source only
#   scripts\upload.ps1 -Message "Barq 0.6.0" -Release      the source and the version
# Run scripts\build.ps1, scripts\publish.ps1 and scripts\export-source.ps1 first.
# There is no git here: the files go through GitHub's API as one commit, and every
# one of them is compared with what GitHub has afterwards.
param(
    [Parameter(Mandatory)][string]$Message,
    [switch]$Release
)
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$OutputEncoding = New-Object Text.UTF8Encoding $false
$root = Split-Path $PSScriptRoot
. "$PSScriptRoot\env.ps1"
$gh = @(Get-ChildItem "$tools\gh\*\bin\gh.exe" -ErrorAction SilentlyContinue | Sort-Object FullName | ForEach-Object FullName)[-1]
if (-not $gh) { $gh = (Get-Command gh -ErrorAction Stop).Source }
if ([IO.File]::ReadAllText("$root\build\publish.json") -notmatch 'https://github\.com/([^/"]+)/([^/"]+)/releases/') { throw 'the address of the project is not known: scripts\publish-setup.ps1' }
$repo = "$($Matches[1])/$($Matches[2])"
$utf8 = New-Object Text.UTF8Encoding $false, $true
$temp = [IO.Path]::GetTempFileName()

function Invoke-GitHub([string]$Method, [string]$Path, $Body) {
    $more = @()
    if ($Body) { [IO.File]::WriteAllText($temp, ($Body | ConvertTo-Json -Depth 6 -Compress), $utf8); $more = '--input', $temp }
    $answer = & $gh api -X $Method $Path @more
    if ($LASTEXITCODE) { throw "GitHub refused $Method $Path $answer" }
    $answer | Out-String | ConvertFrom-Json
}

# The name that git gives a file: it tells whether GitHub already has exactly this one.
$sha1 = [Security.Cryptography.SHA1]::Create()
function Get-GitName([byte[]]$Bytes) {
    $head = [Text.Encoding]::ASCII.GetBytes("blob $($Bytes.Length)`0")
    [BitConverter]::ToString($sha1.ComputeHash([byte[]]($head + $Bytes))).Replace('-', '').ToLower()
}

try {
    # The commit shows the account's address at GitHub, never a real mailbox.
    $me = Invoke-GitHub GET user
    $who = @{ name = $me.login; email = "$($me.id)+$($me.login)@users.noreply.github.com" }

    $files = [ordered]@{}
    foreach ($part in Get-ChildItem "$root\dist\source" -Directory) {
        foreach ($f in Get-ChildItem $part.FullName -Recurse -File -Force) {
            $files[$f.FullName.Substring($part.FullName.Length + 1).Replace('\', '/')] = $f.FullName
        }
    }
    if ($files.Count -lt 50) { throw 'dist\source is missing: scripts\export-source.ps1' }

    # GitHub has no trees and commits in an empty project, so the license goes first.
    $ErrorActionPreference = 'Continue' # an empty project answers with an error
    $main = & $gh api "repos/$repo/git/ref/heads/main" 2>$null | Out-String
    $empty = $LASTEXITCODE
    $ErrorActionPreference = 'Stop'
    if ($empty) {
        $license = [Convert]::ToBase64String([IO.File]::ReadAllBytes($files['LICENSE']))
        [void](Invoke-GitHub PUT "repos/$repo/contents/LICENSE" @{ message = 'Add the license'; content = $license; branch = 'main'; author = $who; committer = $who })
        $main = & $gh api "repos/$repo/git/ref/heads/main" | Out-String
        if ($LASTEXITCODE) { throw 'the first commit did not arrive' }
    }
    $parent = ($main | ConvertFrom-Json).object.sha
    $there = @{}
    foreach ($e in (Invoke-GitHub GET "repos/$repo/git/trees/${parent}?recursive=1").tree) { if ($e.type -eq 'blob') { $there[$e.path] = $e.sha } }

    # The whole tree is written anew, so what is gone here is gone there.
    $names = @{}
    $sent = 0
    $entries = foreach ($path in $files.Keys) {
        $bytes = [IO.File]::ReadAllBytes($files[$path])
        $names[$path] = Get-GitName $bytes
        $entry = @{ path = $path; mode = '100644'; type = 'blob' }
        if ($there[$path] -eq $names[$path]) { $entry.sha = $names[$path] }
        else {
            $sent++
            $text = $null
            if ([Array]::IndexOf($bytes, [byte]0) -lt 0) { try { $text = $utf8.GetString($bytes) } catch { $text = $null } }
            if ($null -ne $text) { $entry.content = $text }
            else { $entry.sha = (Invoke-GitHub POST "repos/$repo/git/blobs" @{ content = [Convert]::ToBase64String($bytes); encoding = 'base64' }).sha }
        }
        $entry
    }
    $gone = @($there.Keys | Where-Object { -not $names.ContainsKey($_) })
    if ($sent -or $gone.Count) {
        $tree = Invoke-GitHub POST "repos/$repo/git/trees" @{ tree = @($entries) }
        $commit = Invoke-GitHub POST "repos/$repo/git/commits" @{ message = $Message; tree = $tree.sha; parents = @($parent); author = $who; committer = $who }
        $now = @{}
        foreach ($e in (Invoke-GitHub GET "repos/$repo/git/trees/$($commit.sha)?recursive=1").tree) { if ($e.type -eq 'blob') { $now[$e.path] = $e.sha } }
        $wrong = @($names.Keys | Where-Object { $now[$_] -ne $names[$_] })
        if ($wrong.Count -or $now.Count -ne $names.Count) { throw "these files arrived changed, so nothing was published: $($wrong -join ', ')" }
        [void](Invoke-GitHub PATCH "repos/$repo/git/refs/heads/main" @{ sha = $commit.sha })
        "$sent files sent, $($gone.Count) removed, all $($names.Count) are the same on GitHub: https://github.com/$repo/commit/$($commit.sha)"
    } else { 'GitHub already has exactly this source' }

    if ($Release) {
        $dir = "$root\dist\upload\github"
        $info = [IO.File]::ReadAllText("$dir\update.json") | ConvertFrom-Json
        $data = $info.data | ConvertFrom-Json
        $notes = [regex]::Match([IO.File]::ReadAllText("$root\CHANGELOG.md"), "(?ms)^## $([regex]::Escape($data.version))\b[^\n]*\n(.*?)(?=^## |^Below is |\z)").Groups[1].Value.Trim()
        $at = "https://github.com/$repo/releases/download/v$($data.version)"
        $sum = (Get-FileHash "$dir\Barq-Setup.exe").Hash.ToLower()
        $how = @(
            "**Windows 11, 64 bit:** download [Barq-Setup.exe]($at/Barq-Setup.exe) and open it."
            "To use Barq without installing it, unpack [$($data.file)]($at/$($data.file)) somewhere permanent and open ``Barq.exe`` there. ``update.json`` is for Barq itself."
            "| SHA-256 | |`n|---|---|`n| ``Barq-Setup.exe`` | ``$sum`` |`n| ``$($data.file)`` | ``$($data.sha256)`` |"
        ) -join "`n`n"
        [IO.File]::WriteAllText($temp, "<div dir=""rtl"">`n`n$($data.notes.ar)`n`n</div>`n`n$notes`n`n$how`n", $utf8)
        & $gh release create "v$($data.version)" "$dir\Barq-Setup.exe" "$dir\$($data.file)" "$dir\update.json" --repo $repo --target main --title "Barq $($data.version)" --notes-file $temp --latest
        if ($LASTEXITCODE) { throw 'the version could not be published' }
    }
} finally { Remove-Item $temp -ErrorAction SilentlyContinue }
