# Threat model

This is the starting point for finding and fixing holes. Each row names the
threat, how rdl blocks it, and the test that proves it. If you find a gap, add a
failing test first ([SECURITY.md](SECURITY.md)).

Assets to protect: the files on the PC, the private network around it (router,
NAS, cloud metadata), and the PC itself (nothing downloaded is ever run).

## Network (URL policy, `internal/policy/urlpolicy.go`)

| Threat | Defence | Test |
|---|---|---|
| `file:`, `ftp:`, `smb:`, `data:`, `javascript:`, UNC or scheme-relative URLs | Only `http`/`https` are accepted, and UNC (`\\`) and `//` are rejected before parsing | `TestCheckRawURL` |
| Credentials in a URL leak into logs | Any userinfo is rejected | `TestCheckRawURL` |
| Private, loopback, link-local, CGNAT/Tailscale or multicast targets (SSRF) | Default blocked list from spec §6.4, plus TEST-NETs, `fec0::/10`, `100::/64`, `2001:db8::/32` | `TestCheckIPBlocked` |
| IPv4 hidden inside IPv6 (`::ffff:`, `::a.b.c.d`, NAT64 `64:ff9b::/96` and `64:ff9b:1::/48`, 6to4, Teredo) | Embedded IPv4 is extracted and checked too | `TestCheckIPBlocked` |
| Odd spellings: `2130706433`, `0x7f000001`, `0177.0.0.1`, `127.1`, trailing dot | `ParseHostIP` reads them the way inet_aton does and checks the result | `TestOddIPSpellings`, `TestCheckRawURL` |
| `localhost`, `*.localhost` | Treated as 127.0.0.1 | `TestCheckRawURL` |
| DNS rebinding | `net.Dialer.Control` checks the actual socket address of every connection | `TestDialControlBlocksRebinding` |
| Redirect to a private address or another scheme | `CheckRedirect` and the transport re-check every hop, up to 10 hops | `TestRedirectToPrivateBlocked`, `TestRedirectLimit` |
| System proxy routes around the dial check | `Transport.Proxy = nil`. With rdl's own `proxy:` set, the target name is resolved and checked first. | `TestSystemProxyIgnored`, `TestProxyPrecheck` |
| A remote user loosens the rules | `allow-private`, `domain_allowlist` and `proxy` are changed only by the CLI at the PC; the command dispatcher has no config commands | `TestRolesAndOwnership` (config command unreachable) |
| Parser confusion | Fuzzing: every URL the policy accepts is http(s), has no userinfo, and is not a private literal | `FuzzCheckRawURL` |

**Known gaps**
- With `proxy:` configured, the check uses rdl's own DNS answer. The proxy
  resolves the name again, so a rebinding attacker could win that race. Only use a
  proxy you trust.
- A *public* host that proxies to private resources (an open redirector you
  control on the internet) can't be detected. This is out of scope.

## Filesystem (path policy, `internal/policy/pathpolicy.go`, `filename.go`)

| Threat | Defence | Test |
|---|---|---|
| `..`, absolute paths, drive-relative paths escaping the save folders | The path is cleaned and resolved, then must lie inside a resolved root | `TestResolveDir` |
| Symlink or junction escape | `RealPath` (EvalSymlinks; on Windows `GetFinalPathNameByHandleW`, which also resolves junctions) runs before the check | `TestSymlinkEscape` |
| Folder swapped for a link between the check and the write | `CheckFinalPath` re-resolves the folder before the part file opens and before the rename, and refuses if the real path changed | `TestSwapFolderRace` |
| Writing into Startup, Windows, Program Files, Start Menu, rdl's own folders, or the owner's `deny` list | Always-forbidden list (`DefaultForbidden`) plus `deny`, applied even inside a root. `rdl roots add` also refuses roots that overlap them. | `TestResolveDir` |
| Creating folders silently | `ResolveDir` never creates; `mkdir` is explicit, cleaned and depth-limited | `TestResolveDir`, `TestMkdirAndList`, `TestSaveFolderVanishes` |
| Overwriting an existing file | `ReserveUniqueName` reserves a name with `O_EXCL` (`name (1).ext`) and the rename goes onto that placeholder | `TestNeverOverwrite`, `TestReserveUniqueName` |
| Hostile names from the URL or `Content-Disposition`: directories, `:` (ADS), `<>"|?*`, control characters, reserved names, trailing dots and spaces, bidi overrides, zero-width characters, overlong names | `SanitizeFilename` | `TestSanitizeFilename`, `FuzzSanitizeFilename`, `TestContentDispositionNameIsSanitized` |
| A crafted file executed by rdl | rdl has no exec, shell, "open when done" or extraction anywhere. On Windows the MOTW `Zone.Identifier` (ZoneId=3) is written. `block_extensions: block` refuses executable types. | code review; `TestBlockedExtension` |
| A file's content leaks out | No code path returns file content; `verify` returns only the hash, and `ls` shows names only (and file names only if `browse_show_files`) | `TestMkdirAndList` |

