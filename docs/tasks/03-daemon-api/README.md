# 03 · Background service + local API (`rdl serve`)
**Status:** 🔎 in review · **Issue:** #7 (service + local API part) · **PR:** [#13](https://github.com/LintLabBuild/Lint-RDL/pull/13)

## Goal
Downloads ran only while a terminal (`rdl get`/`rdl run`) or an agent
(`rdl mcp`) stayed open, and you couldn't pause or cancel a job while another
rdl ran. Now one background service runs the engine, and every interface
(CLI, MCP, and later the web UI, browser extension and Telegram) is a client
of it.

## What was built
- **`rdl serve`** (`cmd/rdl/serve.go`): takes the single-instance lock, runs
  the engine and the API in the foreground. Logs go to stderr and to
  `rdl-service.log` in the state folder (rotates at 10 MB, keeps 3; every
  line through `state.RedactText`, the token is never logged). Ctrl+C,
  SIGTERM or `rdl serve --stop` stop it cleanly: open requests are
  cancelled, jobs stay in the journal and resume on the next start.
  `rdl serve status` (exit 3 when not running).
- **`internal/api`**: HTTP over the Unix domain socket `rdl.sock` in the
  state folder (`0600`; no TCP listener). `Listen` writes a new random
  256-bit token to `rdl.token` (`0600`) on every start, and replaces a socket
  file left by a crash only if nothing answers on it.
  - Auth: an `Authenticator` interface returns a `command.Identity`;
    `TokenAuth` checks `Authorization: Bearer` in constant time and acts as
    the owner. Task 04 adds web sessions and pairing tokens next to it.
  - Downgrade only: `X-Rdl-Identity: via:name` + `X-Rdl-Role: user|agent`
    lowers the role; anything higher, unknown or malformed → 403.
  - `POST /v1/command` runs `command.Dispatcher.Dispatch` with the caller's
    identity (200 even when `ok` is false; bodies ≤ 1 MB, unknown fields
    rejected). `wait` runs on the request context, so a client that goes
    away ends it.
  - `GET /v1/events`: Server-Sent Events of engine events (progress is
    already throttled to ~1/s per job by the engine), only for jobs the
    caller may see; `: ping` every 15 s.
  - `GET /v1/health` `{"version","pid","started","jobs"}`, `POST /v1/stop`
    (owner only).
- **`internal/command`**: `Runner` interface (Dispatcher or service client);
  `WireResult.Decode` turns the JSON back into the same Go types the
  dispatcher returns (`*engine.ProbeResult`, `[]engine.JobView`,
  `[]places.Suggestion`, `DiskRow`...), so clients print exactly what local
  mode prints. New `remove` command (own jobs), `size` flag on `add`, the
  owner is no longer rate limited (a long `add-batch` stalled), and the
  owner always sees files in `ls`.
- **`internal/client`**: finds the socket and token, `Dispatch`, `Health`,
  `Stop`, `Events`. The MCP adapter now takes a `command.Runner`, so it
  works with either.
- **CLI client mode** (`cmd/rdl/app.go` `openAny`): with a service running,
  `add`, `add-batch`, `get`, `list`, `status`, `wait`, `pause`, `resume`,
  `cancel`, `retry`, `relink`, `move`, `why`, `suggest`, `probe`, `folders`,
  `ls`, `mkdir`, `disk`, `verify`, `remove`, `whoami` go to the service;
  otherwise they run locally as before. `rdl get` adds through the service
  and shows progress from `/v1/events` (Ctrl+C stops watching, downloads
  continue, and it says so). `rdl run` says the service is already running.
  `rdl mcp` connects as `mcp:<client>` with the agent role, so downloads
  continue after the agent closes; without a service it runs its own engine
  as before. Config commands stay local and tell you to restart the service.
- **`internal/service`**: `RotatingFile`; `Autostart` for
  `rdl serve --install` / `--uninstall` with an injectable command runner:
  Linux writes `~/.config/systemd/user/rdl.service`
  (`ExecStart="<abs rdl>" serve`, `Restart=on-failure`, custom `RDL_*`
  folders kept) and runs `systemctl --user daemon-reload` +
  `enable --now rdl.service` (or prints the unit path if systemctl is
  missing); Windows runs
  `schtasks /Create /SC ONLOGON /TN rdl /TR "\"<abs exe>\" serve" /F`
  (`/Delete` to uninstall).
