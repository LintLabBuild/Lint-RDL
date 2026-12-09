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
| `rdl pause|resume|cancel|retry <id>` | Job control (while no other rdl is running; live control arrives with the daemon) |
| `rdl verify <id>` | Recomputes the SHA-256 of the finished file |
| `rdl retry <id> [--resume-mode m]` | Tries a failed job again, optionally with another resume mode |
| `rdl relink <id> <new-url> [--sha256 h] [--resume-mode m]` | Continues a job from a new link to the same file, e.g. when a temporary link expired. The part already saved is kept. |
| `rdl remove <id>` | Forgets a finished, failed or cancelled job (the file stays) |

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

## Testing locally

`go run ./cmd/rdl-testserver -size 200MB -cut 10MB` serves a file that drops the
connection every 10 MB. Allow it with `rdl allow-private add 127.0.0.1` (and
remove that afterwards).
