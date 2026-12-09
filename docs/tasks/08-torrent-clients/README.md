# 08 · Torrents: bring your own client
**Status:** 🔨 building (paused at the usage limit) · **Issue:** #4 · **PR:** —

> **Status note (builder):**
> - **Done and pushed (tests pass locally: gofmt, vet linux/windows/darwin, `go test -race ./...`, 60 s of FuzzBencode):**
>   `internal/torrent` (bencode + .torrent/magnet parsing with size/depth limits and fuzz test; qBittorrent, Transmission, aria2 adapters with fake-server tests; loopback-only endpoint, no redirects, secret in a 0600 file, redacted errors);
>   config `torrent:` section; engine job kind `torrent` (hand to client, poll, pause/resume/cancel mapped, re-attach by info-hash, no worker slot, back-off when the client is down); probe of magnets / .torrent links / local files;
>   command layer (`torrent.remote`, local .torrent only from the PC, `cancel --delete-data` owner-only, smart destinations learn magnet folders);
>   CLI `rdl torrent setup|status|disable`, get/add/probe of torrents, list/progress show peers; web UI magnet icon + peers; Telegram accepts magnets (refused unless `torrent.remote`).
> - **Left:** docs (docs/TORRENTS.md, USAGE/CONFIG/THREATS rows, README roadmap + "What it downloads", HANDOFF real-client test), this page's full template (What was built, Not done: Deluge, rTorrent, file selection UI, legal review; Tests and why), index row 🔎 + PR, optionally FuzzBencode in the CI fuzz step (cheap), open the PR, check CI.
> - **Next step:** write the docs, open the PR ("08: Torrents via your own client", Refs #4), check CI on the final commit.