- Docs: `docs/USAGE.md` (background service, client mode, API),
  `docs/INSTALL.md` (autostart), `docs/MCP.md` (service mode),
  `docs/THREATS.md` (new section), README, `docs/HANDOFF.md`.

## Not done / limits
- **TCP listener, web UI, web login and pairing** come in task 04 (they plug
  in as more `Authenticator`s).
- **Tray app and desktop window** need libraries (Wails/Tauri, a systray
  package) and a screen: on the PC.
- **Windows service mode** (runs without a logon) and a **hidden window** for
  the Task Scheduler start: for now the task shows a console.
- **Named pipe with a user-only ACL** on Windows, if AF_UNIX in the user-only
  `%LOCALAPPDATA%\rdl` proves insufficient (needs `golang.org/x/sys`).
- **macOS start at login** (launchd) is not automated.
- **`reload`**: config changes need a service restart (the commands say so).
- Socket paths are limited to ~100 bytes by the OS; a very long custom
  `RDL_STATE_DIR` fails with a clear error.
- `rdl --remote <host>` (another PC's CLI) needs the TCP listener (task 04+).

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestAuthRequired` (`internal/api`) | Every route returns 401 without a token, with a wrong token, or without `Bearer`; the owner token works; the token never appears in the log | Nobody without the token controls rdl |
| `TestFilePermissions` | `rdl.token` holds the 64-hex token; token file and socket are `0600` (skipped on Windows) | Only the user's account can read the token or open the socket |
| `TestDowngradeToAgent` | A downgraded `mcp:claude` agent can't run `parent add` or stop the service, can't see or cancel the owner's job, sees only its own; the owner sees both | `rdl mcp` through the service keeps every agent limit |
| `TestUpgradeRejected` | With a user-role credential, agent is allowed but owner is 403; an agent can't become user; `owner`/unknown roles, missing identity or role, malformed identity → 403; a non-owner credential can't pick another identity (`web:bob` → `web:alice` is 403) | Identities only ever go down, and a user can't reach another user's jobs |
| `TestListenTightensStateDir` | A `0755` state folder is `0700` after `Listen`; a file in its place is refused | No moment in which another account can open the socket |
| `TestBadRequests` | 1 MB+ body → 413; broken JSON, unknown fields, two objects, no name → 400; failed command → 200 with `ok:false`; GET on the command route → 405 | Malformed input can't confuse or exhaust the service |
| `TestHealthAndStop` | Health has pid/version/start time; the owner's stop calls the stop function | `serve status` and `serve --stop` work |
| `TestEventsDoneAndFiltered` | Both streams get a heartbeat; the owner stream gets `done` for both jobs; the agent stream gets its own `done` and never an event for the owner's job | Live progress for clients, no leaks between users |
| `TestWaitStopsOnDisconnect` | A `wait` whose client gives up after 300 ms returns, and the service's handler ends too | Abandoned waits don't pile up in the service |
| `TestResultTypesSurviveJSON` | probe, list, status, wait, suggest, folders, ls, disk, why, verify, whoami, parent, mkdir and move results decode to the dispatcher's Go types through the socket; remove works | The CLI and MCP print the same in client and local mode |
| `TestMCPThroughService` | An MCP server using the service client adds a job as `mcp:test-agent` via `mcp`; the agent disconnects while the job is still retrying (429 first), and the job still finishes | The pain point: agent downloads continue after the agent closes |
| `TestStaleSocket` | A socket file from a crashed listener and a junk file are replaced; a live socket is never taken over (`ErrAnswering`), still answers, and its token stays | A crash doesn't block the next start, and a second service can't hijack a live one |
| `TestFindNotRunning` (`internal/client`) | Empty folder, a stale token, a stale socket file → `ErrNotRunning` | The CLI falls back to local mode after a crash |
| `TestServiceAndClientMode` (`cmd/rdl`) | Local `list` without a service; `serve` starts, a second `serve` is refused, `status` works; `add`, `wait`, `get`, `ls` go through the service; `run` says it's already running; `config set` asks for a restart; `rdl mcp` goes through the service as `mcp:test-agent`; the log has `token=REDACTED`, no secret and no token; `serve --stop` stops it, has released the single-instance lock when it returns, removes socket and token, and local mode sees all 3 jobs | The whole routing works end to end, on Linux and Windows |
| `TestServeInstall` | `serve --install` writes the unit with the given path and runs exactly `daemon-reload` and `enable --now rdl.service` (fake runner); `--uninstall` removes it; bad arguments fail | Start at login without touching the real system in tests |
| `TestSystemdUnit`, `TestSystemctlMissing`, `TestSchtasksArgs` (`internal/service`) | Unit text (quoting of spaces, `%` and `$`, `Restart=on-failure`, kept `RDL_*` variables), uninstall calls, the message without systemctl, the exact `schtasks` arguments; macOS says unsupported | The generated unit and task are right on each OS |
| `TestRotatingFile` | The log rotates at the size limit and keeps 3 old files | The service log can't fill the disk |
| `TestRemoveAndOwnerNotRateLimited` (`internal/command`) | The owner isn't rate limited; `size` is passed on (negative refused); `remove` is own-jobs only and forgets the job | New command-layer pieces the service relies on |

## Try it
```sh
rdl serve                       # in one terminal (Ctrl+C stops)
rdl serve status
rdl get <url>                   # in another: progress from the service; Ctrl+C only stops watching
rdl list; rdl pause <id>; rdl resume <id>
rdl serve --stop
rdl serve --install             # start at login (systemd user unit / Task Scheduler)
curl --unix-socket ~/.local/state/rdl/rdl.sock \
     -H "Authorization: Bearer $(cat ~/.local/state/rdl/rdl.token)" http://rdl/v1/events
go test ./internal/api ./internal/client ./internal/service ./cmd/rdl
```

## Review
**Verdict: APPROVE WITH NOTES** (after the fixes below).

**Checked:** the whole diff with a security eye (auth, token and socket
modes, stale-socket handling, downgrade rules, body/header limits, SSE
filtering and buffering, shutdown order, command-layer changes, autostart
quoting); `gofmt`, `go vet` for linux/windows/darwin, `go test -race
./...`, and the new packages with `-count=3`. By hand in a scratch state:
`serve` in the background, `add`/`list`/`pause`/`cancel`/`get` from another
shell, `curl --unix-socket` without or with a wrong token (401), an agent
downgrade calling `/v1/stop` (403), the SSE stream, `kill -9` then restart
(stale socket replaced, `status` says not running meanwhile), `serve --stop`
(socket and token gone, jobs intact), file modes with `stat`.

Fine as built: constant-time compare; token file created `0600` by
`CreateTemp` before the secret is written and renamed into place; a new
token per start; stale-socket removal can't hijack (the lock is held, a live
socket is never removed, `os.Remove` on a symlink removes only the link);
`ReadHeaderTimeout`, 1 MB body limit; SSE buffers are bounded (256 events,
dropped when slow); owner no longer rate limited and seeing files in `ls`
(the owner already could locally); `remove` is own-jobs only and refuses
running jobs; a false `size` on `add` can't bypass the disk or FAT32 checks
(the engine never writes past the claimed size and refuses a size that
disagrees with the server's); `/TR` quoting survives `C:\Program Files`
(Go's Windows argument escaping keeps the inner quotes).

**Problems found and fixed (each with a test):**
1. A non-owner credential could choose any `X-Rdl-Identity` while
   downgrading, e.g. a task 04 web user `web:bob` acting as `web:alice` and
   cancelling her jobs. Now only the owner may name another identity.
2. `MkdirAll(0700)` does not tighten an existing state folder: with one made
   by hand (`0755`) the socket was briefly reachable before its chmod.
   `Listen` now tightens the folder to `0700` and refuses one owned by
   another account.
3. `serve --stop` returned while the engine was still closing and the lock
   still held, so `rdl serve --stop && rdl resume <id>` failed with "another
   rdl process is already running". The engine now closes before the socket
   and token go, and `--stop` waits for the lock.
4. The systemd unit didn't escape `$` in `ExecStart=` (systemd expands it).

**Open items (not blocking):**
- Windows: the task's `/TR` doesn't carry custom `RDL_*` variables (the
  systemd unit does); `/TR` is limited to 261 characters; Task Scheduler
  expands `%VAR%` in a path. Check with the other Windows items in HANDOFF.
- `http.Server` has no `IdleTimeout`; idle keep-alive connections stay
  open (only token holders can open them).
- `rdl get` in client mode ends with an error if the service restarts
  mid-wait instead of reconnecting; the downloads themselves continue.
- `cancel` is asynchronous: `list` right after it can still show `running`.
