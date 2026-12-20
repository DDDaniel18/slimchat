# SlimChat vs. WhatsApp Desktop

Measured on 2026-12-20 on one Windows 11 machine, with **the same account**
linked in both apps. The WhatsApp version was the Microsoft Store app
2.2649.103.0. Memory is the private working set of the whole process tree (the
app plus its WebView2 processes), measured with `tools/compare.ps1`. CPU is the
processor time the tree used during a 60-second window.

## Resource use

| Measurement | WhatsApp Desktop | SlimChat | Difference |
|---|---|---|---|
| Download / install size | 307 MB | 19.6 MB (one exe) | ~16× smaller |
| Data on disk | 235 MB | 135 MB (database 98 MB, WebView cache 36 MB, media 1 MB) | ~1.7× smaller |
| Time until the window appears (first launch) | 2.4 s | 0.4 s | ~6× faster |
| Memory, window open, just after start | 520 MB (10 s) → 1,100 MB (60 s) | 93–113 MB | ~10× less |
| Memory, window open, idle (settled) | 1,156 MB | 91 MB | ~13× less |
| CPU while catching up after launch | 40–90 CPU-seconds per minute (up to ~1.5 cores) for over 10 min | under 1 CPU-second per minute | — |
| CPU, window open, idle (settled) | 1.1 CPU-seconds per minute | 0.01–0.6 CPU-seconds per minute | 2–100× less |
| Memory, window closed (running in the background) | 421 MB | 19.6 MB | ~21× less |
| CPU, window closed | 7.3 CPU-seconds per minute | 0 | — |
| Processes, window closed | 10 | 1 | the WebView is shut down |

Why the gap is so large: both apps use WebView2. WhatsApp keeps its whole web
app running and loaded, even with the window closed. SlimChat keeps only a
small Go engine. Its page is built from plain DOM, draws only the rows on
screen, and is destroyed when the window closes.

## Features

✅ = supported · ➖ = partly · ❌ = not supported

| Feature | WhatsApp Desktop | SlimChat |
|---|---|---|
| Link by QR code | ✅ | ✅ |
| Chat list, search chats | ✅ | ✅ |
| Search messages in one chat / all chats | ✅ | ✅ |
| Text, replies, quoted jump | ✅ | ✅ |
| Reactions | ✅ | ✅ |
| Edit (15 min), delete for everyone, delete for me | ✅ | ✅ |
| Forward | ✅ (several chats at once) | ➖ (one chat at a time) |
| @mentions shown as names | ✅ | ✅ |
| Mention someone while typing (@ picker) | ✅ | ❌ |
| Emoji picker | ✅ | ✅ (smaller set) |
| Stickers: view | ✅ | ✅ |
| Stickers / GIFs: send | ✅ | ❌ |
| Photos, videos, files: view and download | ✅ | ✅ (downloaded when first opened) |
| Send photos and files (button, drag and drop, paste) | ✅ | ✅ |
| Voice notes: play / record | ✅ | ✅ |
| Voice note waveform and playback speed | ✅ | ❌ (plain player) |
| Polls: view and vote | ✅ | ✅ |
| Polls: create | ✅ | ❌ |
| Locations, contacts, events, group invites | ✅ | ✅ (view) |
| Link previews | ✅ | ❌ (links are clickable) |
| Typing / recording indicator, online, last seen | ✅ | ✅ |
| Read receipts (ticks) and read sync with the phone | ✅ | ✅ |
| Profile pictures | ✅ | ✅ |
| Contact / group info, participant list | ✅ | ✅ (view only) |
| Group admin actions, create groups | ✅ | ❌ |
| Pin, mute, archive, mark unread | ✅ | ✅ (mute is forever only) |
| Archived chats | ✅ | ✅ |
| Chat folders / filters (Unread, Groups…) | ✅ | ❌ |
| Starred messages | ✅ | ❌ |
| Date separators | ✅ | ✅ |
| Notifications | ✅ | ✅ (Windows balloon; muted chats stay quiet) |
| Voice and video calls | ✅ | ❌ (by design: too heavy) |
| Status / Stories | ✅ | ❌ (by design) |
| Channels, Communities | ✅ | ❌ (hidden) |
| Meta AI | ✅ | ❌ (hidden) |
| Disappearing messages, view once | ✅ | ➖ (received ones are shown; cannot set or send) |
| Light / dark theme | ✅ | ✅ (follows Windows) |
| Payments, business catalog | ✅ | ❌ (business messages shown as text) |

## Bottom line

SlimChat covers everyday chatting: reading, writing, media, voice notes,
reactions, edits, search and notifications. It uses about **13× less memory
with the window open** and **about 21× less with the window closed**. It
starts about 6× faster and takes about 16× less space to install.

It leaves out on purpose what costs the most to keep running: calls, Status,
Channels and AI. The other gaps (sending stickers, creating polls, starred
messages, chat folders, link previews) are possible later.

## How to repeat

```powershell
# start the app, wait until it has settled, then:
powershell -File tools/compare.ps1 -Name WhatsApp.Root -Seconds 60
powershell -File tools/compare.ps1 -Name SlimChat -Seconds 60
```
