<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/logo-en-on-dark.svg">
    <img src="brand/logo-en-on-light.svg" alt="Barq" width="250">
  </picture>
</p>

<p align="center">
  A fast, free download manager for Windows.<br>
  <a href="https://github.com/3delmohsen/barq/releases/latest/download/Barq-Setup.exe"><b>Download</b></a> &nbsp;
  <a href="https://3delmohsen.github.io/barq/en.html">Website</a> &nbsp;
  <a href="README.ar.md">العربية</a>
</p>

<p align="center">
  <a href="https://github.com/3delmohsen/barq/releases/latest"><img src="https://img.shields.io/github/v/release/3delmohsen/barq?label=release&color=f5b81c" alt="Newest release"></a>
  <a href="https://github.com/3delmohsen/barq/actions/workflows/check.yml"><img src="https://github.com/3delmohsen/barq/actions/workflows/check.yml/badge.svg?branch=main" alt="Automatic check"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0-46577a" alt="License: GPL-3.0"></a>
  <img src="https://img.shields.io/badge/Windows-11%20x64-46577a" alt="Windows 11, 64 bit">
</p>

![Barq's window with three files downloading at the same time](docs/images/en-window.png)

Barq (برق, Arabic for *lightning*) fetches a file over several connections, continues it after an interruption, and takes downloads, videos and torrents from your browser. It speaks Arabic and English, has a light and a dark look, and shows no ads.

## What it does

- **Files.** Splits a file while it downloads: a connection that runs out of work takes half of the largest part that is left. It adds connections only as long as the speed goes up. HTTP, HTTPS and FTP.
- **Continues.** After a lost connection, a restart, or a link that has expired: give it a fresh link and it goes on from the same place.
- **Browser.** An extension for Chrome and Edge hands downloads over and puts a button on videos: choose the quality in the page and the download starts. If Barq doesn't take a file, the browser keeps it.
- **Video.** HLS and DASH streams without protection, and YouTube and similar sites with the help of [yt-dlp](https://github.com/yt-dlp/yt-dlp), including playlists.
- **Torrents.** Magnet links and torrent files. You pick the files inside.
- **Phone.** Scan a code and follow the list from your phone, on the same network.
- **The rest.** Queues, schedules, speed limits, collecting the files of a whole site, proxies and PAC files, Basic, Digest, NTLM and Negotiate sign-in, checksums.

## When it is faster, and when it isn't

One connection against Barq, with a server on the same PC (`go run ./cmd/bench`):

| Server | One connection | Barq |
|---|---|---|
| 5 MB/s for each connection, 100 MB | 20.1 s | 2.3 s |
| 5 MB/s for each connection, at most 4 of them, 60 MB | 12.0 – 12.1 s | 3.2 – 3.3 s |
| Cuts every connection after 20 MB, 100 MB | fails | 0.5 – 0.7 s |
| No limit, 400 MB | 1.2 – 2.2 s | 1.3 – 1.8 s |
| No limit, 1500 MB | 4.4 – 8.2 s | 7.6 – 9.4 s |

If one connection already fills your line, there is nothing to gain. On a line far above 1 Gbit/s, one connection can even be ahead.

## Install

1. Download [Barq-Setup.exe](https://github.com/3delmohsen/barq/releases/latest/download/Barq-Setup.exe) and open it. It isn't signed with a paid certificate, so Windows may warn you: choose **More info**, then **Run anyway**. It installs for your account only and needs no administrator.
2. Open Barq from the Start menu.
3. In Barq's settings, the **Browser** page shows how to connect Chrome or Edge.

To use Barq without installing it, unpack [Barq-windows-x64.zip](https://github.com/3delmohsen/barq/releases/latest/download/Barq-windows-x64.zip) somewhere permanent and open `Barq.exe` there.

It is made and tested on Windows 11, 64 bit. Two things are optional and have to be on your PC already: [ffmpeg](https://ffmpeg.org), which joins videos that come with separate sound (most high qualities), and [Node.js](https://nodejs.org) or [Deno](https://deno.com), without which YouTube offers fewer qualities.

Barq asks GitHub once a day whether there is a newer version and only tells you. Every update is signed, and Barq refuses one that isn't. You can turn the question off.

## What it doesn't do

It doesn't download protected (DRM) video or live streams. Download only what you have the right to download.

## Build it yourself

[CONTRIBUTING.md](CONTRIBUTING.md) lists what you need. After that it is one command:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
```

The engine is written in Go, the window is [Wails](https://wails.io) with WebView2, and the interface is Svelte.

## License

The code is under the [GNU General Public License, version 3](LICENSE). The name and the logo are not part of that: please give a changed version its own name and icon ([more](brand/README.md)). Barq is built on the work of others; `licenses.txt` in every release names all of it.

[What changed](CHANGELOG.md) in every version, [how to help](CONTRIBUTING.md), [privacy](PRIVACY.md), and [how to report a security problem](SECURITY.md).
