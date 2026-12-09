# 08 · Torrents: bring your own client
**Status:** 🔎 in review (real-client test pending on the PC) · **Issue:** #4 · **PR:** [#21](https://github.com/LintLabBuild/Lint-RDL/pull/21)

## Goal
People who use torrents want them next to their other downloads, without rdl
becoming a BitTorrent engine. rdl now hands magnet links and `.torrent` files
to the client the user already runs (qBittorrent, Transmission, aria2) and
shows the progress. Off by default; rdl is not built for piracy.

## What was built
- **`internal/torrent`**
  - `bencode.go`: stdlib bencode decoder (≤ 10 MB, depth ≤ 64, ≤ 2 million
    values, strict integers and lengths, sorted unique keys) and encoder.
  - `metainfo.go`: `.torrent` parsing (name, files with sizes, total, piece
    length, private flag, trackers, v1 info-hash = SHA-1 of the raw info
    bytes; hybrid v1+v2 noted, v2-only refused; unsafe file paths refused);
    magnet parsing (`xt=urn:btih` hex or base32, `dn`, `tr`).
  - `client.go`: `Client{Name, Check, Add, Status, Files, Pause, Resume,
    Remove(deleteData)}`, `Progress{done, total, state, complete, peers,
    ratio, speed, files}`; endpoint check (http(s), loopback unless
    `allow_remote_client`), HTTP client with a loopback-only dialer, no
    proxy, no redirects; secret file `torrent-secret` (`0600`); every error
    has the secret redacted.
  - Adapters: `qbittorrent.go` (Web API v2: login cookie, Referer/Origin,
    re-login after 403, `torrents/add` multipart with `savepath`,
    `info`/`files`/`delete`, stop/start with 4.x pause/resume fallback),
    `transmission.go` (409 `X-Transmission-Session-Id` handshake, optional
    basic auth, `torrent-add` with `download-dir`, `torrent-get`,
    stop/start/remove), `aria2.go` (`token:` secret, `addUri` /
    `addTorrent` base64 with `dir`, finds a torrent by info-hash among
    active/waiting/stopped, follows the magnet's metadata step).
- **Config** (`internal/config`): `torrent.client|url|user|remote|allow_remote_client`;
  no password key exists.
- **Engine** (`internal/engine/torrent.go`): job kind `"torrent"` (journal:
  `info_hash`, `torrent_file`, `torrent_added`, `torrent_paused`,
  `torrent_client`). Add parses the magnet or fetches the `.torrent` through
  the policy-checked client, checks the save folder, refuses duplicates by
  info-hash. The run hands it over (unless the client already has it: re-attach
  by info-hash after restarts), polls every 3 s (bytes, speed, ETA, peers,
  state, name once the metadata arrives) and ends when the client reports it
  complete. No worker slot is taken. Pause/resume/cancel map to the client;
  cancel keeps data unless `CancelTorrent(id, true)`. Client down → normal
  back-off; wrong password → failed; removed in the client → failed, Retry
  hands it over again. `verify`, `move`, `relink` refuse torrents with the
  reason. Probe: magnets, `.torrent` links (by extension, content type or
  magic bytes) and `ProbeTorrent` for local files.
- **Command layer**: torrents only from the owner at the PC's CLI unless
  `torrent.remote`; a local `.torrent` (`torrent-data`) only from the PC;
  `cancel --delete-data` owner-only; smart destinations learn magnet folders
  (site key `torrent`).
- **CLI** (`cmd/rdl/torrent.go`): `rdl torrent setup|status|disable`;
  `get`/`add`/`probe` take magnets, `.torrent` links and local files;
  `list` and the progress line show torrent state and peers.
- **Web UI**: torrent jobs get a magnet icon, peers and the client's state;
  a probed `.torrent` link is added as a torrent. **Telegram**: magnet links
  are recognised (refused unless `torrent.remote`), progress shows peers.
- **Docs**: [TORRENTS.md](../../TORRENTS.md) (clients, setup, what rdl does and
  doesn't, not for piracy), USAGE, CONFIG, THREATS, README, HANDOFF.
- **CI**: `FuzzBencode` runs 20 s in the fuzz step.

## Not done / limits
- **Deluge** (Web JSON-RPC) and **rTorrent/ruTorrent** (XML-RPC): not built.
- **File selection** (download only some files via per-file priority): no
  UI or API yet; do it in the client.
- **Never run against a real client** in the cloud: see the HANDOFF checklist.
- **Legal review** before release (issue #4): whether shipping the forwarding
  feature is fine, given the user brings their own client.
- The password is in a `0600` file, not the OS credential store (no stdlib
  access); not DPAPI-encrypted on Windows yet (the Telegram token is).
- A torrent added in rdl and then moved in the client: rdl shows the old path.
- BitTorrent v2-only torrents are refused.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `torrent.TestParseSingleFile`, `TestParseMultiFile`, `TestKnownInfoHash` | Name, files, sizes, piece length, private flag, trackers; info-hash = SHA-1 of the raw info bytes | Wrong hash = wrong torrent in the client, and no re-attach |
| `torrent.TestHybridAndV2` | Hybrid uses v1 hash; v2-only refused clearly | No silent mismatch |
| `torrent.TestRejectsMalformed` | Truncated, trailing data, bad integers, unsorted/duplicate keys, too deep, too big, `..`/absolute/`\`/`:` paths, negative or overflowing sizes, bad pieces | Hostile files can't crash rdl or make a client write outside the folder |
| `torrent.FuzzBencode` (also in CI, 20 s) | No input panics or hangs; accepted input re-encodes to itself | Found a real bug (`i+0e` accepted) |
| `torrent.TestMagnet` | Hex and base32 btih, `dn`, `tr`, round trip; missing/short/bad xt, control characters, too long, v2-only | Magnets from anywhere are parsed safely |
| `torrent.TestAdaptersFullCycle` (fake qBittorrent, Transmission, aria2) | Check, add `.torrent` with the save folder, status to complete, pause/resume, files, remove keeps data, magnet metadata → complete; the secret never in a URL | The three APIs as rdl uses them |
| `torrent.TestWrongPassword`, `TestClientDown` | `ErrAuth` for wrong credentials (all three); a down client is a plain error, without the secret | Wrong password fails the job; a down client is retried |
| `torrent.TestQBittorrentRelogin` | One 403 → new login; every request has Referer/Origin; 4.x pause/resume fallback; 415 for a bad torrent | qBittorrent sessions expire; CSRF check |
| `torrent.TestTransmissionSessionHandshake` | One 409 handshake, the session id kept | Transmission's CSRF protection |
| `torrent.TestCheckEndpoint`, `TestNoRedirectsNoPivot`, `config.TestTorrentSection` | LAN/public/ftp/userinfo/query addresses refused unless allowed; redirects not followed; a non-loopback dial refused | No SSRF through the client address |
| `torrent.TestRedactsSecret`, `TestSecretFile` | Secret replaced in errors; `0600` file; no line breaks | Secrets never in logs |
| `engine.TestTorrentOffByDefault`, `command.TestTorrentRefusedWithoutClient` | Magnets and "as torrent" refused without a client; `.torrent` links stay plain files | Off by default |
| `engine.TestTorrentJobLifecycle` | Handed over with the save folder; duplicate by hash refused; torrents don't take worker slots; progress and peers; pause/resume in the client; done when complete; verify/move refused; stays in the client (seeding); cancel removes and keeps data; no torrent bytes in views | The whole job |
| `engine.TestTorrentCancelDeleteData` | `--delete-data` reaches the client | Only on request |
| `engine.TestTorrentClientDownBacksOff` | Retrying with the error, ≤ 12 calls in 500 ms with a 100 ms back-off, continues when the client is back | No spinning |
| `engine.TestTorrentWrongPasswordFails`, `TestTorrentRemovedInClient` | Wrong password → failed; removed in the client → failed, Retry re-adds | Clear states |
| `engine.TestTorrentReattachAfterRestart` | A new manager on the same journal re-attaches by info-hash, never adds twice; name from the client | Restarts are normal |
| `engine.TestTorrentSaveFolderPolicy` | Folder outside roots, bad magnets, broken `.torrent` refused | Writes only inside save folders |
| `engine.TestTorrentLinkFetchAndProbe` | `.torrent` link without extension found by content type; probe lists files; add with `as`; private address refused | File list before anything starts; normal URL policy |
| `command.TestTorrentRemoteAdd` | Web owner, Telegram user, agent refused (add, probe, `as`) with `torrent.remote: false`; CLI owner OK; local file only from the PC; with `remote: true` a user may add; `--delete-data` owner-only | Remote add off by default |
| `command.TestTorrentLearnsFolder` | A magnet saved to a folder makes it the first suggestion for the next magnet | Smart destinations for torrents |
| `telegram.TestMagnetRefusedFromTelegram` | A magnet sent to the bot is refused with the reason, no job | Phone users can't add torrents by default |
| `main.TestTorrentCLI` (fake aria2) | Off: probe/add of a magnet refused, local probe works; setup with a wrong secret or a LAN address saves nothing; right secret → `0600` file, not in config, status OK; add a local `.torrent`, `run` to done in the save folder; duplicate refused; secret not in audit log, journal or output; disable deletes it | The real commands end to end |

## Try it
```sh
aria2c --enable-rpc --rpc-listen-all=false --rpc-secret=change-me &
rdl torrent setup --client aria2          # secret: change-me
rdl probe ~/Downloads/some-linux.iso.torrent
rdl get ~/Downloads/some-linux.iso.torrent --to Linux
rdl list
```

## Review
**Verdict:** approve (real-client test on the PC still pending, see HANDOFF).

**Checked:** policy (off by default; magnet/`as`/`.torrent` from non-owner or
non-CLI refused unless `torrent.remote`; API token identity is `cli`, web
session is `web`, a role downgrade drops `atPC`; local `.torrent` read only by
the CLI process, `torrent-data` refused off the PC); client endpoint (loopback
check + loopback-only dialer, no proxy, no redirects, URLs built only under
the base; magnets re-emitted with `xt`/`dn`/`tr` only, rdl itself never
contacts trackers or web seeds); save folder (`ResolveDir` at add, real path
re-checked before hand-over, absolute path to the client, unsafe torrent
paths refused); secrets (`0600` file, body/header only, redacted errors,
cookie jar in memory only); bencode limits and raw-bytes info-hash; adapter
done detection (qBittorrent `uploading`/`stalledUP`/`pausedUP`/`stoppedUP`,
Transmission `leftUntilDone == 0` with metadata, aria2 `complete` / done ≥
total, magnet metadata step); engine state machine, re-attach by hash,
back-off, pause/resume/cancel, no worker slot; web UI uses text nodes,
Telegram escapes. `gofmt -l .` empty; `go vet` linux/windows/darwin clean;
`go test -race ./...` green; torrent and engine `-count=3` green;
`FuzzBencode` 60 s, no failures.

**Found and fixed:**
- Torrent names, file paths and magnet `dn`/`tr` with control characters were
  accepted and printed raw by `rdl probe` (terminal escape injection); now
  refused (trackers with them dropped). A magnet with two different
  `xt=urn:btih` values silently used the last; now refused.
  `TestControlCharsAndConflictingXT`, THREATS row.

**Open items (not blocking):**
- A running torrent job holds the keep-awake lock for as long as the client
  downloads (also while stalled).
- File path parts containing `:` are refused, which also rejects some
  legitimate torrents ("Chapter 1: Intro.mp3"); relax per client later if
  users hit it.
- Client error strings (aria2 `errorMessage`, Transmission `errorString`) are
  truncated but not stripped of control characters (same as other server
  messages today).
