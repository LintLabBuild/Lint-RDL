# Handoff: continuing rdl on your own PC

> Current cloud work queue and next step: see [PROGRESS.md](PROGRESS.md).

Written from the cloud session that built phase 1. **Read this first** if you
(or a local Claude Code session) are picking the project up on a real Windows
or Linux machine.

## Why the work moves to the PC

The cloud sandbox can't do the next steps:

- **No Windows.** All Windows-only code compiles, but none of it has run.
- **No real downloads.** The network allows only a few hosts, so no real
  Hugging Face, Google Drive or Nexus files.
- **One network adapter**, so #2 (several networks at once) can't be tested.
- **No screen**, so no UI work.
- **Go module downloads are blocked**, which is why everything so far uses only
  Go's standard library.

## Where things stand (24 Nov 2026)

| Thing | State |
|---|---|
| `main` | Phase 1 core + favorites + Git links + link inspection + site policy + README |
| **PR #5** `feature/resume-modes` | Resume modes (ratchet / missing-only / restart), `rdl relink`, issue templates. **Open: review, check CI, merge.** Closes #3. |
| **PR #10** `feature/mcp` (stacked on #5) | `rdl mcp`, the MCP server for AI agents (15 tools since task 01 removed `hf_add`), and a fix for `wait` leaking other users' jobs. **Merge after #5.** Closes #9. Then try it with a real Claude Code: `claude mcp add rdl -- /path/to/rdl mcp` (see `docs/MCP.md`). |
| Old branch `claude/rdl-download-manager-spec-mtqr3w` | Same as `main` at the time; delete it once the repo default branch is `main` |
| Issues | #1 extension · #2 multi-network · #4 torrents (bring your own client) · #6 smart destinations · #7 editions (core vs desktop) · **#8 ideas & roadmap (start here, pin it)** |

Design docs: `docs/SPEC.md` (the full spec plus decisions taken while
building), `docs/THREATS.md` (each threat, its defence, and the test that
proves it), `docs/USAGE.md`, `docs/CONFIG.md`.

### Code map

| Package | What it does |
|---|---|
| `cmd/rdl` | CLI, interactive picker, progress line |
| `internal/engine` | Probe, queue, download/resume/ratchet, Git jobs, verify |
| `internal/policy` | URL rules (SSRF, streaming sites), path rules (roots, favorites, forbidden folders), file-name cleaning, disk guard |
| `internal/inspect` | File type from magic bytes, ZIP listing over ranges, safetensors, web-folder listing |
| `internal/gitdl` | Repository link detection, locked-down `git clone` |
| `internal/favorites` | Explorer Quick access (PowerShell) and GTK/KDE bookmarks |
| `internal/state` | Journal (one JSON file per job), audit log, single-instance lock |
| `internal/command` | Shared command set + roles: the layer every adapter (web, Telegram, MCP) will use |
| `internal/api`, `internal/client`, `internal/service` | `rdl serve`: local API over a Unix socket + token (task 03), web sessions (task 04), the client the CLI and `rdl mcp` use when it runs, log file and start-at-login |
| `internal/webui` | The web UI (task 04): embedded HTML/CSS/JS, sign-in, Host/Origin/CSRF checks, CSP |
| `internal/config` | `config.yaml` (strict YAML subset) |
| `internal/winsec`, `internal/power` | Mark of the Web; keep-awake (Windows API, `systemd-inhibit`, `caffeinate`) |
| `testserver` | Fake HTTP server that misbehaves on purpose (cuts, ignores ranges, changes files...) |

## Conventions (keep these)

- **Commits are authored as you:** `git config user.name VaibhavBansa1`,
  `git config user.email vaibhavbansalgwl@gmail.com` in this repo.
- **Small fixes go straight to `main`.** Features go on `feature/<name>`, then a
  PR that mentions @VaibhavBansa1. No random branch names.
- **Every bug or edge case gets a test.** Security changes get a row in
  `THREATS.md`.
- **rdl never runs, opens or sends out what it downloads.** It is not built for
  stream ripping (see the README section "What it downloads").

