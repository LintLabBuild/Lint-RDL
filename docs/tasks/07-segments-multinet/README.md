# 07 · Parallel segments + multiple networks
**Status:** 🔶 merged (real multi-uplink speed test pending on the PC) · **Issue:** #2 · **PR:** [#20](https://github.com/LintLabBuild/Lint-RDL/pull/20)

## Goal
One connection often doesn't fill the line, because many servers cap each
connection. People with Wi-Fi + Ethernet + a phone hotspot can't add their
bandwidth together. Both are now possible, opt-in, without risking the file.

## What was built
- **Parallel segments** (`internal/engine/segment.go`; journal state in
  `internal/state/journal.go`: `Job.Segments`, `SegOff`, `Seg`):
  - Opt-in: `--segments N` per job, `segments_per_file`, per-host
    `segment_hosts`. Default stays one connection.
  - Used only when a 1-byte probe proves ranges work (`206` with a matching
    `Content-Range`), the size is known and a strong ETag or Last-Modified
    exists; otherwise the existing single-stream path runs (ratchet,
    missing-only and restart unchanged) and the job remembers `seg_off`.
  - One preallocated `.part`, `WriteAt` per segment. The journal keeps
    `{start, end, done}` per segment; every `chunk_mb`, fsync then journal.
  - Work stealing: a free connection takes half of the largest remaining
    range (minimum 1 MB). Ranges are handed out under a lock and only split
    after the bytes already being written.
  - SHA-256: the in-order durable prefix is hashed at checkpoints (hash state
    in the journal), the rest from disk at the end; then the unchanged
    `finish` (size, expected SHA-256, rename, Mark of the Web).
  - Every segment sends `If-Range`. `200`, `416`, a new ETag/Last-Modified or
    size: all segments stop, the part is wiped, restart from 0 with a notice, with one connection (no restart loop).
    Wrong `Content-Range`, multipart, compression, or ranges ignored with the
    same validators: keep the in-order prefix and continue with one
    connection (resume mode applies).
  - `max_connections_per_host` (default 4, shared by all jobs, single-stream
    included). 429/503: the job drops one connection (saved in the journal)
    down to one, then honours `Retry-After`. 401/403/404: stop all, same
    handling as single-stream.
  - Progress, speed, ETA, pause, resume, cancel, relink, disk full, stall
    (per connection) and the low-speed rule (whole job) work as before;
    `JobView.Conns` shows the live connection count. Relink and a lower
    segment count turn a job back into single-stream, keeping the prefix.
  - Single-stream partial downloads continue in segments when their
    validator still matches (the saved part becomes the first range).
- **`internal/netif`**: lists adapters (name, index, addresses, up,
  loopback, VPN/tunnel hint, default route + gateway, metered hint). Linux:
  `/proc/net/route` and `/proc/net/ipv6_route`, `/sys/class/net` for tun/
  WireGuard. Windows: `GetAdaptersInfo` (gateway, description, type).
  macOS: default route unknown. `Select` implements `interfaces: auto | [names]`
  and `metered: avoid | allow`.
- **Pinning** (`netif.Control`, chained after the URL policy's check in
  `policy.ClientOptions.Pin`): Linux `SO_BINDTODEVICE`, falling back to the
  source address with a one-time `setcap` hint on EPERM; Windows
  `IP_UNICAST_IF` (network byte order) / `IPV6_UNICAST_IF`; macOS
  `IP_BOUND_IF` / `IPV6_BOUND_IF`. `Dialer.LocalAddr` is the adapter's
  address. Segment clients use HTTP/1.1, so each range gets its own TCP
  connection.
- Scheduling over adapters: connections take adapters in turn; work stealing
  gives the faster one more; an adapter failing 3 times without data is
  dropped for the attempt and rejoins on the next one.
- `mptcp: true` → `Dialer.SetMultipathTCP(true)`.
- CLI and config: `--segments`, `rdl net list [--json]`, keys
  `segment_hosts`, `max_connections_per_host`, `interfaces`, `metered`,
  `mptcp` (`internal/config`, `cmd/rdl/net.go`).
- Docs: [NETWORK.md](../../NETWORK.md), USAGE, CONFIG, THREATS, README, and a
  hardware checklist in [HANDOFF.md](../../HANDOFF.md).

## Not done / limits
- **Real multi-uplink speed test**: needs the owner's PC with two uplinks
  (checklist in HANDOFF.md). Only simulated here with loopback addresses.
