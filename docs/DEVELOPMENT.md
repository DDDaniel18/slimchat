# Development notes

A guide for picking SlimChat up again: how it is built, how to test it, what is
done, and what is left.

## The one rule: stay light

Memory comes first. The budget is **150 MB with the window open and 40 MB in the
tray**. Measure after every change with `tools/memtree.ps1` (it prints
`TOTAL_MB`). Recent measurements: 92–113 MB open, about 20 MB in the tray.

Where the memory goes: the Go engine is about 20 MB, and WebView2 is about
75 MB once a window is shown. That is why a rewrite in C would gain little. If
the open window must get much smaller, the next step is a native Win32 /
DirectWrite UI in place of WebView2.

What keeps it light:
- The WebView is destroyed when the window hides to the tray.
- The message pane is a virtual list: only the rows on screen exist
  (`ui/lib/vlist.js`).
- The chat list builds 40 rows at a time and grows as it scrolls. Profile
  pictures pushed memory to 158 MB before this.
- Media downloads only when it is first viewed, and is cached on disk
  (`%LOCALAPPDATA%\SlimChat\media`, named by sha256).
- Profile pictures are cached in `%LOCALAPPDATA%\SlimChat\avatars` and fetched
  at most two at a time. A picture is re-checked after 3 days; "no picture" is
  re-checked after 1 day.
- Expensive features that must keep running (calls, Status) are left out on
  purpose.

Compared with WhatsApp Desktop on the same account, SlimChat uses about 13×
less memory with the window open and about 21× less with it closed. See
[COMPARISON.md](COMPARISON.md) for both tables.

## Layout

| Path | What it is |
|------|------------|
| `main.go` | Wiring: store, engine, local HTTP server, shell, tray, notifications |
| `demo.go` | `--demo` mode: fake chats and a fake engine, for UI work without an account |
| `internal/engine` | whatsmeow client: events → store → UI events; sending; actions |
| `internal/store` | SQLite (modernc, pure Go). Migrations in `schema.go` (append only) |
| `internal/bridge` | JS ↔ Go bindings (`api_*`), the UI event sink, the HTTP routes for media, upload and avatars |
| `internal/shell` | WebView2 window, tray, Windows balloon notifications, window icon |
| `internal/opus` | WebM → Ogg Opus remux for voice notes (pure Go) |
| `internal/model` | Shared types (Chat, Message, Info…) |
| `ui/` | Plain JS modules, no framework. `lib/render.js` builds DOM; `app.js` holds state and handlers |
| `tools/` | Dev scripts (see below) |

### How data flows

- **Engine → UI:** the engine calls `sink.Emit(name, payload)`, and the page
  receives it in `window.slim.emit` → `handlers[name]` in `app.js`. Events
  include: `chat`, `chats`, `msg`, `status`, `removed`, `typing`, `presence`,
  `info`, `toast`, `qr`, `conn`.
- **UI → engine:** `window.api_*` functions bound in `bridge.go`. Slow calls
  run in the background, and errors come back as a `toast`.
- **Files** go over a loopback HTTP server whose paths start with a random
  token: `media?chat=&id=` (with Range support), `upload` (a streamed POST;
  `voice=1` makes it a voice note), and `avatar?jid=[&big=1]`.

### Security choices

- Text is never inserted as HTML. `render.js` uses `textContent` and text
  nodes only, and the tests check this.
- Links open only if they are http or https (`safeURL`).
- Only whitelisted file types open directly. Anything else is shown in
  Explorer instead. Downloaded files get a Mark of the Web.

## Build, run, test

```sh
CGO_ENABLED=0 go build -ldflags "-s -w -H windowsgui" -o SlimChat.exe .
./SlimChat.exe            # real account
./SlimChat.exe --demo     # sample data, no account

go test ./...
cd ui && node --test test/render.test.mjs test/vlist.test.mjs
```

Driving the demo window from scripts:

```sh
export SLIMCHAT_BROWSER_ARGS="--disable-features=msSmartScreenProtection,msEdgeEnhanceTextContrast --disable-background-networking --renderer-process-limit=1 --disable-gpu-shader-disk-cache --disable-gpu --remote-debugging-port=9333"
./SlimChat-dev.exe --demo &
powershell -File tools/front.ps1               # screenshots hang if the window is covered
node tools/cdp.mjs eval "<js expression>"      # app.js is a module: there is no global `state`
node tools/cdp.mjs shot out.png
powershell -File tools/memtree.ps1
```

## whatsmeow facts learned the hard way

- When I read a chat on my phone, the receipt arrives as Type `read` with
  `IsFromMe=true`. It does not arrive as `read-self`.
- Presence is sent as available only while the window is open, and as
  unavailable in the tray (as WhatsApp Desktop does). Without this, the phone
  keeps sending push notifications.
- Mute values are stored as the mute end time: `-1` means forever and `0`
  means not muted.
- Delete for me is an app-state mutation with index
  `deleteMessageForMe, chat, id, fromMe, sender` and version 3. whatsmeow has
  no builder for it (see `deleteForMePatch`).
- Messages forwarded with media reuse the original upload, so nothing is
  downloaded or uploaded again.
- Some group messages fail with "no sender key". Most recover on retry; the
  rest are lost.

## Done

Pairing by QR · chat list with search · paged history · read sync with the phone
· text, replies, reactions, edits (15 min), delete for everyone (~60 h), delete
for me (synced) · forward · @mentions resolved to names · clickable links · emoji
picker with recents · photos, stickers, videos, round videos, voice notes, audio,
files (view, play, open) · send photos/files (📎, drag and drop, paste) · record
voice notes · polls (results and voting), locations, contacts, events, group
invites, business messages · typing / recording indicator, online, last seen ·
profile pictures and an info panel (contact or group, with participants) · chat
menu: pin, mute, archive, mark unread (synced), Archived section · date chips ·
search inside a chat (Ctrl+F) and across all chats (main search box, ~50 ms on
a real database) with jump to old messages · a clear message
instead of "Connecting…" when the account is banned, the client is outdated or
the link was opened elsewhere · the log rotates past 2 MB · notifications (muted
and archived chats stay quiet) · tray · light and dark theme.

## Not yet confirmed on a real account

These were tested in demo mode and unit tests only:
- Delete for me, and the chat actions (pin, mute, archive, unread), reaching
  the phone.
- Sending photos, files and voice notes from a real account.

## Ideas for later

- Starred messages
- Link previews when sending; sending stickers
- Retry for media whose download link expired (old history photos stay as
  placeholders)
- Group admin actions; creating groups
- Waveform for voice notes; thumbnails when sending video
- The exe has no file icon in Explorer: the icon is set at run time only,
  because adding a resource needs `rsrc`
- One launch showed no window (could not reproduce)
