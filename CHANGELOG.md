# Changes

The newest version is on top. In Barq, the new things of a version are also shown before you install it.

## 0.8.0, 24 December 2026

- The button on a video shows its qualities right there in the page. Choose one and the download starts, without opening the window of Barq. "More options in Barq" is still the way to the window. A page with many videos, like a playlist, opens the window as before.
- When a site takes Barq for a robot, Barq says so and offers to try again. It used to say that the video is only for people who are signed in.
- Fixed: for a moment, a download that continues after a pause could show a wrong progress.

## 0.7.0, 24 December 2026

- `Barq-Setup.exe` installs Barq, in Arabic or English and without an administrator. It puts Barq into the Start menu and into Windows' list of installed programs. The ZIP file is still there for those who don't want to install anything.
- Removing Barq in Windows' settings also takes back what it told Windows and the browsers. You choose whether your list and settings stay.
- If Barq is open during the setup, it closes by itself, and its downloads go on with the next start.
- Fixed: "Start with Windows" went on starting the old copy after Barq had moved to another folder.
- Fixed: quitting could take more than ten seconds if a download finished at that very moment.

## 0.6.0, 24 December 2026

The first public version.

- Barq has its own drawn logo and name, in the program, the browser extension and on the phone page.
- About Barq links to the source code, to the page for reporting problems, to the privacy page and to the licenses.
- A website and this project page.

Below is what the versions before it brought. They were not published.

## 0.5.0

- Barq tells you about a new version and installs it with one click. If that is interrupted, the old version comes back whole. Every version has to be signed.
- The extension also exists for Firefox. Mozilla has yet to sign it, so it isn't in the release.
- Sign-in with Negotiate for company networks, with Extended Protection.

## 0.4.1

- Pages of video sites are read faster: 7.1 instead of 10.3 seconds for a YouTube page on the PC where it was measured.
- Fixed: closing the search for a video left a temporary folder behind.

## 0.4.0

- Windows can open magnet links and torrent files with Barq. It is off until you turn it on, and turning it off puts everything back.
- Sign-in with NTLM, with a name and password that you type, never with those of Windows.

## 0.3.1

- Fixed: deleting two unfinished copies of the same torrent left the files of one of them on the disk.

## 0.3.0

- Videos from YouTube and similar sites in every quality, sound only, and playlists, with yt-dlp.
- Torrents: magnet links and torrent files, with a choice of the files inside.
- HTTP/3 as an option. It is off, because it was slower in every measurement.

## 0.2.0

- DASH videos without protection, with a choice of quality.
- FTP, with the same splitting and continuing.
- Sign-in with Basic and Digest. Passwords are stored encrypted.
- PAC files, the files of a whole site, and following the list from a phone.

## 0.1.0

- Splitting files while they download, continuing after an interruption, several sources for one file, speed limits, checksums.
- Queues, schedules, categories, many links at once.
- The extension for Chrome and Edge, and HLS videos without protection.
- Arabic and English, light and dark.
