# Setting rdl up

Every feature is set up from a **terminal** (Command Prompt / PowerShell on
Windows) with `rdl` commands. The web UI is for **using** rdl (adding,
pausing, folders, when-done) and only has a few settings; it can't set up the
features below yet. A setup page in the UI is planned (see "Not in the UI
yet" at the end).

Each step takes a minute or two and can be done later; only step 1 is needed
to start downloading.

| # | What | Command(s) | In the web UI? | Details |
|---|---|---|---|---|
| 1 | **First run**: config + save folder | `rdl setup` (or `rdl setup D:\Downloads`) | No | [INSTALL.md](INSTALL.md) |
| 2 | More save folders, blocked folders | `rdl roots add <folder>`, `rdl deny add <folder>`; your file-manager favorites are picked up on their own | Browsing and creating folders: yes. Adding save folders: no | [USAGE.md](USAGE.md) |
| 3 | **Background service**, start at login | `rdl serve --install` | No | [INSTALL.md](INSTALL.md#autostart) |
| 4 | **Web UI** on this PC | `rdl config set web.enabled true`, restart the service, then `rdl web open` | — | [USAGE.md](USAGE.md) |
| 5 | Web UI on your **phone (Tailscale)** | `rdl web password`, then `tailscale serve --bg --https=443 http://127.0.0.1:8765` and `rdl config set web.hosts "[<pc>.<tailnet>.ts.net]"` | No | [TUNNELS.md](TUNNELS.md) |
| 6 | **Browser extension** | `rdl browser install`, then load the extension zip from the release | No | [BROWSER.md](BROWSER.md) |
| 7 | **Telegram bot** | make a bot with @BotFather, `rdl telegram setup` (paste token), restart the service, `rdl pair telegram` and send the `/pair` code to the bot | No | [TELEGRAM.md](TELEGRAM.md) |
| 8 | **AI agents (MCP)** | `rdl mcp --print-config`; Claude Code: `claude mcp add rdl -- <path to rdl> mcp` | No | [MCP.md](MCP.md) |
| 9 | **Torrents** via qBittorrent / Transmission / aria2 | turn on the client's Web UI / RPC, then `rdl torrent setup` | No | [TORRENTS.md](TORRENTS.md) |
| 10 | **Faster downloads**: parallel connections, Wi-Fi + Ethernet together | `rdl net list`, `rdl config set segments_per_file 4`, `rdl config set interfaces auto` | No | [NETWORK.md](NETWORK.md) |
| 11 | Sleep / shut down when done | — | **Yes**: sidebar "When done" or Settings | [USAGE.md](USAGE.md) |
| 12 | Accent colour | — | **Yes**: Settings | [THEMING.md](THEMING.md) |

Settings changed with `rdl config set` need a service restart
(`rdl serve --stop`, then `rdl serve`, or `systemctl --user restart rdl`),
except the web password and Telegram pairing, which work at once.
`rdl config show` prints the whole config; [CONFIG.md](CONFIG.md) lists every
key.

## Why setup isn't in the UI yet

Most of these steps handle secrets (bot token, torrent password, web
password) or change the PC (autostart, browser registration). The web UI can
be opened from a phone through a tunnel, so those actions were kept to the
terminal at the PC, where only the owner is. A UI setup page has to keep that
rule: owner only, and secrets typed in, never shown back.

## Not in the UI yet

Planned for a Settings → Setup page (owner only):
- status of each feature at a glance (on/off, connected, paired accounts);
- Telegram: paste token, show a pairing code, list and remove paired accounts;
- torrent client: pick client, address, password, "test connection";
- network: segments per file, which adapters to use;
- save folders: add and remove;
- web password and the Tailscale host name;
- MCP: copy the config snippet.

Autostart and browser registration stay in the terminal (`rdl serve
--install`, `rdl browser install`) because they write to the OS.