## Step 1 on the PC: verify what was never run

No Go needed to just try it: download the build for your PC from the
[Releases page](https://github.com/LintLabBuild/Lint-RDL/releases) and follow
[SETUP.md](SETUP.md). To run the tests as well:

```sh
git clone https://github.com/LintLabBuild/Lint-RDL && cd Lint-RDL
go version                      # needs 1.24+
go test -race ./...             # on Windows AND Linux
go build -o rdl ./cmd/rdl       # rdl.exe on Windows
```

Then check these by hand on **Windows**, and fix or open issues for anything
broken:

- [ ] `rdl setup`, then `rdl folders`: are your **Quick access pinned folders**
  listed? (PowerShell reader in `internal/favorites/favorites_windows.go`; it
  might miss them on a non-English Windows)
- [ ] Download a file, then check `Get-Content <file> -Stream Zone.Identifier`:
  the **Mark of the Web** should be there
- [ ] **Junction escape:** `mklink /J <save folder>\link C:\Windows`, then
  `rdl get <url> --to link` must be refused
- [ ] **Single instance:** run two `rdl run` at once; the second must refuse
- [ ] The PC **doesn't sleep** during a long download (`powercfg /requests`
  shows rdl)
- [ ] **Power actions (task 09)**, never tested on a real machine (CI only
  checks the command lines). With `rdl serve` running and
  `rdl config set power.countdown_seconds 15`:
  - Windows: `rdl power sleep --confirm` sleeps (not hibernates; check with
    hybrid sleep / hibernation on and off), `rdl power hibernate --confirm`
    hibernates or says "hibernate is turned off", `rdl power shutdown
    --confirm` shuts down; `rdl when-done sleep` with a real download sleeps
    after it finishes; Cancel in the web UI and in Telegram stops it.
  - Linux: the same with `systemctl`, from the desktop session and from the
    `rdl serve --install` user unit (polkit may ask: note the error text).
  - After waking up: downloads that were running resume, and keep-awake
    works again for the next job.
- [ ] **Long paths** (>260 characters) and a **FAT32 USB stick** with a file
  >4 GB (must be refused up front)
- [ ] Real **kill test**: a 5–10 GB Hugging Face model, killed with Task Manager
  10+ times and one reboot, then `rdl get` again. The SHA-256 must match. This
  is the spec's phase 1 "done" check.
- [ ] `rdl probe https://github.com/<repo>`: the GitHub file list (the API was
  blocked in the cloud, so this is untested)
