# rdl

**A download manager for people who outgrew theirs.**

Downloads that survive network drops, crashes and reboots, check themselves
when they finish, and can be started from the terminal, a browser, your phone
or an AI agent. Built for Windows and Linux.

![The rdl web UI](docs/tasks/04c-ui-motion/screenshots/desktop-light.png)

---

## Why it exists

I'm a power user. Every download manager I tried was missing something I
needed: resume that actually works, a checksum check, remote control, or
handling for Git and Hugging Face links.

The breaking point was a train ride. I wanted my home PC to fetch about 30 GB of
AI models. Nothing I had could do that from my phone, so I asked an AI agent.
It worked, but the agent spent most of its effort babysitting: restarting
scripts after drops, checking file sizes, polling progress.

rdl is the tool I wanted instead: **one download manager that replaces the
rest**, and that I can trust with a 30 GB file on a bad connection.

## What you get

| | |
|---|---|
| **Resume that never corrupts** | Survives Wi-Fi drops, power cuts and reboots. Resumes only when the server proves the file is unchanged; otherwise it restarts and tells you why. |
| **Knows what a link is before downloading** | The real file type, the size, whether resume will work, and what's inside: ZIP contents, model tensors, web-folder files, repository files. It warns about a `.jpg` that is really a program. |
| **Smart resume** | Choose what happens when a server can't resume: keep and verify (ratchet), never re-download (for data plans), or all-or-nothing. Expired temporary link? `rdl relink` continues from a new one. |
| **Verified files** | Checks the SHA-256 automatically. When the server publishes the hash (Hugging Face does), `rdl get` picks it up by itself. |
| **Knows where it goes** | Suggests up to 5 folders, learned from where you saved files from the same site or of the same kind, each with its reason. Enter takes the best guess; `rdl move` fixes a mistake and teaches it. Your save folders and the folders pinned in **File Explorer** or your **Linux file manager** are always offered. |
| **Git links** | Paste a GitHub, GitLab or Codeberg repository link: it's cloned with your Git, if installed. |
| **Hugging Face and GitHub links just work** | Paste the file link (`.../resolve/main/model.safetensors`) like any other download, or just click it in the browser: the extension hands it to rdl. |
| **Browser extension** | Chrome, Edge, Brave and Firefox: click a download as usual and rdl takes it over, shows what it is and suggests the folder. On GitHub, **Download with rdl** next to **Code** clones the repository. No port is opened (native messaging). [docs/BROWSER.md](docs/BROWSER.md) |
| **Safe by default** | Never runs what it downloads. Never fetches from your private network. Never writes outside your chosen folders. |
| **Runs in the background** | `rdl serve` keeps downloading with no window open and starts at login (`rdl serve --install`). Every `rdl` command, and your AI agent, then controls that one service: pause, cancel or add jobs from any terminal. |
| **Web UI, also on your phone** | `rdl web open` and the service's UI opens in your browser: live progress with moving stripes, add a link (it shows what the link is, then suggests the folder), pause, move; every button explains itself. Colours are easy to change ([THEMING.md](docs/THEMING.md)). From a phone through Tailscale with a password. Locked down: local only by default, strict CSP, CSRF and Host checks. [Screenshots and video](docs/tasks/04c-ui-motion/) |
| **Telegram bot** | On a train? Send a link to your own bot and the PC at home downloads it: it shows what the link is, suggests the folder with buttons, and edits one progress message until ✅ SHA-256 OK. No open port, no tunnel; only phones you paired at the PC with a one-time code. [docs/TELEGRAM.md](docs/TELEGRAM.md) |
| **AI agents (MCP)** | `rdl mcp` lets Claude Code or any MCP agent download a whole model set in 3 calls (add_batch → wait → list), verified, without babysitting. With `rdl serve` running, downloads continue after the agent closes. [docs/MCP.md](docs/MCP.md) |
| **Sleep or shut down when done** | Start a big model set at night, set **When done: Shut down** (web UI, Telegram `/whendone`, or `rdl when-done shutdown`), and the PC sleeps, hibernates or shuts down once every download is finished. A countdown (60 s) with a big Cancel button comes first, on every screen and in Telegram. Owner only. [Screenshots](docs/tasks/09-power/) |
| **Same on Windows and Linux** | One small binary with no dependencies. Keeps the PC awake while downloading. |

## Download

