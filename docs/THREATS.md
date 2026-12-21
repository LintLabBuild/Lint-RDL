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
| A remote user loosens the rules | `allow-private`, `domain_allowlist` and `proxy` are changed only by the CLI at the PC. The dispatcher's only config command, `setup` (save folders, network, secrets), is owner-only and at-the-PC-only | `TestRolesAndOwnership` (config command unreachable), `TestAtPCActionsRefusedRemotely` |
| Parser confusion | Fuzzing: every URL the policy accepts is http(s), has no userinfo, and is not a private literal | `FuzzCheckRawURL` |
| Pinning a connection to a network adapter skips the SSRF check | The pin runs in the same `Dialer.Control` hook, only after the address check passed; it can't replace it | `TestPinKeepsSSRFCheck` |
| A VPN or tunnel adapter is used without the owner knowing | `interfaces: auto` never picks VPN/tunnel adapters, loopback, or adapters without a default route; a VPN is used only when listed by name | `TestSelect` |
| `interfaces: auto` routes downloads around an active VPN (pinned to Wi-Fi/Ethernet), showing the real address | While a VPN/tunnel adapter is up, `auto` pins nothing and the OS routes as usual; only adapters listed by name are pinned | `TestSelect` |
| Pinning to a missing adapter silently uses another route | A missing adapter fails the pin with its name (no source address to fall back to), and `Select` reports missing adapters | `TestPinMissingAdapterFails`, `TestSelect`, `TestNetList` |
| Too many connections get the owner's address banned | Segments are off by default; `max_connections_per_host` (4) is shared by all jobs; 429/503 lowers the job's connection count | `TestSegmentsMaxConnectionsPerHost`, `TestSegmentsBusyServerUsesFewerConnections` |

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
| A crafted file executed by rdl | rdl never runs or opens a downloaded file, and has no shell, "open when done" or extraction ("Open folder" starts only the file manager, see the browser section). On Windows the MOTW `Zone.Identifier` (ZoneId=3) is written. `block_extensions: block` refuses executable types. | code review; `TestBlockedExtension` |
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

