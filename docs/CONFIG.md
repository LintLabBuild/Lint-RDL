# Config

Location: `%APPDATA%\rdl\config.yaml` on Windows, `$XDG_CONFIG_HOME/rdl/config.yaml`
(usually `~/.config/rdl/config.yaml`) elsewhere. Override it with `RDL_CONFIG`.
`rdl config path` prints the path in use.

The file uses a strict YAML subset: `key: value`, lists (`- item` or `[a, b]`),
and one level of sections. Unknown keys are errors. Only edit it at the PC; no
remote interface can change it.

| Key | Default | Meaning |
|---|---|---|
| `roots` | `[]` | Save folders (absolute). Downloads can only be written inside these. |
| `deny` | `[]` | Folders forbidden even inside a root |
| `default_root` | first root | Where `--to` is relative to, and the default destination |
| `disk_min_free_gb` | `10` | Safety margin that must stay free on the drive |
| `max_parallel_jobs` | `3` | Concurrent downloads (1–32) |
| `segments_per_file` | `1` | Connections per download (1–16). Above 1, downloads use parallel segments when the server allows it ([NETWORK.md](NETWORK.md)). `rdl get/add --segments N` sets it per job. |
| `segment_hosts` | (none) | Per-host override, a section of `host: N` lines (subdomains included), e.g. `huggingface.co: 4`. Wins over `segments_per_file`. Edit the file to change it. |
| `max_connections_per_host` | `4` | Connections to one host across all jobs (1–32) |
| `interfaces` | `off` | Network adapters for segmented downloads: `off` (the OS routes), `auto` (every up adapter with a default route; no VPNs, and nothing while a VPN is up), or a list like `[Ethernet, Wi-Fi]` from `rdl net list` (VPNs only this way). See [NETWORK.md](NETWORK.md). |
| `metered` | `avoid` | `avoid`: `auto` skips adapters that look metered (phone tethering, mobile broadband). `allow`: use them. |
| `mptcp` | `false` | Linux Multipath TCP on every connection. Only helps when the server supports MPTCP; falls back to TCP otherwise. |
| `speed_limit` | `off` | Global cap, e.g. `5MB/s` |
| `browse_show_files` | `false` | Whether remote `ls` shows file names (the CLI always does) |
| `block_extensions` | `warn` | `off` / `warn` / `block` for executable types (`.exe`, `.msi`, `.ps1`, `.lnk`, ...) |
| `allow_private` | `[]` | Private IPs or CIDRs allowed as download sources |
| `domain_allowlist` | `[]` | If non-empty, only these domains (and their subdomains) |
| `blocked_sites` | `[]` | Extra sites to refuse. Streaming services are always refused (`policy.StreamingSites`). |
| `favorite_folders` | `true` | Offer folders pinned in Windows File Explorer Quick access, or in GTK (GNOME Files, Nautilus, Nemo, Thunar) or KDE (Dolphin) bookmarks, as save folders. Drive roots, the home folder and its parents, hidden folders and system folders are skipped. |
| `git_hosts` | `[github.com, gitlab.com, codeberg.org, bitbucket.org, git.sr.ht, gitea.com]` | Hosts whose repository links are cloned with Git |
| `git_full_history` | `false` | `false`: shallow clone (latest commit). `true`: full history. |
| `proxy` | `''` | rdl's own HTTP(S) proxy. System proxy settings are always ignored. |
| `resume_mode` | `auto` | What to do when a server can't resume: `auto` (= `ratchet`), `ratchet`, `missing-only`, `restart`. See [USAGE](USAGE.md#when-the-server-cant-resume). |
| `chunk_mb` | `8` | fsync and journal interval |
| `stall_seconds` | `120` | Reconnect after this long without data |
| `low_speed_bytes` / `low_speed_seconds` | `0` / `60` | Reconnect if slower than this for that long (0 = off) |
| `max_mkdir_depth` | `8` | Folder depth limit for `mkdir` |
| `retry_after_cap_seconds` | `3600` | Upper bound for a server's `Retry-After` |
| `web.enabled` | `false` | Serve the web UI from `rdl serve` ([USAGE](USAGE.md#web-ui)). Restart the service after changing any `web.*` key. |
| `web.bind` | `127.0.0.1:8765` | Where the web UI listens (`host:port`). Anything but a loopback address (e.g. a Tailscale `100.x` address, or `0.0.0.0`) is **refused without a remote access password**. Prefer `127.0.0.1` plus a tunnel ([TUNNELS.md](TUNNELS.md)). |
| `web.hosts` | `[]` | Extra host names the web UI answers to, e.g. `[rdl.tail1234.ts.net]` for a tunnel. The bind host, `localhost`, `127.0.0.1` and `::1` always work; any other `Host` is refused (DNS-rebinding defence). Plain names only: no scheme, port or path. Set with `rdl config set web.hosts "[rdl.tail1234.ts.net]"`. |
| `telegram.enabled` | `false` | Start the Telegram bot in `rdl serve` ([TELEGRAM.md](TELEGRAM.md)); `rdl telegram setup` sets it. The token is never in this file |
| `telegram.allow_groups` | `false` | Answer paired users in group chats too (off: group chats are ignored) |
| `telegram.notify_owner_all` | `false` | Paired owners get a message for every finished or failed job, not only their own |
| `torrent.client` | `none` | `none`, `qbittorrent`, `transmission` or `aria2`: the client magnet links and `.torrent` files are handed to ([TORRENTS.md](TORRENTS.md)). `rdl torrent setup` sets it |
| `torrent.url` | `''` | The client's address; empty = its usual local one (`http://127.0.0.1:8080`, `:9091/transmission/rpc`, `:6800/jsonrpc`). Must be loopback unless `allow_remote_client` |
| `torrent.user` | `''` | User name for qBittorrent or Transmission. The password is never in this file |
| `torrent.remote` | `false` | `true` lets Telegram, web, MCP and browser users add torrents; otherwise only the owner at the PC's command line can |
| `torrent.allow_remote_client` | `false` | `true` allows a client address on another computer (still `http`/`https` only) |
| `power.countdown_seconds` | `60` | Seconds between "the PC will sleep / shut down" and doing it; Cancel works until zero ([USAGE.md](USAGE.md#power-sleep-hibernate-or-shut-down-when-done)) |
| `power.agent_can_power` | `false` | `true` lets AI agents (MCP) use `when_done` and `cancel_power` (never "power now"). Telegram and browser users can never power off |

The **remote access password** is never in this file: `rdl web password` stores a
salted PBKDF2-SHA256 hash (600 000 rounds) in `web-password` (`0600`) in the
config folder.

The **Telegram bot token** is never in this file either: `rdl telegram setup`
stores it in `telegram-token` (`0600`) in the config folder, encrypted for
your Windows account with DPAPI on Windows. Paired Telegram accounts are in
`telegram-paired.json` (`0600`) in the state folder.

The **torrent client's password or RPC secret** is never in this file:
`rdl torrent setup` stores it in `torrent-secret` (`0600`) in the config
folder; `rdl torrent disable` deletes it.

State (journal, audit log, lock) lives in `%LOCALAPPDATA%\rdl` or
`~/.local/state/rdl`; `RDL_STATE_DIR` overrides it. Partial files live in a
hidden `.rdl` folder inside each save folder.