Windows, Linux and macOS builds and the browser extension are on the
[Releases page](https://github.com/LintLabBuild/Lint-RDL/releases). Which
file to pick: [docs/INSTALL.md](docs/INSTALL.md#download). Setting up the web
UI, phone access, Telegram, MCP, torrents and more:
[docs/SETUP.md](docs/SETUP.md).

Found a bug? [Report it](https://github.com/LintLabBuild/Lint-RDL/issues/new/choose).

## Quick start

```sh
rdl setup                          # creates the config, uses your Downloads folder
rdl probe <url>                    # what is this link?
rdl get <url>                      # show it, pick a folder, download
```

Interrupted? Run the same `rdl get` again and it carries on where it stopped.

```sh
rdl get https://github.com/comfyanonymous/ComfyUI               # clone a repository
rdl get https://example.com/files/ --all --to "@AI Models"      # every file in a web folder
rdl get https://huggingface.co/Comfy-Org/Wan_2.2_ComfyUI_Repackaged/resolve/main/split_files/vae/wan2.2_vae.safetensors --to models/vae
rdl add <url> && rdl run           # queue now, download later
rdl serve --install                # or: download in the background, started at login
```

All commands: [docs/USAGE.md](docs/USAGE.md)

## What it downloads

**If a browser would save it as a file, rdl can download it.** rdl is not built
for piracy:

- **Streaming services** (YouTube, Netflix, Spotify, Hotstar...) and stream
  playlists (`.m3u8`, `.mpd`) are refused. They offer playback, not files.
- **Web pages** (login pages, social posts) are refused as "not a file". Use the
  direct file link.
- **Torrents** go to **your own** torrent client (qBittorrent, Transmission or
  aria2), only if you turn that on at the PC (`rdl torrent setup`); rdl has no
  BitTorrent engine, doesn't search for torrents and lists no sites. You are
  responsible for what you download. See [TORRENTS.md](docs/TORRENTS.md).
- **MEGA** is not supported yet: its files are encrypted on the server and only
  your browser can decrypt them.

## Roadmap

| | Status |
|---|---|
| Core: engine, probe, CLI, safety policies, Git, favorites, inspection | ✅ done |
| Background service with a local API (`rdl serve`), start at login | ✅ done |
| Web UI served by the service, phone access over Tailscale | ✅ done |
| Sleep / hibernate / shut down when done | ✅ done; real power actions to test on a PC |
| Browser extension: send downloads from Chrome, Edge, Brave or Firefox to rdl | ✅ done ([#1](https://github.com/LintLabBuild/Lint-RDL/issues/1)) |
| Faster downloads: parallel connections, Wi-Fi + Ethernet + hotspot together ([NETWORK.md](docs/NETWORK.md)) | ✅ done, multi-network to test on a PC ([#2](https://github.com/LintLabBuild/Lint-RDL/issues/2)); mirrors later |
| Bring your own torrent client (qBittorrent, Transmission, aria2; [TORRENTS.md](docs/TORRENTS.md)) | ✅ done, to test with real clients ([#4](https://github.com/LintLabBuild/Lint-RDL/issues/4)); Deluge later |
| AI agents via MCP (`rdl mcp`, [MCP.md](docs/MCP.md)) | ✅ done |
| Telegram bot ([TELEGRAM.md](docs/TELEGRAM.md)) | ✅ done |
| Releases for Windows, Linux, macOS | ✅ v0.1.0 (unsigned pre-release) |
| Set everything up from the web UI ([SETUP.md](docs/SETUP.md#not-in-the-ui-yet)) | planned |
| Signed binaries, desktop app with tray | planned |
| More chat apps (Discord, Slack, Matrix) | planned |

Missing something? [Suggest a feature](https://github.com/LintLabBuild/Lint-RDL/issues/new/choose).

## Build

Go 1.24+, standard library only.

```sh
go build -trimpath -o rdl ./cmd/rdl                              # Linux
GOOS=windows go build -trimpath -o rdl.exe ./cmd/rdl             # Windows
go test -race ./...
```

## Docs

[Install](docs/INSTALL.md) ·
[Setup](docs/SETUP.md) ·
[Usage](docs/USAGE.md) ·
[Config](docs/CONFIG.md) ·
[Security model](docs/THREATS.md) ·
[Reporting vulnerabilities](docs/SECURITY.md) ·
[Browser extension](docs/BROWSER.md) ·
[Telegram bot](docs/TELEGRAM.md) ·
[Torrents](docs/TORRENTS.md) ·
[AI agents (MCP)](docs/MCP.md) ·
[Remote access](docs/TUNNELS.md) ·
[Writing adapters](docs/ADAPTERS.md) ·
[Full design spec](docs/SPEC.md)

## License

MIT