- **Mirrors** (`--mirror`): left out. Mixing sources is only safe with a
  known SHA-256, and blaming a bad mirror needs per-segment hashes; better as
  its own task.
- Windows' own "metered connection" setting is not read (it needs WinRT);
  the hint comes from the adapter type and description.
- macOS: default routes aren't read (so `auto` picks nothing) and pinning is
  untested.
- `rdl net setup` (printing the policy-routing commands) is not built;
  NETWORK.md shows them.
- On Windows, NTFS zero-fills the gap when a segment writes far into a new
  large file, which can slow the first seconds on hard disks
  (`SetFileValidData` needs admin).
- A job's connection count lowered by 429/503 stays lowered for that job.
- Segments are not offered in the MCP tools, the web UI or Telegram yet (they
  use the config defaults).

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestSegmentsCorrectForN1to8` | Correct file and SHA-256 for 1..8 segments; N>1 really uses N ranges; N=1 is the old path | The basic promise, for every split |
| `TestSegmentsRandomCuts` | Each request is cut at a random point; segments resume their own range | Flaky connections must never corrupt or lose data |
| `TestSegmentsCrashRecovery` | 20 kills at random points, garbage written after every segment's checkpoint; the final SHA-256 matches | Crash safety with out-of-order data and the saved prefix hash |
| `TestSegmentsETagChangeRestarts` | The file changes mid-download: every segment stops, restart from 0, the result is entirely the new version | Never mix two versions |
| `TestSegmentsChangedRestartDoesNotLoop` | A server that answers the probe but 416 to every other range: one restart, then one connection, correct file | Without it the job restarted in segments forever, with no wait, re-downloading every time (found in review) |
| `TestSegmentsJournalWrittenIsInOrderPrefix` | While segmented, the journal's `written` is the in-order durable prefix; a job whose segment state is dropped (an older rdl) still ends with the right file | `written` used to be the sum of scattered segments: any path ignoring `seg` continued from there over holes and finished a wrong file (found in review) |
| `TestSegmentsServerIgnoresRangesFallsBack`, `TestSegmentsNoValidatorsFallsBack`, `TestSegmentsWrongContentRangeFallsBack` | No ranges, no validators or wrong `Content-Range`: one connection, correct file | Segments only when they are safe |
| `TestSegmentsBusyServerUsesFewerConnections` | 429s lower the job to 2 connections and it still completes | Be nice to servers that limit connections |
| `TestSegmentsWorkStealing` | A slow first range gets split several times by the fast connection | Fast connections/adapters do more of the work |
| `TestSegmentsPauseResumeCancel` | Pause keeps segment progress, resume finishes, cancel deletes the part | Same controls as single-stream |
| `TestSegmentsDiskFullPausesAndResumes` | DiskGuard stub: paused-disk, then completes in segments | Disk-full handling is unchanged |
| `TestSegmentsMaxConnectionsPerHost` | Two 4-segment jobs with a limit of 3: never more than 3 requests open | The limit is shared across jobs |
| `TestSegmentsFromSingleStreamPart` | A part saved by one connection is kept and not requested again | No re-download when segments are turned on later |
| `TestSegmentHostsConfig`, `TestNewSegState` | Host override order; splitting; prefix; conversion back to one stream | The pieces the engine relies on |
| `TestSegmentsSpreadOverAdapters` (Linux) | Two simulated adapters (source 127.0.0.1 and 127.0.0.2): both carry segments | Spreading works |
| `TestSegmentsDropFailingAdapter` (Linux) | An adapter that can't connect is dropped; the other finishes | Unplugging a hotspot must not stop the download |
| `TestSegmentsAdapterSelectionErrorRetries` | If no chosen adapter is usable, nothing is sent and the job fails after its attempts | No silent fallback to another route |
| `TestParseProcRoute`, `TestParseProcIPv6Route` | Default routes and gateways from fixture files; reject routes ignored | Linux adapter detection |
| `TestListDoesNotCrash` (Linux + Windows CI) | Listing adapters works on the real OS | Windows `GetAdaptersInfo` code runs in CI |
| `TestSelect`, `TestSourceAddr` | auto skips loopback, VPN, metered, down, no-route, and pins nothing while a VPN is up (review fix); names include VPNs; missing names fail clearly | Config semantics and safety (VPN only explicit) |
| `TestPinLoopback` (Linux + Windows CI) | A connection pinned to the loopback adapter reaches a local server (Windows: `IP_UNICAST_IF`) | Pinning really works on each OS |
| `TestPinFallbackLinux`, `TestNeedCapFallbackUsesSourceAddr` | Without `CAP_NET_RAW`: one warning with the `setcap` command, the source address is used; without an address, a clear error | The documented Linux fallback |
| `TestPinMissingAdapterFails` | Pinning to a missing adapter fails and names it | Clear errors |
| `TestPinKeepsSSRFCheck` | With pinning on, a private target is still refused, before the pin runs | The SSRF check must stay on every connection |
| `TestSegmentAndNetworkConfig` | Parse, render round trip, defaults, validation of the new keys | Config can't silently go wrong |
| `TestNetList`, `TestGetWithSegments` | `rdl net list` (also with a missing adapter in config), `rdl get --segments 4` end to end, bad `--segments` refused | The CLI works |

## Try it
```sh
rdl net list
rdl get https://huggingface.co/<repo>/resolve/main/<file> --segments 4
rdl config set interfaces auto        # or "[Ethernet, Wi-Fi]"
go test -race -run 'Segment|Pin|Select' ./internal/engine ./internal/netif ./internal/policy
```

## Review
**Verdict: APPROVE WITH NOTES** (three problems found and fixed on the branch).

**Checked**
- Integrity: the order of write, fsync and journal for every segment,
  including after work stealing. `done` comes from a `pos` snapshot taken
  before the fsync, and a split only happens at or after `claim`. Crash
  between `WriteAt` and the journal; sparse preallocation (only bytes
  under `done` count); `Valid()` on resume; the prefix hash
  (`Hashed <= Prefix`) and the final size/SHA check; `finish` and cancel
  clearing `seg`.
- Validators: `200`/`416`/new ETag or size stops everything. Workers that
  are still running only write data the old validator matched, and the
  part is truncated after `wg.Wait`. The fallback keeps only `Prefix()`,
  which is contiguous and either hashed or re-hashed by `openPart`.
- Single-stream path: the only changes are the host slot and the first
  adapter (when `interfaces` is set). The ratchet,
  missing-only, restart and relink tests pass unchanged. The host slot has
  no hold-and-wait cycle: slots are only taken inside an attempt, and
  each holder holds one slot.
- `-race -count=10` on the segment tests, `-count=3` on engine/netif/policy.
  A goroutine count before and after pause/cancel/Close of segmented jobs
  showed no leak (a local check, not committed). Sizes 0, 1, below
  2×min-segment, not divisible, and 16 segments on 2 min-segments are all
  correct.
- Pinning runs only after the SSRF check, and binding the source address
  doesn't change the destination check. The EPERM fallback, Windows
  `IP_UNICAST_IF` (network order) and `IPV6_UNICAST_IF` (host order), and
  `GetAdaptersInfo` buffer handling are correct. The `/proc` parsers
  bound-check their fields. MPTCP falls back by itself.

**Found and fixed**
1. **Restart loop.** A server that answers the probe but sends `416` or a
   new ETag on the other ranges made the job restart in segments forever,
   with no wait, re-downloading every time. After a "changed" restart the
   job now continues with one connection
   (`TestSegmentsChangedRestartDoesNotLoop`).
2. **Journal `written` overclaimed.** It was the sum of scattered segments.
   Any path that ignores `seg` (an older rdl, future code) read it as
   "bytes 0..written are on disk", continued over holes and finished a
   wrong file. It is now the in-order prefix, and progress still shows all
   saved bytes (`TestSegmentsJournalWrittenIsInOrderPrefix`).
3. **`interfaces: auto` bypassed an active VPN.** It pinned connections to
   Wi-Fi/Ethernet, so downloads skipped the VPN and showed the real
   address. While a VPN/tunnel adapter is up, `auto` now pins nothing
   (`TestSelect`, `rdl net list` explains it).

**Open items (not blocking)**
- A job waiting for a host slot holds a `max_parallel_jobs` place and
  shows "running, 0 B/s". A segment holds its slot for its whole range, so
  a second job on the same host can wait a long time (now documented in
  NETWORK.md). Possible fix: cap each segment request (for example 64 MB)
  so slots rotate.
- A checkpoint that completes a slow first range hashes the newly
  in-order part from disk inside the checkpoint lock, and can't be
  cancelled. On a big file and a slow disk, a pause waits for that hash.
- Single-stream jobs with `interfaces` set always use the first adapter.
- The probe treats a `200` without a saved part as "no ranges" and sets
  `seg_off` for good, even if only one CDN edge ignored the range.

