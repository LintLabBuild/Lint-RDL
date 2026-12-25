# Usage

Phase 1 ships the CLI. The same commands will exist in the web UI, Telegram and
MCP (see [SPEC.md §4](SPEC.md#4-the-shared-command-set)).

## Downloading

| Command | What it does |
|---|---|
| `rdl probe <url> [--json]` | Shows what the link is without downloading: the real type (from the first bytes), size, resumability (from a real 1-byte range test), ETag/Last-Modified, a known SHA-256, the file name, **what is inside** (ZIP file list, safetensors summary, web folder files, GitHub repository files), warnings, and a verdict |
| `rdl get <url>... [--to dir] [--name file] [--sha256 hash] [--dup copy] [--all] [-y] [--json]` | Shows the probe first. In a terminal it then asks where to save (up to 5 suggestions with reasons, see [Smart destinations](#smart-destinations)) and asks for confirmation (`-y` skips both). Then it downloads in this window. Ctrl+C, a crash or a reboot are fine: run the same command again and it resumes. |
| `rdl add <url>... [same flags]` | Queues jobs without starting them |
| `rdl add-batch manifest.json` | Queues many. The manifest is `[{"url": "...", "to": "models/vae", "name": "...", "sha256": "...", "size": 123}]` |
| `rdl run [--exit-when-done]` | Processes the queue; picks up jobs added meanwhile with `rdl add` |
| `rdl list [--json]` / `rdl status <id>` | Show jobs |
| `rdl wait [<id>...] [--timeout 30m]` | Runs the queue and blocks until the jobs settle, then prints one summary line |
| `rdl pause|resume|cancel|retry <id>` | Job control. With the background service running it acts on the live jobs; without it, only while no other rdl is running |
| `rdl verify <id>` | Recomputes the SHA-256 of the finished file |
| `rdl retry <id> [--resume-mode m]` | Tries a failed job again, optionally with another resume mode |
| `rdl relink <id> <new-url> [--sha256 h] [--resume-mode m]` | Continues a job from a new link to the same file, e.g. when a temporary link expired. The part already saved is kept. |
| `rdl remove <id>` | Forgets a finished, failed or cancelled job (the file stays) |
| `rdl get/add <url> --segments N` | Downloads over N parallel connections (1–16) when the server allows it. See [Faster downloads](#faster-downloads). |
| `rdl net list [--json]` | Network adapters: addresses, gateway, default route, metered hint, and which ones rdl uses |

`--to` takes:
- an absolute folder inside a save folder or a pinned favorite;
- a path relative to the default save folder (`models/vae`);
- `@Label/sub/folder`, where Label is a save folder or favorite as shown by
  `rdl folders` (e.g. `--to "@AI Models/vae"`).

The folder must already exist; create it with `rdl mkdir`.

### Kinds of links

| Link | What happens |
|---|---|
| A file (`.../model.safetensors`, release assets, `raw.githubusercontent.com`) | Resumable download with a checksum check |
| A web folder ("Index of /...") | `probe` lists the files. `get --all` / `add --all` downloads every file in it (not subfolders). |
| A Git repository (`https://github.com/owner/repo`, `/tree/<branch>`, GitLab, Codeberg, Bitbucket, sourcehut, Gitea) | Cloned with your Git if it's installed (the latest commit by default; `git_full_history: true` gets the full history). An interrupted clone starts over. |
| A "view file" link (`github.com/o/r/blob/main/x`, GitLab `/-/blob/`, Codeberg `/src/`) | Turned into the raw file link and downloaded as a file |
| Streaming services, `.m3u8` / `.mpd` playlists | Refused (playback content, not files) |
| A web page (login page, social post, player page) | Refused as "a web page, not a file"; use the direct file link |
| MEGA | Not supported yet: files are encrypted on the server and only decrypted in the browser |

Exit codes: `0` everything done, `1` a job failed or there was an error, `2` usage
error, `130` interrupted.

## When the server can't resume

Most servers can continue a download where it stopped. Some always send the
file from the start. `resume_mode` (config) or `--resume-mode` (per job)
decides what rdl does then:

| Mode | What happens | Good for |
|---|---|---|
| `auto` (default) | Same as `ratchet` | |
| `ratchet` | Keeps the part already saved. The server re-sends it; rdl reads it **without writing it again**, checks its SHA-256 matches, and continues after it. If it doesn't match, the file changed: restart. Verified bytes are never thrown away, so any later attempt that reaches a server or CDN edge that *can* resume, or a new link (`relink`), continues from the best point. | Unlimited connections |
| `missing-only` | Never downloads the same bytes twice. If the server can't resume, the job stops with the partial file kept. Continue with `rdl relink` (a link that can resume) or `rdl retry <id> --resume-mode ratchet`. | Metered data plans |
| `restart` | All or nothing: wipe the partial file and start again. | Old behaviour |

Note: on a server that can never resume, each attempt still has to get from
the start to the end in one go. The modes decide what is kept and what it
costs, not how often that happens.

### Expired links

Temporary links (signed URLs, expiring shares) can stop working mid-download.
rdl then says the file is no longer at the link, keeps the partial file, and
suggests `rdl relink <id> <new-url>`:
- With a known SHA-256 (`--sha256`, a server that publishes it such as Hugging Face, a manifest), the new link
  only sends the missing bytes, and the final hash proves it was the same file.
- Without one, rdl first checks the saved part against the new link
  (`--resume-mode ratchet` costs that part's bandwidth once).

### Segmented downloads

A segmented download (`--segments N`, `segments_per_file`, `segment_hosts`)
keeps each segment's progress, so it resumes after a crash like any other.
Two differences:
- If the file **changes on the server** (new ETag, date or size), all segments
  stop and the download **restarts from 0** with one connection, whatever the
  resume mode. Pieces of two versions are never mixed.
- If the server **stops answering ranges**, rdl keeps the part that is
  complete from the start and continues with one connection; the resume mode
  above then applies.

## Faster downloads

Parallel segments and several network adapters (Wi-Fi + Ethernet + hotspot)
are off by default. [NETWORK.md](NETWORK.md) explains when they help, how to
set them up on Windows and Linux, and their limits.

## Folders

| Command | |
|---|---|
| `rdl folders` | Lists the save folders and the pinned favorites that can be used |
| `rdl ls [path]` | Lists folders (and files) inside a save folder |
| `rdl mkdir <name> [--in path]` | Creates a folder inside a save folder |
| `rdl disk` | Shows free space per save folder |
| `rdl folders parent [list|add|remove] <folder>` | Marks a parent folder (e.g. `Projects`): its subfolders show as one entry |
| `rdl suggest <url> [name] [--json]` | Prints where rdl would suggest saving this link, and why (nothing is downloaded) |
| `rdl move <id> <folder>` | Moves a finished file into another folder inside the save folders. Never overwrites (`name (1).ext`). rdl learns from the correction. Git repositories are not moved yet. |
| `rdl why <id>` | Says why a download went to its folder (which suggestion was used, or that it was moved) |

## Smart destinations

`rdl get` suggests where a download should go, from the folders you chose
before:

```
Save to:
  1) YouTube/Thumbnails             you saved images from pinterest.com here
  2) Projects ▸ (last: Lint-RDL)    you use this for images
  3) Downloads                      your default folder
  o) Other folder (type a path)
Choose a number, or type a folder path [1]:
```

- **Enter** takes the first suggestion. A number picks another; typing a path
  still works.
- rdl learns only from **your choices**: a folder picked here, a `--to` folder,
  or a `rdl move`. Plain downloads into the default folder teach nothing, and
  AI agents' folders are never learned.
- It looks at three things: the site (`nexusmods.com`), the site plus the
  first folder of the link (`nexusmods.com/skyrimspecialedition`), and the kind
  of file (image, video, audio, document, archive, model, program, code,
  other). Names are never interpreted, so a typo in your folder name doesn't
  matter.
- Recent choices count more (half-life 30 days); a choice not repeated for 60
  days is dropped. Folders that were deleted or are no longer allowed are
  skipped.
- **Parent folders:** after `rdl folders parent add Projects`, everything you
  saved inside `Projects` shows as one entry, `Projects ▸ (last: Lint-RDL)`.
  Picking it lists its subfolders newest first, plus `n) New folder`.
  The default save folder itself can't be a parent (everything would collapse
  into it).
- Made a wrong choice? `rdl move <id> <folder>` moves the file and replaces the
  wrong choice with the right one (same drive only for now).
  `rdl why <id>` explains where a file went.

The choices live in `places.json` in the state folder.

## Background service (`rdl serve`)

`rdl serve` runs the download engine in the background, so downloads don't
depend on a terminal or an agent staying open.

| Command | What it does |
|---|---|
| `rdl serve` | Runs the service in this window (logs to the terminal and to `rdl-service.log` in the state folder). Ctrl+C stops it; unfinished downloads stay in the journal and resume on the next start. |
| `rdl serve status` | Running or not, with its pid, version, start time and job count (exit code 3 when not running) |
| `rdl serve --stop` | Stops the running service cleanly (owner only) |
| `rdl update [--check] [-y]` | Looks at GitHub Releases for a newer rdl, asks, downloads the file for this computer, checks its SHA-256 against the release's `SHA256SUMS.txt` (and that file's signature, `SHA256SUMS.txt.sig`, once rdl has a signing key built in: see [RELEASING.md](RELEASING.md#signed-checksums)) and replaces the program (on Windows the running `rdl.exe` is renamed to `rdl.old.exe` first). Never updates without asking unless `-y`; `--check` only reports (exit code 10 = newer version available). On an installed Windows rdl it also updates the tray app and the desktop app (`rdl-app.exe`; amd64 only); if rdl is already current but the desktop app is not, it offers to update just that. A browser extension loaded from rdl's own folder updates itself (see [BROWSER.md](BROWSER.md)). Stops the background service first; start it again afterwards |
| `rdl serve --install` / `--uninstall` | Start it when you log in: a systemd user unit on Linux, a Task Scheduler entry on Windows ([INSTALL.md](INSTALL.md#autostart)) |

**Client mode.** While the service runs, these commands are sent to it
instead of running their own engine: `add`, `add-batch`, `get`, `list`,
`status`, `wait`, `pause`, `resume`, `cancel`, `retry`, `relink`, `move`,
`why`, `suggest`, `probe`, `folders`, `ls`, `mkdir`, `disk`, `verify`,
`remove`, `whoami`. They print the same thing either way. Without a service
they work locally as before.
- `rdl get` adds the downloads to the service and shows their progress.
  Ctrl+C stops *watching*; the downloads continue in the service.
- `rdl add` queues and the service starts the download right away.
- `rdl run` says the service is already running.
- `rdl mcp` connects to the service as `mcp:<client>` with the agent role,
  so an agent's downloads continue after it closes ([MCP.md](MCP.md)).
- Config commands (`setup`, `config set`, `roots`, `deny`, `allow-private`,
  `limit`) stay at the PC and change the file; they remind you to restart
  the service (`rdl serve --stop`, then `rdl serve`, or
  `systemctl --user restart rdl`) so it picks up the change.

**How clients reach it.** The service listens only on a Unix domain socket,
`rdl.sock` in the state folder (`0600`; Windows 10 and later support these
sockets too), never on a TCP port. Each start writes a new random token to
`rdl.token` (`0600`) next to it, and every request must carry it. Both files
are removed on a clean stop; a socket left by a crash is replaced on the next
start, but only if nothing answers on it.

**Local API** (for the CLI, the browser extension's host and chat bots to come; the web UI uses the same routes over its own listener),
JSON over HTTP on that socket, `Authorization: Bearer <token>` on every request:

| Route | |
|---|---|
| `POST /v1/command` `{"name","args","flags"}` | Runs one shared command ([SPEC.md §4](SPEC.md#4-the-shared-command-set)) and returns `{"ok","message","data"}`. HTTP 200 even when `ok` is false; 4xx only for auth or a bad request. Bodies are limited to 1 MB. |
| `GET /v1/events` | Server-Sent Events: `queued`, `state`, `progress` (about once a second per job), `done`, `failed`, `notice`, each with the job. The owner sees every job, others only their own. A `: ping` comment every 15 s. |
| `GET /v1/health` | `{"version","pid","started","jobs"}` |
| `POST /v1/stop` | Stops the service (owner only) |
| `POST /v1/web/link` `{"host"}` | A one-time web one-time link `{"url"}` (owner only; `rdl web link`) |

The token acts as the owner. A client can act with a *lower* role by adding
`X-Rdl-Identity: via:name` and `X-Rdl-Role: user|agent` (never higher).

```sh
curl --unix-socket ~/.local/state/rdl/rdl.sock -H "Authorization: Bearer $(cat ~/.local/state/rdl/rdl.token)" \
     -d '{"name":"list"}' http://rdl/v1/command
```

## Web UI

`rdl serve` also serves a browser UI when `web.enabled` is true.

- **Layout.** On a computer, a sidebar on the left: **Downloads** (the
  queue, with a count), **Finished** (with a count), **Folders**, **Setup**,
  the live status and Settings. On a phone: a small top bar, a bottom bar
  (Downloads, Folders, Setup, Settings), and Queue and Finished stacked; tap a section's title
  to fold it away (remembered in that browser).
- **Adding a link.** Paste it in the link bar at the top and press
  **Check**: rdl shows what the link is first (type, size, resumable,
  warnings), then up to 5 suggested folders with their reasons, right under
  the bar. A parent folder opens its subfolders newest first, "Other…"
  browses your save folders, "New folder" makes one. **Download** starts it.
- **The queue.** Each download shows a file-type icon, its progress bar,
  speed and time left. While it downloads, slanted stripes move along the
  bar; when it's paused they stand still and the bar turns amber; queued
  downloads have faint still stripes; verifying is a soft purple. When a
  download finishes, its bar fills green with a check for a moment, then the
  row slides over to Finished. Your system's "reduce motion" setting turns
  all movement off.
- **Buttons say what they do.** Every action has an icon and a label, and a
  tooltip when you point at it or reach it with the keyboard: Pause (keeps
  what's downloaded), Resume, Retry, **Cancel** (red text on a light red tint: stops and deletes the
  partial file), Move… (rdl suggests that folder next time), **Why here?**
  (the eye: why rdl chose this folder), Clear (clears the entry from the list,
  the file stays).
- **Paths** are shown relative to their save folder (`Downloads › Models`,
  full path on hover); when too long, whole folders are dropped from the
  start (`… › Games › Mods`).
- **Folders**: the save folders with parent marking, and free space.
- **Setup**: remote access password and Tailscale name, Telegram (token, pairing code,
  paired accounts), torrent client (Test connection), faster downloads,
  save and blocked folders, MCP snippets, start at login and browser
  extension status. Editable **only in a browser on the PC**; through a
  tunnel it shows the state read-only, and the server refuses changes (see
  [SETUP.md](SETUP.md#the-at-the-pc-rule)).
- **Colours**: Settings → Accent colour (follows your system's accent, or
  pick one; stored in that browser). To change the look for everyone, edit
  `internal/webui/static/theme.css` and rebuild: see [THEMING.md](THEMING.md).

Screenshots and a short video: [tasks/04c-ui-motion](tasks/04c-ui-motion/).

```sh
rdl config set web.enabled true      # then restart: rdl serve --stop; rdl serve
rdl web open                         # opens it in your browser, connected (press "Open rdl")
rdl web link                         # prints a one-time link instead
rdl remote access password                     # set a password, for your phone or a tunnel
```

| Command | |
|---|---|
| `rdl web [status]` | Is it on, where does it listen, extra host names, is a password set |
| `rdl web link [--host name]` | A one-time link: works once, for 5 minutes. `--host` puts a `web.hosts` tunnel name in it (`https://name/login?code=...`). Needs the service running; owner only. |
| `rdl web open [--host name]` | The same link, opened in your default browser |
| `rdl web password [--clear]` | Asks for a password twice (at least 10 characters, not shown while typing) and stores only a salted PBKDF2-SHA256 hash in the config folder. Works at once, no restart. `--clear` removes it. |

**Connecting.** There are no accounts. At the PC, the rdl app connects by itself and `rdl web open` needs one click: no password.
From a phone or through a tunnel, use the password (or send yourself a
`rdl web link --host <name>` link). A connection lasts until you disconnect, 12
hours without use, or 7 days at most. It survives a service restart (an
update, a reboot): rdl keeps only hashes of the session IDs, in
`web-sessions.json` in the state folder. Five wrong attempts
from one address start a growing wait (1 s, 2 s, 4 s… up to 15 min).

**What keeps others out:** it listens on `127.0.0.1` by default; any other
bind is refused without a password, and so is every request that arrives
through a tunnel or proxy while no password is set. Only the host names in
`web.bind`, `localhost` and `web.hosts` are answered. Every change needs our
own `Origin` and a per-session CSRF token; the session cookie is `HttpOnly`,
`SameSite=Strict` and `Secure` over HTTPS. Strict CSP, no inline code, no
third-party anything: all files are inside the binary. The web UI can't stop
the service or show or open downloaded files, and changes settings only from
a browser on the PC itself. Reaching it
from your phone: [TUNNELS.md](TUNNELS.md).

The browser uses the same API as the socket (`/v1/command`, `/v1/events`,
`/v1/health`) as the identity `web:owner`, with the session cookie instead of
the token. `GET /session` also says `at_pc` (decided for that request).

**The `setup` command** (owner only; what the Setup page sends). Every
action but `status` runs only at the PC: the CLI, or a web request from this
PC's own browser. From anywhere else it answers "This setting can only be
changed at the PC" and the attempt is audited. Secrets go in flags and are
never shown back or logged.

| `setup <action>` | Arguments / flags |
|---|---|
| `status` | one object: each feature's state (set / not set, never a secret); stripped to yes/no and counts away from the PC |
| `web-password`, `web-password-clear` | flag `password` (at least 10 characters) |
| `web-hosts` | host names (none clears `web.hosts`) |
| `telegram-token`, `telegram-disable` | flag `token` |
| `telegram-pair` | flag `role` = `user` or `owner`; the code is in the result's data |
| `telegram-unpair` | Telegram user id, or `all` |
| `torrent-test`, `torrent-save`, `torrent-disable` | flags `client`, `url`, `user`, `password` (`keep-password=yes` reuses the stored one) |
| `roots-add`, `roots-remove`, `deny-add`, `deny-remove` | a full folder path |
| `segments` | 1..16 |
| `interfaces` | `off`, `auto` or adapter names |

Most of these apply after a service restart; `setup status` says
`restart_needed`.

## Browser extension

Click download links as usual; rdl takes them over and suggests the folder.
Full guide: [BROWSER.md](BROWSER.md).

| Command | What it does |
|---|---|
| `rdl browser install` | Registers rdl with Chrome, Edge, Brave, Chromium and Firefox (native messaging manifests; registry keys under `HKCU` on Windows). `--dir <folder>` writes one manifest into a custom profile's `NativeMessagingHosts` folder; `--extension-id <id>` allows another copy of the extension |
| `rdl browser status` | Per browser: installed, missing, or pointing at another rdl |
| `rdl browser uninstall` | Removes the manifests and keys |
| `rdl native-host` | What the browser starts (you don't run it). The browser may also start rdl directly with its own arguments (`chrome-extension://…`, or Firefox's manifest path and `rdl@lintlab`); rdl recognises them |

The extension talks to the running service as `browser:<browser>` with the
**user** role: it sees only its own downloads and can't change settings. If
the service isn't running, the host starts `rdl serve` in the background.
Build and load the extension with `go run ./extension/build`
([BROWSER.md](BROWSER.md#install)).

## Telegram bot

Send links from your phone to a bot; the PC downloads them. Full guide:
[TELEGRAM.md](TELEGRAM.md).

| Command | What it does |
|---|---|
| `rdl telegram setup` | Asks for the token from @BotFather (hidden input), checks it with Telegram, stores it in `telegram-token` in the config folder (`0600`, DPAPI on Windows) and sets `telegram.enabled: true`. Restart `rdl serve` afterwards |
| `rdl telegram status` | On or off, token set or not, number of paired accounts (the token is never shown) |
| `rdl telegram disable` | Turns the bot off and deletes the token |
| `rdl pair telegram [--owner]` | Needs the running service: shows a 6-digit code (single use, 5 minutes). Send `/pair <code>` to the bot to pair that Telegram account as user (or owner) |
| `rdl pair list` | Paired accounts: id, role, name, date |
| `rdl unpair telegram <id\|all>` | Removes them; works at once, also while the service runs |

In Telegram: send a link (or `/add <link>`), then `/list`, `/status`,
`/pause`, `/resume`, `/cancel`, `/retry`, `/why`, `/folders`, `/ls`, `/disk`,
`/whoami`, `/help`. Each paired account acts as `telegram:<user id>` with its
role: a user sees only their own downloads.

## Torrents

Off by default. rdl hands magnet links and `.torrent` files to **your own**
torrent client (qBittorrent, Transmission or aria2 on this PC) and shows the
progress; the client downloads, checks every piece and seeds. Full guide:
[TORRENTS.md](TORRENTS.md). rdl is not built for piracy: you are responsible
for what you download.

| Command | What it does |
|---|---|
| `rdl torrent setup [--client c] [--url u] [--user n]` | Asks for the client, address, user and password (hidden), tests the connection, stores the password in `torrent-secret` (`0600`) in the config folder and sets `torrent.client`. Restart `rdl serve` afterwards |
| `rdl torrent status` | Client, address, whether the connection works, remote add on or off (the password is never shown) |
| `rdl torrent disable` | Torrents off, stored password deleted (torrents stay in your client) |
| `rdl probe <magnet\|.torrent link\|file.torrent>` | A `.torrent`'s name, files, sizes, info-hash and trackers before anything starts; for a magnet the name and trackers |
| `rdl get\|add <magnet\|.torrent link\|file.torrent>` | Hands it to the client with the chosen save folder; `rdl list` shows `running (torrent: stalled, 4 peers)` |
| `rdl pause\|resume <id>` | Also paused / resumed in the client |
| `rdl cancel <id> [--delete-data]` | Removes it from the client; the downloaded data is kept unless `--delete-data` (owner only) |

Only the owner at the PC's command line can add torrents unless
`torrent.remote: true`. `rdl verify` and `rdl move` don't apply to torrents:
the client checked every piece, and moving is done in the client.

## Power: sleep, hibernate or shut down when done

Needs the background service (`rdl serve`). Owner only: Telegram users never,
AI agents only with `power.agent_can_power: true`.

| Command | What it does |
|---|---|
| `rdl when-done <sleep\|hibernate\|shutdown>` | When every download is finished, the PC does it (after the countdown) |
| `rdl when-done nothing` | Clears it |
| `rdl power <sleep\|hibernate\|shutdown> --confirm` | Now, after the countdown (without `--confirm` it only tells you what would happen) |
| `rdl power status` | What is set, and the seconds left |
| `rdl cancel-power` | Stops it; works until the countdown reaches zero |

- **"Finished"** means no job is queued, running, retrying, verifying, or
  paused by rdl itself (disk full, folder missing). Jobs you paused and
  failed jobs don't hold it up. A torrent counts until its client reports it
  done. Set with nothing downloading, it waits for the next downloads to
  finish. A new download during the countdown stops the countdown; it starts
  again when that one is done.
- **Countdown:** `power.countdown_seconds` (default 60). Every interface sees
  it: the web UI shows a banner with a big **Cancel** button, Telegram owners
  get a message with a **Cancel** button that is edited every ~10 s, the
  service log and the SSE stream (event `power`) carry every second.
- **Memory only:** an armed action is forgotten when `rdl serve` stops or
  restarts; nothing powers off by surprise after a reboot.
- Keep-awake is released just before the action. Every arm, cancel,
  countdown and action is in the audit log (`rdl audit`).
- **Windows:** sleep and hibernate use `SetSuspendState` (hibernate only when
  Windows allows it: otherwise "hibernate is turned off", fix with
  `powercfg /hibernate on` as administrator); shut down runs
  `%SystemRoot%\System32\shutdown.exe /s /t 0 /c "rdl: downloads finished"`.
  If hibernation is on, Windows may hibernate on "sleep" (hybrid sleep
  settings decide).
- **Linux:** `systemctl suspend|hibernate|poweroff`. In a desktop session this
  normally just works; from SSH or a system service polkit may refuse
  ("interactive authentication required"): allow
  `org.freedesktop.login1.suspend` / `hibernate` / `power-off` for your user
  with a polkit rule. Hibernate needs swap as large as RAM and a `resume=`
  setting.
- **macOS:** best effort and untested: `pmset sleepnow`; shut down needs root;
  hibernate isn't offered.
- In the web UI: **When done** in the sidebar (and in Settings on a phone).
  In Telegram: `/whendone shutdown` asks "Shut down after N job(s) finish?
  [Confirm] [Cancel]"; `/power sleep`, `/power status`, `/cancelpower`.

## AI agents

`rdl mcp` is an MCP server for AI agents; `rdl mcp --print-config` prints the
setup snippet. See [MCP.md](MCP.md).

## At the PC only

| Command | |
|---|---|
| `rdl setup [folder]` | Creates the config with `~/Downloads` (or `folder`) as the first save folder |
| `rdl config [show|path|set <key> <value>]` | e.g. `rdl config set max_parallel_jobs 2`, `rdl config set power.countdown_seconds 30` |
| `rdl roots [list|add|remove] <folder>` | Save folders |
| `rdl deny [list|add|remove] <folder>` | Forbidden folders inside save folders |
| `rdl allow-private [list|add|remove] <ip or cidr>` | Allows a private download source, e.g. a NAS |
| `rdl limit <5MB/s|off>` | Speed cap |
| `rdl audit [-n 50]` | Shows the audit log |

## Environment variables

| Variable | |
|---|---|
| `RDL_CONFIG` | Config file path |
| `RDL_CONFIG_DIR` / `RDL_STATE_DIR` | Override the config and state folders |
| `RDL_POWER_DRYRUN=1` | `rdl serve` only logs power actions instead of running them (tests, demos) |

## Testing locally

`go run ./cmd/rdl-testserver -size 200MB -cut 10MB` serves a file that drops the
connection every 10 MB. Allow it with `rdl allow-private add 127.0.0.1` (and
remove that afterwards).