**Known gaps**
- Unicode NFC normalisation isn't done yet (it needs `golang.org/x/text`). Visually
  confusable names in different normalisation forms are possible. Bidi and format
  characters *are* removed.
- `.lnk` targets are not followed. rdl never treats a `.lnk` as a folder, so this
  is safe, but the spec mentions it.
- The final rename re-check narrows the race window but doesn't close it. Closing
  it fully needs handle-relative APIs (openat / `NtCreateFile` with a root
  handle), which is planned.

## Smart destinations (`internal/places`, task 02)

rdl remembers which folder the user chose for which site and kind of file, and
suggests it next time.

| Threat | Defence | Test |
|---|---|---|
| A suggestion points outside the save folders (a recorded folder that was outside, later denied, hidden, or replaced by a link) | Every suggested folder, parent and child is re-checked with `ResolveDir` each time; failing ones are silently skipped. The store never widens access: it only ranks folders the path policy already allows. | `TestNeverSuggestsOutsideSaveFolders`, `TestDeletedFolderSkipped`, `TestChildrenUsesPathPolicy` |
| An agent (or a prompt-injected page it read) teaches rdl to send future downloads somewhere | Only owner and user choices are learned; an agent's `to` is never recorded. Marking parents is owner-only. `add` never picks a folder by itself. | `TestAddLearnsOnlyExplicitUserChoices`, `TestParentOwnerOnly`, `TestSuggestFolder` |
| `rdl move` overwrites a file or moves it out of the save folders | The target folder goes through `ResolveDir`, the name through `ReserveUniqueName` (`name (1).ext`) and `CheckFinalPath` right before the rename; the source must still pass `CheckFinalPath`. Git repositories are refused. Users and agents move only their own jobs. | `TestMove`, `TestMoveRefusals` |
| The choice history leaks browsing habits | `places.json` holds only sites, first path folders, categories and folder paths (no full links, no file contents) and lives in the user-only state folder (`0600`, folder `0700` on Linux/macOS) | `TestCorruptFileTolerated` (mode check) |
| A damaged `places.json` breaks downloads | A missing or corrupt file is read as empty and rewritten atomically on the next choice | `TestCorruptFileTolerated` |
| A hostile `places.json` (huge, `..` paths, paths outside the save folders, `\\server\share` on Windows) | Files over 4 MB are not read (treated as empty). Recorded folders and parents are only resolved when they lie inside a save folder on paper, so rdl never even stats other paths; the rest still goes through `ResolveDir`. | `TestHostileFile` |
| `rdl move` races with itself, or the target is on another drive | Moves run one at a time inside rdl (on Windows two renames of one file can both succeed), and the CLI's `move` holds the single-instance lock; a file that vanished meanwhile is reported as gone. A cross-drive rename (EXDEV / `ERROR_NOT_SAME_DEVICE`) is refused with a clear message, nothing is copied. On the same volume the Mark of the Web stream moves with the file. | `TestConcurrentMoves`, `TestMoveErrorMessages`, `TestMoveKeepsMarkOfTheWeb` (Windows) |

## Favorite folders (`internal/favorites`, `PathPolicy.validFavorites`)

Pinned folders become save folders without the owner typing `rdl roots add`.
That is acceptable because pinning happens at the PC, by the owner. Still:

