# Torrents: bring your own client

rdl has **no BitTorrent engine**. It hands magnet links and `.torrent` files
to the torrent client you already run, through that client's own Web/RPC API,
and shows the progress next to your other downloads.

**Torrent support is off by default.** Only the owner turns it on, at the PC.

> **rdl is not built for piracy.** It doesn't search for torrents and doesn't
> list torrent sites. It only forwards a link you give it to your own client.
> **You are responsible for what you download** and for following the law
> where you live.

## What rdl does and doesn't do

| rdl does | Your client does |
|---|---|
| Reads a `.torrent` file itself (name, files, sizes, piece size, private flag, info-hash) and shows the file list **before anything starts** (`rdl probe`) | Connects to peers and trackers, downloads, checks every piece against the torrent's hashes |
| Reads a magnet link (info-hash, name, trackers); the file list appears once the client has the metadata from peers | Fetches the metadata for magnet links |
| Fetches a `.torrent` link through rdl's normal URL policy (public addresses only) | Resumes after restarts, manages disk allocation |
| Hands the torrent to the client with the save folder you picked (inside your save folders) | Writes the files into that folder |
| Polls progress every 3 s: size, %, speed, ETA, peers, state; in `rdl list`, `rdl wait`, the web UI and Telegram | Reports that progress |
| Maps pause, resume and cancel to the client. Cancel removes the torrent from the client **and keeps the downloaded data**; `rdl cancel <id> --delete-data` (owner only) deletes it too | Seeding, ratio limits, upload speed: **seeding stays the client's business**, under its own settings |
| Marks the job done when the client reports it complete. rdl does not hash the files (`rdl verify` explains why): the piece hashes are the client's job | |
| After a restart of rdl, re-attaches to the torrent by its info-hash | Keeps downloading while rdl is stopped |

rdl never reads, opens or runs the downloaded files. `rdl move` refuses torrent
jobs: move them in your client, so it keeps seeding from the new place.

## Supported clients

| Client | API | Default address |
|---|---|---|
| **qBittorrent** | Web API v2 (session cookie, Referer/Origin checked by qBittorrent) | `http://127.0.0.1:8080` |
| **Transmission** | RPC (`X-Transmission-Session-Id` handshake, optional user/password) | `http://127.0.0.1:9091/transmission/rpc` |
| **aria2** | JSON-RPC (`--rpc-secret` token) | `http://127.0.0.1:6800/jsonrpc` |

Deluge and rTorrent are not supported yet. If your client is missing, open an
issue and say which one.

### qBittorrent

1. *Tools → Options → Web UI*: tick **Web User Interface (Remote control)**.
2. **IP address: `127.0.0.1`** (not `*`), port `8080` (or any).
3. Set a user name and a strong password. Leave "Bypass authentication for
   clients on localhost" **off** (rdl signs in like a browser would).
4. Run `rdl torrent setup --client qbittorrent`.

### Transmission

- Desktop app: *Edit → Preferences → Remote*: **Allow remote access**, port
  `9091`; turn on authentication if you like; allow only `127.0.0.1`.
- `transmission-daemon`: in `settings.json` (stop the daemon first) set
  `"rpc-bind-address": "127.0.0.1"`, `"rpc-whitelist": "127.0.0.1"`, and
  optionally `"rpc-authentication-required": true` with a user and password.
- Run `rdl torrent setup --client transmission`.

### aria2

```sh
aria2c --enable-rpc --rpc-listen-all=false --rpc-secret=<a long random secret>
```

Then `rdl torrent setup --client aria2` and give the same secret. aria2 never
deletes downloaded files, so `--delete-data` does nothing there.

## Setup and use

```sh
rdl torrent setup                 # asks: client, address, user, password (hidden); tests the connection
rdl torrent status                # client, address, connection OK?, remote add on/off (the password is never shown)
rdl torrent disable               # off; deletes the stored password (torrents stay in your client)

rdl probe file.torrent            # file list, sizes, info-hash, trackers: nothing starts
rdl probe "magnet:?xt=urn:btih:..."
rdl get "magnet:?xt=urn:btih:..." --to Linux    # hand it over and watch progress
rdl add https://example.org/distro.torrent      # .torrent link: fetched with the normal URL policy
rdl list                           # running (torrent: stalled, 4 peers) ...
rdl pause|resume <id>             # paused / resumed in the client too
rdl cancel <id> [--delete-data]   # removed from the client; data kept unless --delete-data
```

`rdl get` with a terminal asks where to save, like any other download, and
smart destinations learn the folders you pick for torrents.

## Config

```yaml
torrent:
  client: none                 # none | qbittorrent | transmission | aria2
  url: ''                      # empty = the client's usual address on 127.0.0.1
  user: ''
  remote: false                # true = Telegram, web, MCP and browser users may add torrents too
  allow_remote_client: false   # true = the client may be on another computer
```

- The **password or RPC secret** is never in `config.yaml` and never logged:
  `rdl torrent setup` stores it in `torrent-secret` (`0600`) in the config
  folder. On Windows it is also encrypted for your Windows account with
  DPAPI, so a copy of the file is useless elsewhere (an older plain file
  still works; save the password again to encrypt it). On Linux and macOS
  it is only the `0600` file; Secret Service / Keychain are not used yet.
- **Only the owner at the PC's command line** (directly or through
  `rdl serve`) can add torrents unless `torrent.remote: true`. A local
  `.torrent` file can only be given at the PC, always.
- The client address must be on this PC (`127.0.0.1`, `::1`, `localhost`)
  unless `torrent.allow_remote_client: true`; it must be `http` or `https`
  either way. rdl talks only to that one address: no redirects are followed,
  no proxy is used, and (without `allow_remote_client`) every connection is
  checked to really go to a loopback address.
- Without a client, magnet links are refused; a `.torrent` link is downloaded
  as an ordinary small file.

## Limits

- `.torrent` files larger than 10 MB, nested deeper than 64 levels, with file
  paths containing `..`, `/`, `\` or `:`, or not valid bencode, are refused.
- BitTorrent v2-only torrents (no v1 info-hash) are refused; hybrid v1+v2
  torrents work (rdl follows the v1 hash).
- Selecting only some files of a torrent is not supported yet: do it in your
  client.
- A torrent's job doesn't take one of rdl's parallel download slots (the
  client has its own queue).