The Setup **Browse…** list (`setup browse`) shows folder names anywhere on the PC, so it is an at-the-PC-only setup action: a phone or tunnel is refused (`TestAtPCActionsRefusedRemotely`), and it never lists files.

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
| Segments mix pieces of two versions of a file | Segments only with a strong ETag or Last-Modified, a known size and a real `206`; every segment sends `If-Range`; a `200`, `416`, a new ETag/date or size stops every segment and restarts from 0 | `TestSegmentsETagChangeRestarts`, `TestSegmentsNoValidatorsFallsBack` |
| A segment writes outside its range, or two segments write the same bytes | Each range is handed out under a lock; work stealing only splits after the bytes already claimed, and a connection never writes past its (possibly shortened) end | `TestSegmentsWorkStealing`, `TestSegmentsCorrectForN1to8` |
| Crash during a segmented download | fsync, then the journal records each segment's durable bytes and the hash of the in-order prefix; bytes past a segment's checkpoint are downloaded again | `TestSegmentsCrashRecovery` (20 kills plus garbage after every segment's checkpoint) |
| Server answers segment ranges wrongly | The job falls back to one connection, keeping only the in-order prefix | `TestSegmentsWrongContentRangeFallsBack`, `TestSegmentsServerIgnoresRangesFallsBack` |

## Access (command layer, `internal/command`)

| Threat | Defence | Test |
|---|---|---|
| One remote user controls another's jobs | Non-owners see and control only their own jobs | `TestRolesAndOwnership` |
| An AI agent powers off the PC | Power commands are denied to `agent` unless `power.agent_can_power` is set; MCP lists `when_done` / `cancel_power` only then, never a "power now" tool | `TestRolesAndOwnership`, `TestPowerNowConfirmCancelAndRoles`, `TestPowerToolsOnlyWhenAllowed` |
| Someone else powers off the PC (a paired Telegram user, the browser extension, a web user) | Power commands are owner-only in the dispatcher (users never); Telegram asks Confirm first and its buttons work only for the owner who got them; the extension's allowlist has no power command | `TestPowerNowConfirmCancelAndRoles`, `TestPowerFlow`, `TestAllowlistAndIdentity` |
| A power action fires by surprise | `power` needs `--confirm`; every action has a countdown (`power.countdown_seconds`, default 60) shown on every interface with a Cancel button that works until zero; new downloads during a when-done countdown stop it; armed actions are kept in memory only, so a restart cancels them; once the countdown reaches zero the action is `running` and nothing (new work, arm, power now) can start it a second time | `TestCancelDuringCountdown`, `TestActionRunsOnlyOnce`, `TestNewWorkStopsWhenDoneCountdown`, `TestPowerCLIViaService` |
| Who powered off the PC? | Every arm, cancel, countdown start and action (or its error) is in the audit log with the identity | `TestWhenDoneWithRealQueue`, `TestPowerCLIViaService` |
| The power command is hijacked | Fixed command lines with absolute paths and no shell (`%SystemRoot%\System32\shutdown.exe`, `/usr/bin/systemctl` or `/bin/systemctl`, else an absolute `PATH` match, `/usr/bin/pmset`); `powrprof.dll` loaded by full System32 path (no DLL planting); no user text reaches them | `TestWindowsExecutor`, `TestLinuxExecutorCommands`, `TestFindSystemctlPrefersStandardPath` |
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

Web login, CSRF and Host checks are below (task 04); pairing for more users
arrives with task 06.

## Web UI (`internal/webui`, task 04)

| Threat | Defence | Test |
|---|---|---|
| Someone on the network reaches the UI | Off by default; when on, it binds `127.0.0.1:8765`. A non-loopback `web.bind` (LAN, Tailscale IP, `0.0.0.0`) refuses to start without a remote access password; `0.0.0.0` logs a warning | `TestRefuseNonLoopbackWithoutPassword`, `TestWebThroughService` |
| A tunnel or reverse proxy exposes a password-less UI | Any request with a tunnel/proxy header (`CF-Connecting-IP`, `X-Forwarded-For`, `Forwarded`, `X-Real-IP`, `X-Forwarded-Proto`/`-Port`, `Via`, `Tailscale-User-*`, `Tailscale-Funnel-Request`, ngrok headers) is refused with 403 while no password is set, even with a valid login link. A forwarder that adds none of these and rewrites `Host` to `localhost` (plain `ssh -R`, a port forwarder) can't be told apart from this PC: set the password before any tunnel | `TestTunnelHeaders` |
| DNS rebinding (a site whose name resolves to 127.0.0.1) | `Host` must be the bind host, `localhost`, `127.0.0.1`, `::1` or listed in `web.hosts`; anything else → 421 before any routing | `TestHostAllowlist` |
| A website makes the browser send commands (CSRF) | Every non-GET request needs an `Origin` equal to the request's host:port (no Origin, `null`, another site or another local port → 403) **and** the session's random CSRF token in `X-Rdl-Csrf` (constant-time compare, checked by the handler and again by `SessionAuth`); the cookie is `SameSite=Strict` | `TestOriginAndCSRF` |
| Session theft or fixation | 256-bit random session ID, new on every sign-in, `HttpOnly`, `SameSite=Strict`, `Secure` over HTTPS (TLS or `X-Forwarded-Proto: https`); idle timeout 12 h, absolute 7 days, logout; kept in memory only | `TestSessionCookieFlags`, `TestSessionExpiry`, `TestSessionsExpiry` |
| Password guessing | Salted PBKDF2-SHA256, 600 000 rounds, constant-time compare, one hash at a time; per-address backoff after 5 failures (1 s doubling to 15 min), IPv6 counted per /64; the throttle check, the verification and the failure count run under one lock, so parallel guesses can't all slip past the check; failed login links count too | `TestPasswordHashVerify`, `TestLoginRateLimit`, `TestLoginRateLimitParallel`, `TestLoginRateLimitIPv6Prefix` |
| The password leaks from disk or logs | Only the hash, in `web-password` (`0600`) in the config folder, never in `config.yaml`; passwords and login codes are never logged | `TestPasswordHashVerify`, `TestWebThroughService`, `TestLoginCodeSingleUseAndExpiry` |
| A login link is reused, guessed or eaten by a link preview | 256-bit random, single use, 5 minutes, made only by the owner over the socket (`rdl web link`); opening the link only shows a "Sign in" button, the code is spent by that button's POST (Origin-checked), so chat previews can't sign in with it; the code leaves the address bar at once | `TestLoginCodeSingleUseAndExpiry`, `TestWebLinkRoute`, e2e |
| The desktop window skips the button (`#app`) | It only presses the same button for a link it just asked for over the owner-only socket. The code stays single use and short-lived, previews run no script, and a tunnel or `--host` link still never gets at-the-PC rights | `web.e2e.js` |
| XSS, injected or third-party code, clickjacking | CSP `default-src 'none'; script-src 'self'; style-src 'self'; ... frame-ancestors 'none'; base-uri 'none'` plus `nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY` on every response (pages, files, API, errors); no inline scripts or styles; all assets embedded with `go:embed`; server text (file names, links) only ever goes into `textContent`; the scripts contain no HTML or code sinks (`innerHTML`, `eval`...) | `TestSecurityHeadersEverywhere`, `TestNoHTMLSinksInScripts`, e2e (no CSP violations; hostile `<img onerror>` folder name and a 200-character file name render as text without overflow) |
| The browser session does more than the owner at the PC should allow remotely | The web user is `web:owner` through the same dispatcher (audit log, path policy); `/v1/stop` and `/v1/web/link` don't exist on the web listener; settings change only through `setup` at the PC (next row); no file preview or download | `TestUnauthenticatedAPI` |
| A remote web request (tunnel, proxy, another device) tries an at-the-PC setting (remote access password, Telegram token, torrent client, save folders, network), even forged with a valid session, CSRF token and Origin | at the PC means the web session was opened with a **one-time secret link made at the PC** (`rdl web open`/`link` without `--host`, asked over the user-only socket); `Session.Owner` carries it. Password and tunnel (`--host`) sign-ins are never owner, so no address or header is guessed and a TCP forward gains nothing. The handler passes the mark in the request context. The dispatcher refuses every `setup` action except `status` unless `command.AtPC` holds (CLI owner, or web plus the per-request mark). Remote actions are an allowlist, so a new action is at-the-PC by default. The refusal is audited, and the runner checks again. Remote `status` is stripped to yes/no values and counts. Telegram, MCP and the extension are never at the PC; agents and users can't run `setup` at all | `TestSessionAtPC`, `TestNotAtPCWithoutSecret`, `TestCodesOwnerMark`, `TestAtPCActionsRefusedRemotely`, `TestOtherInterfacesNotAtPC`, `TestSetupRolesOverAPI`, e2e `setup.e2e.js` |
| Setup secrets (bot token, torrent password, remote access password, pairing code) leak through the UI, the API log or the audit log | Secrets arrive only in flags. The API log has name and arguments, the audit log `setup <action>` and the result. The runner replaces any typed secret in an error message with `[hidden]`. The pairing code is only in `Data`, and `status` only says set / not set. Storage is the CLI's: token 0600 (+ DPAPI on Windows), torrent password 0600, remote access password as a PBKDF2 hash | `TestStatusHasNoSecrets`, `TestActionsAtPC`, `TestAtPCActionsRefusedRemotely` |
| Unauthenticated API use | `/v1/command`, `/v1/events`, `/v1/health`, `/session` → 401 without a live session; the socket's bearer token is not accepted on the web listener | `TestUnauthenticatedAPI`, `TestSSEWithSession` |

**Honest limits:** sessions live in memory, so a service restart signs
everyone out. Behind a tunnel every browser arrives from the tunnel's address
and shares one failed-login budget (an attacker slows down the owner's
password attempts, not `rdl web link` at the PC). A tunnel must pass the
original `Host` header (Tailscale serve, cloudflared and ngrok do by default)
or the Origin check refuses changes. A TCP-mode forward (`ssh -L`/`-R`, `socat`, `tailscale serve --tcp`) no longer matters: settings need the PC's secret link, not a local-looking request.

## Browser extension and native host (`internal/nativehost`, `extension/`, task 05)

| Threat | Defence | Test |
|---|---|---|
| A website drives rdl through the browser | No port is opened: the browser starts `rdl native-host` and talks over stdin/stdout. Only the rdl extension may start it: the Chrome-type manifests list only its ID (`allowed_origins`, fixed by the public key in the extension manifest), the Firefox one only `rdl@lintlab` (`allowed_extensions`). Web pages can't message the extension (no `externally_connectable`) | `TestManifests`, `TestExtensionIDMatchesKey`, e2e |
| The extension (or a compromised copy) gets the owner's powers | The host always acts as `browser:<name>` with the **user** role (the name comes from a fixed list); the owner's token is downgraded on every request, so it sees and controls only its own jobs, and the dispatcher refuses owner and power commands | `TestAllowlistAndIdentity`, `TestNativeHostThroughService` |
| Commands the browser has no business sending | An allowlist in the host: probe, suggest, children, folders, ls, add (only `to`, `name`, `sha256`, `reason`, `kind`, `size`), list, status, pause, resume, cancel, retry, why, mkdir, remove, move, reveal, with an exact argument count; `move` and `reveal` work only on that browser's own finished jobs, and `move` only into the save folders; anything else (parent, relink, power, whoami, `dup`, `resume-mode`, unknown fields such as an `identity`) is refused before the service sees it | `TestAllowlistAndIdentity`, `TestNativeHostThroughService` |
| Oversized or broken messages | Messages over 1 MB are refused without being read (the connection ends); malformed JSON gets an error answer; arguments over 8 KB or with NUL are refused; an answer over 1 MB becomes an error (Chrome's limit); stdout carries only protocol frames (logs go to `native-host.log`) | `TestFraming`, `TestOversizeMessageAndAnswer` |
| "Open folder" runs a download | `reveal` takes a job ID, never a path; the job's saved path is re-checked, and only the file manager is started (`explorer.exe /select`, `open -R`, `xdg-open` on the folder), never the file. Refused for agents, Telegram and web sessions away from the PC | `TestReveal` |
| Secrets in logs | The host logs only identity, command and result, through `state.RedactText`; never arguments | `TestNativeHostThroughService` |
| Starting the service runs something unexpected | Only the absolute path of the running rdl with the fixed argument `serve`, no shell, stdin/stdout/stderr on the null device, detached (own session / process group) | `TestAutoStart`, `TestStartDetached` |
| A page script on github.com abuses the extension | The content script sends only `{type, url}` with a GitHub repository link it builds itself; the background accepts that shape only from a github.com content script, only `https://github.com/<owner>/<repo>[/tree/<ref>]`, and only opens the rdl window (the user still confirms), and only on a real click: the page's own `click()` on the injected button (or a fake Alt click for `alt.js`) is ignored (`isTrusted`). Extension pages alone may ask for a browser download, only of http(s) links | `lib.test.js` (validateMessage), e2e (i), `TestBuild` |
| Login cookies leak to rdl or other hosts | The extension never reads or sends cookies (no `cookies` permission); only the link and the page it came from are passed | `TestBuild` (permissions), docs |
| Injected HTML or remote code in extension pages | CSP `default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; …`; no inline scripts or styles; text from rdl and links goes in as text; the sources contain no `innerHTML`, `eval` or remote URLs | `TestBuild`, e2e (no console errors or CSP violations) |
| Broad permissions | Only `downloads`, `contextMenus`, `nativeMessaging`, `storage` and `https://github.com/*`; all-sites access only when the user turns on the Alt setting (and it is given back when turned off) | `TestBuild` |

**Honest limits:** any program running as the same user can start
`rdl native-host` and act as a browser user; it could already use the
socket and token as the owner. Chrome checks the extension ID, but an
unpacked copy with the same public key has the same ID; only the person at
the PC can load one.

## Telegram bot (`internal/adapters/telegram`, task 06)

| Threat | Defence | Test |
|---|---|---|
| A stranger finds the bot and sends commands | Only accounts on the paired list (`telegram-paired.json`, `0600`) are answered; everyone else is ignored silently, except `/pair` and `/start` (a short hint). A damaged list pairs nobody; only the `user` and `owner` roles are accepted from it | `TestUnpairedIgnored`, `TestStore`, `TestTelegramThroughService` |
| Guessing a pairing code | Codes come only from the owner at the PC (`rdl pair telegram`, owner-only API route `POST /v1/pair`), are 6 random digits, single use, valid 5 minutes, compared in constant time; 5 wrong codes lock that Telegram account **and** that chat out for 15 minutes (even the right code is refused meanwhile); 20 wrong codes from anyone cancel every open code; at most 5 open codes | `TestPairing`, `TestPairCodeLimits`, `TestPairRoute` |
| A paired user does more than allowed | Each account acts as `telegram:<id>` with its role through the shared dispatcher: own jobs only, rate limits, audit log; owner-only and power commands are refused for users. `rdl unpair` takes effect at the next message | `TestRolesAndGroups`, `TestAddSaveToAndProgress`, `TestTelegramThroughService` |
| Someone else's (or an old) button tap | Callback data is a random 16-character id mapped in memory to the action; bound to the account that got the message, refused from anyone else, expires after 15 minutes and when the download is added or cancelled | `TestCallbackBinding`, `TestAddSaveToAndProgress` |
| Messages sent on behalf of a chat (anonymous group admins, channel posts) or by bots pass as a paired user | Identity is `message.from.id` only; messages with `sender_chat` or from a bot are ignored | `TestSenderChatIgnored` |
| Two quick taps add a download twice; a stranger or paired user floods the bot | "Save to"/"Cancel" claim the session under a lock (second tap: expired); every account (paired or not, owners excepted) gets at most 30 messages and taps handled per minute, the rest is ignored silently; the dispatcher's command limit applies on top | `TestDoubleTapAddsOnce`, `TestFloodLimit` |
| A bug on one hostile message takes the service down | Each update is handled with `recover`: logged, the bot and downloads go on | `TestPanicInHandlerRecovered` |
| Hostile file names, links or server errors turn into markup (fake links, broken messages) | HTML parse mode; every user, server or disk text goes through `html.EscapeString` after control and bidi characters are removed and it is capped; link previews are off | `TestEscaping`, `TestHostileNameEndToEnd` |
| The bot is added to a group and leaks there | Group chats are ignored, also for paired users, unless `telegram.allow_groups: true`; even then strangers in the group get nothing (no hint) and `/pair` works only in a private chat | `TestRolesAndGroups`, `TestGroupsAllowed`, `TestGroupStrangersSilent` |
| Token theft from config, logs or backups | The token is never in `config.yaml`: `telegram-token` (`0600`) in the config folder, DPAPI-encrypted for the user on Windows. Go's network errors quote the URL (`/bot<token>/getUpdates`): the bot removes the token from every error, and `state.RedactText`/`RedactURL` remove any `<digits>:<secret>` bot token from every service log line and audit URL | `TestTokenStorage`, `TestRedactBotToken`, `TestPollLoopBacksOffAndHidesToken`, `TestTelegramThroughService` |
| An open port or webhook | Long polling only: outbound HTTPS to the fixed Bot API host with a plain client (timeouts; rdl's `proxy` if set) | by design |
| Flooding Telegram (and getting the bot banned) | At most 25 sends per second overall, 429 `retry_after` honoured, network errors back off 1 s → 1 min, a rejected token waits 5 minutes; one progress message per job, edited at most every 15 s (state changes: one edit per 3 s) | `TestRateLimit429`, `TestProgressThrottleAndFinal`, `TestPollLoopBacksOffAndHidesToken` |
| File contents leave the PC | The bot can only send text: names, sizes, types, paths, hashes, errors. It never reads, uploads or opens downloaded files | by design ([TELEGRAM.md](TELEGRAM.md#privacy-what-goes-to-telegram)) |

**Honest limits:** Telegram (the company) sees the links, file names and
folder paths in the chat. Whoever holds a paired phone, unlocked, controls
that account's downloads. Pending pairing codes and buttons are kept in
memory only: a service restart cancels them.

## Torrents (`internal/torrent`, task 08)

| Threat | Defence | Test |
|---|---|---|
| rdl becomes a piracy tool, or torrents reach the PC by surprise | Off by default (`torrent.client: none`): magnet links and "as torrent" requests are refused with `ErrTorrentOff`; only the owner turns it on at the PC. rdl has no BitTorrent engine, doesn't search and lists no sites | `TestTorrentOffByDefault`, `TestTorrentRefusedWithoutClient`, `TestTorrentCLI` |
| A remote user (Telegram, web, MCP, browser) adds torrents | Only the owner at the PC's command line (role owner, via `cli`) unless `torrent.remote: true`; probe of a magnet too. A local `.torrent` file is accepted only from the PC, always | `TestTorrentRemoteAdd`, `TestMagnetRefusedFromTelegram` |
| SSRF through the torrent client address (`torrent.url` pointing at the router, a NAS or cloud metadata) | The address must be `http`/`https`, without user info, query or fragment, and loopback (`127.0.0.0/8`, `::1`, `localhost`) unless `allow_remote_client`; the dialer re-checks the real address is loopback (no DNS tricks), redirects are never followed, no proxy; rdl only builds URLs under that one address | `TestCheckEndpoint`, `TestNoRedirectsNoPivot`, `TestTorrentSection` |
| `.torrent` link fetched from a private address | Fetched with the engine's policy-checked client (public addresses only, ≤ 10 MB, 1 min) | `TestTorrentLinkFetchAndProbe` |
| Hostile `.torrent` files: huge, deeply nested, millions of values, overlong numbers, bad structure | Bencode parser: ≤ 10 MB, depth ≤ 64, ≤ 2 million values, integers and lengths checked, sorted unique keys, nothing after the end; fuzzed | `TestRejectsMalformed`, `FuzzBencode` |
| A torrent's file paths escape the save folder (`..`, absolute, `\`, `:`) in a buggy client | Such torrents are refused before they are handed over | `TestRejectsMalformed` |
| Terminal escape sequences or confusing magnets (`dn`/`tr`/torrent names with control characters; two different `xt=urn:btih` values) | Control characters (C0, DEL, C1) in torrent names, file paths and magnet fields are refused, trackers with them dropped; a magnet with two different info-hashes is refused | `TestControlCharsAndConflictingXT` |
| The save folder is outside the save folders | `ResolveDir` at add time, re-checked (real path unchanged) before the hand-over | `TestTorrentSaveFolderPolicy` |
| The client password leaks (config, logs, journal, URLs, error messages) | Stored in `torrent-secret` (`0600`), never in `config.yaml`; sent only in the request body or Authorization header, never in a URL; every adapter error has the secret replaced by `***`; never printed by `setup`/`status` | `TestSecretFile`, `TestRedactsSecret`, `TestAdaptersFullCycle`, `TestTorrentCLI` (audit log, journal, output) |
| A cancel deletes someone's downloaded data | Cancel removes the torrent from the client and keeps the data; `--delete-data` is owner-only | `TestTorrentJobLifecycle`, `TestTorrentCancelDeleteData`, `TestTorrentRemoteAdd` |
| rdl reads or runs what the client downloaded | rdl never opens the files: done means the client reported it complete (its piece hashes), `verify` and `move` refuse torrent jobs | `TestTorrentJobLifecycle` |
| A down client makes rdl spin | Client errors use the normal back-off; wrong credentials fail the job | `TestTorrentClientDownBacksOff`, `TestTorrentWrongPasswordFails` |

**Honest limits:** the client itself talks to peers and trackers, which see
your IP address; that is how BitTorrent works and is the client's
business (use its own proxy/VPN settings). With `allow_remote_client: true`
over plain `http`, the password crosses the network in the clear: use
`https` or a tunnel.