| Threat | Defence | Test |
|---|---|---|
| A pinned drive root (`C:\`, `/`) or the home folder opens everything below it | Volume roots, the home folder and any parent of it are never used | `TestFavorites` |
| Writing into hidden or config folders (`.config`, `.ssh`, `AppData`, PowerShell profile folders) inside a favorite | Hidden path components are refused below every save folder; AppData, `Documents\WindowsPowerShell` and `Documents\PowerShell`, `~/.config` and `~/.local` are always forbidden; file names can't start with a dot | `TestFavorites`, `TestHiddenFolderInsideRoot` |
| A pinned system folder | The forbidden and deny lists apply to favorites too | `TestFavorites` |
| Reading Quick access needs PowerShell | Fixed script string, absolute `%SystemRoot%` path, `-NoProfile -NonInteractive`, 10 s timeout; no user input reaches it | code review |

## Content policy (`internal/policy/sitepolicy.go`)

| Threat | Defence | Test |
|---|---|---|
| Stream ripping (rdl is not built for piracy) | Streaming services are refused on every hop, including redirects. The list is built in and can only be extended. The line is "a file the server hands over, which a browser would save", so direct file links on any other site are allowed. | `TestStreamingSitesBlocked` |
| Saving encrypted MEGA data as if it were the file | MEGA links get a "not supported yet" explanation | `TestStreamingSitesBlocked` |
| HLS/DASH playlists | Refused by extension in the URL and by `Content-Type` at probe and download time | `TestStreamingSitesBlocked`, `TestStreamPlaylistDownloadRefused`, `TestProbeContents` |
| A disguised program (`photo.jpg` that is an `.exe`) | `probe` and `get` read the first bytes and warn; the MOTW still applies | `TestSniff`, `TestProbeContents` |
| ZIP entries with `../` or absolute paths (zip-slip) | `probe` warns. rdl never extracts. | `TestListZipOverHTTP` |
| Probe reads too much of a hostile file | The sample is 64 KB; ZIP listing has a budget (8 MB, 24 requests); safetensors headers are capped at 32 MB | `TestListZipOverHTTP` |

## Git repositories (`internal/gitdl`)

Git does its own networking, so rdl's dial-time IP check doesn't cover it.
Instead:

| Threat | Defence | Test |
|---|---|---|
| Git used for SSRF or local file access | Only `https://` links on allowlisted public hosts (`git_hosts`) with a strict owner/repo shape; `protocol.allow=never` except https; `http.followRedirects=false`; no userinfo or port | `TestDetect`, `TestCloneSafety` (`ext::` refused) |
| Argument injection via branch names (`--upload-pack=...`) | Refs are validated (no leading `-`, no `..`) and passed as `--branch=<ref>` after the options, with the URL after `--` | `TestDetect` |
| Code execution from the clone | No hooks (`core.hooksPath` and the template point to an empty folder), `core.fsmonitor=false`, no submodules, `core.symlinks=false` (symlinks become plain files), `core.protectNTFS`; rdl never runs anything inside | `TestCloneSafety` |
| Credential leaks or hangs on prompts | `credential.helper=` (empty), `GIT_TERMINAL_PROMPT=0`, no askpass. Public repositories only. | code review |
| Corrupt objects | `transfer.fsckObjects=true` | |

**Known gaps:** Git LFS (if installed) fetches large files from the host's LFS
server through `git-lfs`. The Mark of the Web is written on every checked-out
file on Windows, but not inside `.git`.

## Integrity (engine)

| Threat | Defence | Test |
|---|---|---|
| Server ignores Range, so the whole file gets appended to the partial | A `200` to a ranged request truncates to 0 first | `TestServerIgnoresRangeRestartsFromZero` |
| Wrong `Content-Range` start | Partial is discarded, resume turned off for the job | `TestWrongContentRangeNoCuts` |
| File changed on the server mid-download | `If-Range` plus an ETag/Last-Modified/total-size comparison, then restart with a notice | `TestFileChangedOnServer` |
| Compressed transfer | `Accept-Encoding: identity`. If gzip is sent anyway, it is decoded and the job is marked non-resumable. | `TestGzipTransfer` |
| Multipart byteranges | Treated as non-resumable | `TestMultipartNotResumed` |
| HTML error or login page saved as the file | `text/html` for a non-HTML name fails the job | `TestHTMLErrorPageFails` |
| Truncated or extended data | Expected size is enforced; extra bytes cause a restart | `TestResumeAfterCuts` |
| Wrong file (tampered, or the wrong link) | Expected SHA-256 from the user, the server (`X-Linked-ETag`, e.g. Hugging Face) or a manifest. A mismatch discards the data and the file is never moved into place. | `TestChecksumMismatchFails` |
| Ratchet appends to a part that came from a different file | The saved part is re-hashed in memory as the server re-sends it and compared with the saved SHA-256 state before anything is appended; a mismatch, a different size or validators, or a shorter file restarts. After `relink` without a known hash, the part is verified first. | `TestRatchetDetectsChangedFile`, `TestRelinkExpiredLink` |
| Server answers ranges wrongly in a loop | `RangeBroken` is saved and rdl stops asking for ranges | `TestWrongContentRangeNoCuts` |
| Crash or power cut | fsync, then a journal write with hash state; on start, truncate to the checkpoint | `TestCrashRecovery` (20 kills plus garbage after the checkpoint) |
| Stalls, slow links | Stall watchdog (default 2 min), low-speed limit | `TestStallReconnects` |
| Expired signed URL | The original URL is requested again on every attempt | `TestSignedURLExpiry` |

## Access (command layer, `internal/command`)

| Threat | Defence | Test |
|---|---|---|
| One remote user controls another's jobs | Non-owners see and control only their own jobs | `TestRolesAndOwnership` |
| An AI agent powers off the PC | Power commands are denied to `agent` unless `power.agent_can_power` is set | `TestRolesAndOwnership` |
| An AI agent (MCP) oversteps | MCP calls run as `mcp:<client>` with the `agent` role through the same dispatcher: no power tools exposed, no config, own jobs only, unknown arguments rejected | `TestProtocolBasics`, `TestCancellationAndOwnership` |
| `wait` leaks other users' jobs | An identity with no jobs gets "no jobs"; the engine is never asked to wait on "all jobs" for a non-owner | `TestWaitNeverLeaksOtherJobs` |
| Command flooding | Per-identity token bucket (`CommandsPerMinute`) | `TestRateLimit` |
| No accountability | Every state-changing command and every finished or failed download goes to the append-only audit log, with rotation | `rdl audit` |
| Signed-URL secrets leak through the audit log | `Audit.Log` (the single write path) redacts the values of signature/token/credential query parameters and URL passwords, in the URL field and in links quoted inside the result text (error messages). The journal keeps the full URL to resume, in the user-only state folder. | `TestRedactURL`, `TestRedactText`, `TestAuditRedactsURL`, `TestJournalKeepsFullURL` |

## Background service (`rdl serve`, `internal/api`, task 03)

| Threat | Defence | Test |
|---|---|---|
| Another program or user on the network controls rdl | No TCP listener at all: the API is only a Unix domain socket in the user-only state folder, chmod `0600` (on Windows the state folder's ACL is user-only) | `TestFilePermissions` |
| Another local account connects to the socket before its chmod | `Listen` tightens an existing state folder to `0700` (one made by hand is often `0755`) before creating the socket, and refuses a folder owned by another account | `TestListenTightensStateDir` |
| Another local account (or a page in the browser) sends commands | Every request needs the random 256-bit token from `rdl.token` (`0600`, new on every start), compared in constant time; missing or wrong → 401 | `TestAuthRequired`, `TestFilePermissions` |
| A client claims more power than its credential | `X-Rdl-Identity`/`X-Rdl-Role` can only *lower* the role (owner → user → agent); `owner`, unknown roles, an identity without a role or a malformed identity → 403. Credentials are checked by `Authenticator`s, so later ones (web session, pairing) map to a fixed role. Only the owner may name another identity; a user-role credential keeps its own (so `web:bob` can't act as `web:alice`) | `TestUpgradeRejected` |
| An agent connected through the service oversteps | `rdl mcp` acts as `mcp:<client>` with the agent role; the shared dispatcher then applies own-jobs-only, no owner commands (`parent`, `limit`), no power, rate limits and the audit log; only the owner can stop the service | `TestDowngradeToAgent`, `TestMCPThroughService` |
| The event stream leaks other users' downloads | `/v1/events` sends a job's events only to the owner and to the identity that added the job | `TestEventsDoneAndFiltered` |
| Huge or malformed requests | Bodies over 1 MB → 413; unknown fields, trailing data or no command name → 400; header read timeout | `TestBadRequests` |
| A cancelled client leaves work running | `wait` runs on the request's context, so a closed connection ends it; stopping the service cancels every open request | `TestWaitStopsOnDisconnect` |
| A second service takes over a live one's socket | The single-instance lock is taken first, and a socket file is only removed when nothing answers on it; a crashed service's socket is replaced | `TestStaleSocket`, `TestServiceAndClientMode` |
| Secrets in the service log | The token is never logged; every log line goes through `RedactText`; the log is `0600` and rotates at 10 MB (3 kept) | `TestServiceAndClientMode`, `TestRotatingFile` |

**Honest limit:** a program already running as your user account can read
`rdl.token` just like you. The OS account is the boundary, as for every app.

Pairing, web login, CSRF and Host checks arrive with tasks 04 and 06; their
tests will be added here.
