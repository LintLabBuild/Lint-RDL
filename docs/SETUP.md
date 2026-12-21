# Setting rdl up

Each feature can be set up in two places:
- the **Setup** page of the web UI, in a browser **on the PC itself**;
- a **terminal** (Command Prompt / PowerShell on Windows) with `rdl` commands.

Through a tunnel (your phone, Tailscale, Cloudflare...) the Setup page only
shows how rdl is set up; see "The at-the-PC rule" below.

Each step takes a minute or two and can be done later; only step 1 is needed
to start downloading.

| # | What | Command(s) | In the web UI (at the PC)? | Details |
|---|---|---|---|---|
| 1 | **First run**: config + save folder | `rdl setup` (or `rdl setup D:\Downloads`) | No (the web UI needs it first) | [INSTALL.md](INSTALL.md) |
| 2 | More save folders, blocked folders | `rdl roots add <folder>`, `rdl deny add <folder>`; your file-manager favorites are picked up on their own; in the web UI at the PC, **Browse…** walks every drive and folder and can make a new one | **Yes**: Setup → Save folders | [USAGE.md](USAGE.md) |
| 3 | **Background service**, start at login | `rdl serve --install` | **Yes**: Setup → Start at login (button) | [INSTALL.md](INSTALL.md#autostart) |
| 4 | **Web UI** on this PC | `rdl config set web.enabled true`, restart the service, then `rdl web open` | — | [USAGE.md](USAGE.md) |
| 5 | Web UI on your **phone (Tailscale)** | `rdl web password`, then `tailscale serve --bg --https=443 http://127.0.0.1:8765` and `rdl config set web.hosts "[<pc>.<tailnet>.ts.net]"` | **Yes**: Setup → Web & phone access (password, host name, the `tailscale serve` command to copy) | [TUNNELS.md](TUNNELS.md) |
| 6 | **Browser extension** | `rdl browser install`, then load the extension zip from the release | **Yes**: Setup → Browser extension (Register with browsers) | [BROWSER.md](BROWSER.md) |
| 7 | **Telegram bot** | make a bot with @BotFather, `rdl telegram setup` (paste token), restart the service, `rdl pair telegram` and send the `/pair` code to the bot | **Yes**: Setup → Telegram (token, pairing code, paired accounts) | [TELEGRAM.md](TELEGRAM.md) |
| 8 | **AI agents (MCP)** | `rdl mcp --print-config`; Claude Code: `claude mcp add rdl -- <path to rdl> mcp` | **Yes**: Setup → AI agents (copy the snippet) | [MCP.md](MCP.md) |
| 9 | **Torrents** via qBittorrent / Transmission / aria2 | turn on the client's Web UI / RPC, then `rdl torrent setup` | **Yes**: Setup → Torrents (with Test connection) | [TORRENTS.md](TORRENTS.md) |
| 10 | **Faster downloads**: parallel connections, Wi-Fi + Ethernet together | `rdl net list`, `rdl config set segments_per_file 4`, `rdl config set interfaces auto` | **Yes**: Setup → Faster downloads | [NETWORK.md](NETWORK.md) |
| 11 | Sleep / shut down when done | — | **Yes**: sidebar "When done" or Settings (also through a tunnel) | [USAGE.md](USAGE.md) |
| 12 | Accent colour | — | **Yes**: Settings (also through a tunnel) | [THEMING.md](THEMING.md) |

Most settings need a service restart (`rdl serve --stop`, then `rdl serve`,
or `systemctl --user restart rdl`); the Setup page shows a notice when one is
due. The remote access password and Telegram pairing work at once. `rdl config show`
prints the whole config; [CONFIG.md](CONFIG.md) lists every key.

## The at-the-PC rule

Most setup steps handle secrets (bot token, torrent password, remote access password)
or decide where files may be written. So:

- **At the PC** (a browser on this computer, at `localhost` /
  `127.0.0.1`): every Setup section can be changed.
- **Anywhere else** (a tunnel, a proxy, another device, Telegram, an AI
  agent, the browser extension): the Setup page shows only yes/no states and
  counts, with "Change this at the PC". No folders, host names or accounts
  are shown.

The server decides this **for every request**, not the page. Even if someone
signed in through a tunnel sends the exact request the page would send, rdl
refuses it with "This setting can only be changed at the PC" and writes the
attempt to the audit log. Secrets are typed into password fields, sent once,
stored exactly as the CLI stores them, and never shown back. See
[THREATS.md](THREATS.md#web-ui-internalwebui-task-04) and
[tasks/10-setup-page](tasks/10-setup-page/).

**Settings need the PC's own link.** Only a browser opened with `rdl web open`
(or the link `rdl web link` prints, made without `--host`) can change
settings. That link carries a one-time secret that only you, at the PC, can
ask for. A password sign-in, or a link made with `--host`, can look at the
page but not change it, however it reaches rdl (HTTP tunnel, `ssh -L`,
`tailscale serve --tcp`, `ngrok tcp`). Don't share the PC's link.

Start at login and browser registration change the operating system; they
are at-the-PC buttons too (the same as `rdl serve --install` and
`rdl browser install`). Only the very first run (`rdl setup`, which creates
the config the web UI needs) and the web switch itself start from a terminal
or the installer.
