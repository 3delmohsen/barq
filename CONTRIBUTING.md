# Working on Barq

Problems and ideas are welcome as [issues](https://github.com/3delmohsen/barq/issues), in Arabic or English. For anything bigger than a small fix, please open one before you write the code.

## What you need

- Windows 11, with PowerShell and the WebView2 runtime that comes with it
- [Go](https://go.dev/dl/) 1.27 or later
- [Node.js](https://nodejs.org) 24 or later
- For a release build, two files from one [yt-dlp release](https://github.com/yt-dlp/yt-dlp/releases): `yt-dlp_win.zip` and `SHA2-256SUMS`. Put them into `%USERPROFILE%\barq-tools\yt-dlp`, or set `BARQ_TOOLS` to another folder that holds `yt-dlp`.
- For `Barq-Setup.exe`, [Inno Setup](https://jrsoftware.org/isinfo.php) 7 in `%USERPROFILE%\barq-tools\inno\7.1.1`. Without it you still get the program and the ZIP file.

Then, once:

```powershell
cd frontend; npm ci
```

## Build and try

| | |
|---|---|
| `powershell -ExecutionPolicy Bypass -File scripts\build.ps1` | the release, in `dist\Barq`, and its setup `dist\Barq-Setup.exe` |
| `cd frontend; npm run dev` | the interface alone in a browser, with a simulated program |
| `go test ./...` | the tests. They use servers on your own PC, not the internet |
| `go run ./cmd/bench` | the speed against one connection |

A copy that you try out should not touch the Barq you use every day: set `BARQ_DATA` to an empty folder first. It then keeps its list there and does not register itself with your browsers.

## Where things are

| | |
|---|---|
| `internal/engine` | splitting, connections, continuing, sign-in |
| `internal/hls`, `internal/sites`, `internal/bt` | video streams, video sites through yt-dlp, torrents |
| `internal/manager` | the list, the queue, settings |
| `internal/update` | signed updates |
| `scripts/installer.iss`, `setup_windows.go` | the setup, and what Barq does when it is installed or removed |
| `app.go`, `main.go` | what the window can ask for |
| `frontend` | the window |
| `extension`, `cmd/barq-host` | the browser extension, and the helper that it talks to |
| `brand`, `cmd/mkicon` | the logo, and the program that draws the icons from it |

## Style

Go code is formatted with `gofmt`. Text that a person reads exists in Arabic and English, in `frontend/src/lib/i18n.svelte.ts` and `extension/_locales`. A change to how files are downloaded comes with a test.

By sending a change you agree that it is published under the project's license, the GPL, version 3.
