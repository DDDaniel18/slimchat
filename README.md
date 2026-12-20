<p align="center"><img src="assets/logo-256.png" width="128" alt="SlimChat logo"></p>

<h1 align="center">SlimChat</h1>

A lightweight WhatsApp client for Windows: a small Go program that links to
your account as a "linked device", with its UI drawn by the system WebView2
(no bundled browser).

> **Unofficial.** SlimChat is not affiliated with or endorsed by WhatsApp or
> Meta. It uses the reverse-engineered multi-device protocol through
> [whatsmeow](https://github.com/tulir/whatsmeow). Using unofficial clients is
> against WhatsApp's terms and can get a number banned. Use at your own risk.

## Goals

- **Low memory.** The whole process tree (including `msedgewebview2.exe`)
  stays under 150 MB with the window open. Closing the window to the tray
  destroys the WebView, which leaves about 20 MB.
- **Fast start.** Under a second to a usable chat list.
- **Correct right-to-left text.** Hebrew, Arabic and mixed lines render
  properly.

## Compared with WhatsApp Desktop

Measured on the same machine and account:

| | WhatsApp Desktop | SlimChat |
|---|---|---|
| Memory, window open (idle) | 1,156 MB | 91 MB |
| Memory, window closed | 421 MB | 20 MB |
| Install size | 307 MB | 20 MB |
| Window appears after | 2.4 s | 0.4 s |

The full table, with features, is in [docs/COMPARISON.md](docs/COMPARISON.md).

## Features

- Linking by QR code, a chat list with search, and paged history
- Text messages, replies, reactions, edits, forwarding, and delete for
  everyone or just for me
- @mentions shown as names, clickable links, and an emoji picker
- Send photos and files with the button, drag and drop, or paste, and
  record voice notes
- Photos, stickers, videos, voice notes and files. Each file downloads the
  first time you view it and is cached on disk.
- Polls (see results and vote), locations, shared contacts, events and
  group invites
- Typing indicator, online and last seen
- Profile pictures, and an info panel for contacts and groups
- Pin, mute, archive and mark chats unread. These follow the phone.
- Notifications when the window is not in front. Muted chats stay quiet.
- Read state syncs with the phone
- Light and dark theme that follows Windows

## Build

Requires Go 1.23+ on Windows 11. WebView2 is preinstalled. No C compiler is
needed: SQLite is the pure-Go `modernc.org/sqlite`.

```
set CGO_ENABLED=0
go build -ldflags "-s -w -H windowsgui" -o SlimChat.exe .
```

Run `SlimChat.exe --demo` to try the UI with sample chats, without linking
an account.

The logo and icons are drawn by code: `go run ./tools/logo` regenerates
`assets/` and the tray icon.

## Tests

```
go test ./...
cd ui && node --test test/render.test.mjs test/vlist.test.mjs
```

See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for how it is built and what is left.

## Data

Everything stays on your PC in `%LOCALAPPDATA%\SlimChat`: the SQLite
database, the downloaded media and the WebView profile.