- [ ] **Browser extension** (task 05, [BROWSER.md](BROWSER.md)):
  `rdl browser install` writes the `HKCU\...\NativeMessagingHosts` keys
  (`reg query HKCU\Software\Google\Chrome\NativeMessagingHosts\com.lintlab.rdl /ve`);
  load `extension/dist/chrome` in Chrome and Edge and `extension/dist/firefox`
  in Firefox; click a Hugging Face file's download button → the rdl window,
  SHA-256 shown, file verified; the GitHub button on a real repository page
  (GitHub's live DOM was never seen in the cloud); with the service stopped,
  the extension starts it and it keeps running after the browser closes
  (Chrome on Windows may keep hosts in a job object; the host asks to break
  away from it)

- [ ] **Telegram bot** (task 06, [TELEGRAM.md](TELEGRAM.md)) with a real
  bot (never run against the real Bot API in the cloud): `rdl telegram
  setup` with a BotFather token (check `telegram-token` is not readable as
  text on Windows: DPAPI), `rdl serve`, `rdl pair telegram`, `/pair <code>`
  from the phone; send a Hugging Face link from mobile data, use **Choose
  folder… → Parent ▸ → New folder**, watch the progress message edit and end
  with ✅; check buttons, emoji and escaping look right on Android and iOS;
  `rdl unpair telegram all` stops answers at once; the bot in a group stays
  silent; `rdl-service.log` has no token

- [ ] **Segments + several networks** (task 07, [NETWORK.md](NETWORK.md)),
  never run on real hardware in the cloud. On a PC with two real uplinks
  (e.g. home Ethernet + a phone's mobile data over USB tethering):
  - `rdl net list`: both adapters `up` with `default route`; the phone
    marked metered (or not; note which);
  - a 5–10 GB file from a fast CDN (e.g. a Hugging Face model): time it with
    `--segments 1`, then `--segments 4` with `interfaces: off`, then
    `--segments 4` with `interfaces: [Ethernet, <phone>]`; write the three
    speeds into the task 07 page;
  - while the two-adapter download runs, check both adapters carry traffic
    (Task Manager → Performance, or `ip -s link`), then unplug the phone:
    the download must continue on Ethernet and finish with a matching SHA-256;
  - kill rdl a few times during a segmented download (Task Manager) and run
    it again: it resumes, and the SHA-256 matches;
  - Linux: once without `setcap` (rdl prints the hint once) and once with
    `sudo setcap cap_net_raw+ep $(command -v rdl)`;
  - Wi-Fi + Ethernet on the same router: expect no gain (one shared line).

On **Linux:** the same, plus a GNOME Files / Dolphin bookmark showing up in
`rdl folders`, and `systemd-inhibit --list` while downloading.

- [ ] **Torrents with a real client** (task 08, [TORRENTS.md](TORRENTS.md)),
  only tested against fake APIs in the cloud. With a legal torrent (e.g. a
  Linux distribution ISO) and each client you have (qBittorrent with its Web
  UI on `127.0.0.1`, `transmission-daemon`, `aria2c --enable-rpc
  --rpc-secret=...`):
  - `rdl torrent setup`: a wrong password is refused and nothing is saved;
    the right one says "Connected"; `torrent-secret` is not in `config.yaml`;
  - `rdl probe <file.torrent>` lists the files; `rdl probe <magnet>` shows
    the name;
  - `rdl get <magnet> --to <folder>`: the torrent appears in the client with
    that save folder; `rdl list` shows progress, peers and the state (metadata
    first for a magnet); pause/resume in rdl pauses/resumes in the client;
  - stop `rdl serve` mid-download and start it again: the job re-attaches
    (not added twice); stop the client: the job shows retrying, then goes on;
  - `rdl cancel <id>` removes it from the client and keeps the files;
    finished torrents keep seeding in the client;
  - qBittorrent 4.x and 5.x (pause/resume vs stop/start); Telegram with
    `torrent.remote: false` refuses a magnet.

### Known gaps to expect

- **Google Drive:** large files first show a "can't scan for viruses" HTML
  page, which rdl refuses. Needs a small Drive handler (follow the confirm
  link). Folder downloads arrive as ZIP files.
- **Nexus Mods:** downloads need a login, and free accounts go through a
  countdown page. The real fix is the browser extension (#1), which hands rdl
  the final file link.
- Unicode NFC normalisation of file names (needs `golang.org/x/text`).

## Step 2: build #6 smart destinations (trimmed v1)

**The pain:** downloading shouldn't cost thinking about where files go.

**The picker:** at most 5 choices plus "Other…", each with a short reason;
Enter accepts the best guess.

**Rules that keep it simple:**
- **Keys are opaque.** rdl never needs to understand names or spellings.
  - It remembers *the key from the link* → *the folder you chose*.
  - Keys: the site (`nexusmods.com`), the first segment of the link's path
    (`skyrimspecialedition`), and the file's category (image, pdf, archive,
    model...).
  - If you name your folder "Skyrm Mods" with a typo, it doesn't matter: rdl
    stores the folder you clicked, not its name.
  - Different game editions are different keys
    (`skyrim` vs `skyrimspecialedition`). The first time, rdl asks; your other
    mod folders still show up through the site key.
- **Children collapse into the parent:** three different `Projects\X` choices
  show as one `Projects ▸ (last: X)`. Opening it lists subfolders **newest
  first**, plus "New folder".
- **Choices fade:** a place not picked in ~60 days drops off.
- **No AI model.** Ranking is counting with recency (see #6 for why). File
  name word matching (`DBMS_unit4.pdf`) is v2.
- **Not in v1:** choice log/replay, tracking moved folders by file ID,
  per-device profiles, auto-save.

**Storage:** `places.json` in the state folder, written atomically.

**Acceptance tests (unit tests with fake URLs):**

| Download | First suggestion |
|---|---|
| `nexusmods.com/cyberpunk2077/...` after one Cyberpunk choice | `Games\Cyberpunk 2077\Mods` |
| `nexusmods.com/skyrimspecialedition/...` (never seen) | Other mod folders from nexusmods.com, plus `Games ▸` |
| A PDF from `drive.google.com` after PDFs went to `College\Sem 5\DBMS` | `College ▸ (last: DBMS)` |
| A PNG from `pinterest.com` after one choice | `YouTube\Thumbnails` |
| Three projects under `Projects\` | One entry `Projects ▸`, with the newest project first inside |

## Step 3: the background service + desktop (#7)

**Done in the cloud (task 03, [`tasks/03-daemon-api`](tasks/03-daemon-api/)):**
`rdl serve` (engine + local API over the `rdl.sock` Unix socket with a token
in `rdl.token`), the CLI and `rdl mcp` as clients of it, `rdl serve --stop` /
`status`, `--install` / `--uninstall` (systemd user unit, Task Scheduler at
logon), `rdl-service.log`. The tests run on the Windows CI runner too, but
nothing was tried by hand on a real Windows desktop.

**Left for the PC:**
- [ ] Windows: `rdl serve --install`, log out and in: does the task start,
  does `rdl serve status` see it, does `rdl get` go through it? (The task
  opens a console window; decide on a hidden start or a real Windows
  service, open decision 1.)
- [ ] Windows: is the AF_UNIX socket in `%LOCALAPPDATA%\rdl` enough, or do
  we need a named pipe with a user-only ACL (`golang.org/x/sys`)? Check that
  another local account can't open it.
- [ ] Linux: `rdl serve --install` with a real systemd user session, reboot,
  `loginctl enable-linger` for a headless box.
- [ ] Use `rdl mcp` from a real Claude Code while the service runs, close the
  agent mid-download, and check the download finishes.
- [ ] The tray app and desktop window (libraries, a screen), around task
  04's web UI.

**Done in the cloud (task 04, [`tasks/04-web-ui`](tasks/04-web-ui/)):** the
web UI served by `rdl serve` when `web.enabled` is true (queue with live
progress, add with probe + folder suggestions, folders view), web sessions
as a new `Authenticator`, `rdl web link|open|password`, Host/Origin/CSRF
checks, strict CSP, `web.hosts` for tunnels. Tried only in headless
Chromium.

**Left for the PC (web UI):**
- [ ] Open it in real Edge/Chrome/Firefox on Windows and Linux: does the
  accent follow the Windows / GNOME / KDE accent colour (`AccentColor` is
  not in every browser), and does it look right at 125/150/200 % display
  scaling?
- [ ] `rdl web open` on Windows (`rundll32 url.dll,FileProtocolHandler`)
  and Linux (`xdg-open`).
- [ ] From a real phone over `tailscale serve` (see `TUNNELS.md`): sign in
  with the password, add a link, watch progress.
- [ ] `rdl web password` hides typing in Windows Terminal and cmd.exe.

The plan below is still the design for the rest.

Decisions made in the cloud session. Re-check them; they're not sacred.

**Shape:** the Go **core is the backend** (`rdl serve`). Every UI is a client:
the desktop window, the website on a phone, Telegram, MCP and the CLI. Remote
devices reach it through Tailscale (recommended), Cloudflare Tunnel + Access,
or ngrok.

**UI technology: a web UI** (HTML/CSS) served by the core. It's the only
codebase that reaches the phone too. On the PC it goes in a light window with
**Wails** (Go) or **Tauri**, both using the OS's built-in WebView (WebView2 on
Windows 10/11, WebKitGTK on Linux).
- Rejected: a rewrite in Rust + GPUI (what Discord's Project Phoenix uses). It
  has no phone or web support, and would throw away the working core.

**Who owns the tray:** the **desktop client**, not the core. The core can run
with no tray at all (home server).

**Exit semantics:**
- Closing the window **hides it to the tray**.
- Tray → **Exit**: if downloads are active, ask *"Keep downloading in the
  background / Stop everything"*. Remember the choice
  (`desktop.exit_stops_service`).
- A headless install has no tray; stop it with `rdl serve --stop` or the OS
  service manager.
- If the core restarts (update, crash), clients reconnect by themselves, and
  downloads resume from the journal.

**Other programs talking to the core:**
- Local clients use **IPC that only your user account can open**: a Unix
  socket with `0600` permissions on Linux, a named pipe with a user-only ACL on
  Windows. No open TCP port by default.
- Each client also presents a **token** from a user-only file. Remote clients
  use **pairing** (a code or QR shown once). MCP runs as `rdl mcp` over stdio,
  started by the user's agent.
- The web UI listens on a TCP port **only when enabled**, with a password,
  Host/Origin checks and CSRF protection (spec section 9.2).
- Every request carries an identity and role and goes to the audit log.
- **Honest limit:** a program already running *as your user* can read the same
  files as you. The OS user account is the real boundary. That's true for
  every app.

**Logs and state:**
- They live in `%LOCALAPPDATA%\rdl` or `~/.local/state/rdl`. On Linux these are
  created `0700`/`0600` already; on Windows that folder is user-only by default.
- **No secrets in logs:** tokens and passwords go in Windows Credential Manager
  or Linux Secret Service. Signed-URL secrets are redacted in the audit log (task 01).

**Updates:**
- GitHub Releases carry **SHA-256 checksums + a signature** (minisign or
  cosign; Authenticode on Windows later).
- `rdl update` **checks and asks; it never updates silently by default**. It
  downloads the new build with rdl's own engine and verifies the hash and
  signature.
  - On Windows a running `.exe` can't be overwritten, so: rename to
    `rdl.old.exe`, move the new one in, restart the service.
  - Downloads in progress simply resume after the restart (journal).
- Later: winget / Scoop on Windows; `.deb` / AUR on Linux.

**Libraries worth adding on the PC** (keep them few, pinned, and checked with
`govulncheck` in CI):
- `golang.org/x/sys`: cleaner Windows APIs (named pipes, services, ACLs)
- `golang.org/x/text`: NFC file names
- `github.com/wailsapp/wails/v2` *or* Tauri: the desktop window
- a systray library: the tray
- (maybe) `go.etcd.io/bbolt`, if the JSON journal ever gets slow

## UI rules (from Vaibhav)

The web UI (tasks 04, 04b, 04c) follows these; its design tokens all live in
`internal/webui/static/theme.css` (see `docs/THEMING.md`) and are a starting
point for the desktop window.


- **No gradient buttons**, no "gradient black" look. A soft gradient is OK only
  *around* a box.
- **One accent colour** used across the app:
  - by default from the system (Windows accent colour; GNOME/KDE accent on
    Linux);
  - the user can change it.
- **Subtle depth:** thin borders, very light shadows, nothing "cheap".
- Light and dark follow the system.
- **Comfortable spacing**, not huge.
- **No clipping:** long names end with "…" plus a tooltip. Test at 100%, 125%,
  150% and 200% display scaling.
- **Features must explain themselves**, because people don't read docs:
  - an empty state that looks familiar;
  - one-line hints the first time a feature acts ("rdl remembered this for
    pinterest.com images");
  - `rdl why <id>` for any decision.

## Open decisions

1. Windows service vs Task Scheduler at logon (spec open question 2). Leaning
   Task Scheduler for the desktop edition; a real service for headless.
2. Wails vs Tauri for the desktop window: build a tiny prototype of each and
   compare RAM, binary size and how the tray feels.
3. Video sites: only as a separate, opt-in plug-in repo that uses the user's
   own yt-dlp, if ever (see #8).
4. The first public release (v0.1): which binaries, and where to announce it
   (r/LocalLLaMA, r/StableDiffusion, ComfyUI).
