# 09 · Power actions: sleep / hibernate / shut down when done
**Status:** 🔶 merged (real sleep/shutdown test pending on the PC) · **Issue:** spec section 10 · **PR:** [#22](https://github.com/LintLabBuild/Lint-RDL/pull/22)

## Goal
Start a big model set overnight or from the train, then let the PC sleep,
hibernate or shut down by itself once everything is finished: safely, with a
countdown and a Cancel button on every screen.

## What was built
- **`internal/power`**
  - `action.go`: `Action` (sleep, hibernate, shutdown, nothing), the
    `Executor` interface (`Check`, `Run`; tests use fakes), `DryRun`, and the
    `Controller`: arm (when-done), power now, cancel, `QueueChanged(busy)`,
    a 1-second countdown with an injectable ticker, `BeforeRun` (keep-awake
    released first), `OnChange` (events) and `Audit` hooks. In memory only.
  - `exec_windows.go`: `SetSuspendState` from `powrprof.dll` (loaded by full
    System32 path) for sleep and hibernate, hibernate only if
    `IsPwrHibernateAllowed`; shut down runs
    `%SystemRoot%\System32\shutdown.exe /s /t 0 /c "rdl: downloads finished"`
    (fixed arguments, no shell).
  - `exec_linux.go`: `systemctl suspend|hibernate|poweroff` (path looked up,
    fixed arguments); hibernate is refused up front when the kernel has no
    `disk` state; a failure names the polkit action to allow.
  - `exec_darwin.go`: `pmset sleepnow`, `shutdown -h now` (needs root),
    no hibernate. Best effort.
  - `power.go`: `Awake.ReleaseAll` (let the PC sleep now).
- **`internal/command/power.go`**: `when-done`, `power <action> --confirm`,
  `power status`, `cancel-power` (owner; agent only with
  `power.agent_can_power`; users never). `Busy` counts queued, running,
  retrying, verifying, paused-disk and paused-nodir jobs (user-paused and
  failed don't count; torrents count until done). `QueueChanged` after every
  job state change.
- **`internal/engine`**: event type `power` with a `power` status;
  `Manager.ReleaseAwake`.
- **`cmd/rdl`**: `rdl when-done`, `rdl power`, `rdl cancel-power` (through
  the service); `rdl serve` wires the controller to the SSE stream, the web
  UI and Telegram, and logs plus audits it. `RDL_POWER_DRYRUN=1` only logs
  the action (tests, demos). `rdl mcp` lists `when_done` and `cancel_power`
  only with `power.agent_can_power`.
- **Web UI**: **When done** select in the sidebar (and in Settings, the
  place on a phone); a banner when an action is armed ("Turn off") and a
  countdown banner with the seconds and a big **Cancel**; toasts for
  cancelled / ran / failed.
- **Telegram**: `/whendone <action>` asks "Shut down after N job(s) finish?
  [Confirm] [Cancel]"; `/power <action>` the same for now; `/power status`,
  `/cancelpower`. Every paired owner gets the countdown message with a
  **Cancel** button, edited every ~10 s, and a final "Cancelled" / "Ran".

## Screenshots
| | |
|---|---|
| Countdown | ![countdown](screenshots/countdown.png) |
| Countdown, dark | ![countdown dark](screenshots/countdown-dark.png) |
| Armed | ![armed](screenshots/armed.png) |
| Phone | ![phone](screenshots/countdown-phone.png) |
| Settings | ![settings](screenshots/settings.png) |

## Not done / limits
- Never run for real on a machine: CI and the cloud only check the command
  lines and DLL calls. Real sleep / hibernate / shut down on Windows and
  Linux is in [HANDOFF.md](../../HANDOFF.md).
- macOS is untested; shut down there needs root.
- Wake-on-LAN and the ESP8266 `/wake` firmware (spec section 9) are not part
  of this task.
- Hybrid sleep: with hibernation on, Windows may hibernate on "sleep"
  (`SetSuspendState` follows the system settings); there are no options for
  it.
- Armed actions live in memory: restarting `rdl serve` forgets them (on
  purpose).
- After waking up, keep-awake starts again only with the next job (the holds
  dropped before sleeping are not restored).

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestWhenDoneFiresOnlyWhenQueueEmpties` (power) | No countdown while jobs remain; countdown 3-2-1 with events; keep-awake released before the action; audit has the countdown and "fired" | The whole point: act only when everything is done |
| `TestWhenDoneArmedOnEmptyQueueWaitsForWork` | Armed with an empty queue it waits for downloads to come and finish | No instant shutdown right after arming |
| `TestNewWorkStopsWhenDoneCountdown` | A new download during the countdown stops it; it restarts after | Never power off in the middle of a new download |
| `TestCancelDuringCountdown` | Cancel stops the ticker, nothing runs; disarm with nothing | Cancel must really work until zero |
| `TestNowRefusedWhileCounting` | No second countdown; `power nothing` refused | No confusing double actions |
| `TestExecutorErrorsReported` | "Hibernate is turned off" refused up front; a failing run (polkit) is reported and audited | The user learns why the PC stayed on |
| `TestReleaseAll`, `TestParseAction` | Keep-awake can be dropped at once; action names | Sleep isn't blocked by our own keep-awake |
| `TestLinuxExecutorCommands` | Exact `systemctl` command lines; no hibernate without `disk`; polkit hint | Fixed commands, helpful errors |
| `TestWindowsExecutor` (Windows CI only) | `shutdown.exe` path and exact args; `SetSuspendState(FALSE/TRUE)`; hibernate refused when not allowed; DLL functions found, nothing called | Windows behaviour is tested on Windows without sleeping the runner |
| `TestWhenDoneWithRealQueue` (command) | Real engine: two jobs finish one by one, a user-paused job doesn't block, then countdown and the fake action; audit entries | End-to-end with the real queue |
| `TestBusyStates` | Retrying, verifying, paused-disk... block; paused, failed, done don't | The "queue is empty" rule from the task |
| `TestPowerNowConfirmCancelAndRoles` | `--confirm` needed; users and agents refused (and audited as denied); agent allowed with `agent_can_power`; clear error without the service | Who may power off the PC |
| `TestPowerToolsOnlyWhenAllowed` (MCP) | `when_done`/`cancel_power` listed only when allowed, never "power now" | Agents can't power off unless the owner says so |
| `TestPowerFlow` (Telegram, fake Bot API) | User refused; owner gets Confirm/Cancel; someone else's tap ignored; countdown message with Cancel, edited as it counts; Cancel works | Phone flow from the origin story |
| `TestPowerCLIViaService` | CLI through `rdl serve` (dry run): `--confirm`, when-done, status, cancel, runs at zero, audit | The real wiring |
| `internal/webui/e2e/power.e2e.js` (Playwright, not in CI) | Sidebar control arms; countdown banner after the last download; big Cancel works; power now runs at zero (dry run); settings in sync; no overflow at 1280 / 390 px; no console or CSP errors; audit | The web flow, looked at in a real browser |

## Try it
```sh
rdl serve                              # in another window
rdl when-done shutdown                 # after the queue is done
rdl power status
rdl cancel-power
rdl power sleep --confirm              # now, after the countdown
RDL_POWER_DRYRUN=1 rdl serve           # only log what would happen
SHOTS=1 node internal/webui/e2e/power.e2e.js
```

## Review
**Verdict: approve** (after the fixes below).

Checked: who can arm / fire / cancel on every path (CLI owner, web owner,
Telegram owner only with Confirm and per-user buttons, MCP only with
`power.agent_can_power` and never "power now", native host allowlist has no
power command, downgraded API identities get the user/agent rules); the
countdown can't be 0 (0 or negative falls back to 60 s), `--confirm` for
power now, new work stops a when-done countdown, events reach SSE, web and
Telegram, a restart forgets the action, `RDL_POWER_DRYRUN` is only an
environment variable of `rdl serve` and is logged at start, keep-awake is
released before the action, a failed action is reported, audited and leaves
the state `failed`; Windows (System32 `powrprof.dll`, `IsPwrHibernateAllowed`,
absolute `shutdown.exe` with fixed args), Linux, macOS executors: no shell,
no user text on a command line; Telegram texts escaped; screenshots;
`power.e2e.js` and `web.e2e.js` pass; gofmt, vet (linux/windows/darwin),
`go test -race ./...`, power and command `-count=3`.

Problems found and fixed:
- **The action could fire twice.** At zero the state stayed `countdown`
  while the action ran (`SetSuspendState` returns only after wake-up), so
  jobs resuming on wake turned it back into `armed` and, once they finished,
  a second countdown ran and fired again; Cancel also said "Cancelled" for
  an action already running. Now the state is `running` until it ends:
  arm / power now are refused, new work is ignored, cancel-power says
  "too late". `TestActionRunsOnlyOnce`, `TestCancelPowerTooLate`.
- **`/when-done` and `/cancel-power` in Telegram** (the dispatcher's
  spellings) skipped the Confirm question and armed directly. They now go
  through the same flow. Checked in `TestPowerFlow`.
- **Linux `systemctl` came from a `PATH` lookup** (a writable folder early
  in `PATH` could plant one). Now `/usr/bin/systemctl` or `/bin/systemctl`
  first, else a `PATH` match that must be absolute.
  `TestFindSystemctlPrefersStandardPath`.
- Web: a `running` toast, then "Ran ..." / the error.

Decided: cancel stays owner-only (agents with `agent_can_power`). A paired
user cancelling the owner's shutdown would be safe, but it lets a user
quietly undo the owner's choice; every owner sees the countdown with Cancel.

Open: real sleep / hibernate / shut down on Windows and Linux (HANDOFF);
the Telegram power Cancel button expires after 1 h (only matters for
countdowns longer than that).
