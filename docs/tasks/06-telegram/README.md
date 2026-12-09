# 06 · Telegram bot
**Status:** 🔎 in review · **Issue:** spec section 9.3 · **PR:** [#19](https://github.com/LintLabBuild/Lint-RDL/pull/19)

## Goal
On a train: send a link from the phone and the PC at home downloads it. No
AI, no web tunnel, no open port.

## What was built
- **`internal/adapters/telegram`**:
  - `botapi.go`: Bot API client over HTTPS, long polling (`getUpdates`
    with offsets and a timeout), `sendMessage`, `editMessageText`,
    `answerCallbackQuery`, `getMe`. HTML parse mode, link previews off.
    Plain `http.Client` with timeouts and rdl's `proxy`; configurable base
    URL (tests). Sends are paced to ≤ 25/s; 429 waits `retry_after` (up to
    3 tries). Errors never carry the token (Go quotes the URL, which holds
    it).
  - `bot.go`: the adapter. Each update in its own goroutine (max 8).
    Unpaired accounts are ignored (only `/pair` and `/start` get a hint);
    group chats are ignored unless `telegram.allow_groups`. A paired
    account acts as `telegram:<id>` with its role through the shared
    `command.Runner` (dispatcher): roles, own jobs, rate limits, audit.
    Commands: link / `/add`, `/list`, `/status`, `/pause`, `/resume`,
    `/cancel`, `/retry`, `/why`, `/folders`, `/ls`, `/disk`, `/whoami`,
    `/help`; any other shared command name goes to the dispatcher (which
    refuses owner-only and power commands for users).
    - `/add`: "Checking the link…" is edited into the probe (type, size,
      resumable, contents summary, warnings) with **Save to \<best\>** ·
      **Choose folder…** · **Cancel**. Choose folder → up to 5 suggestions
      with reasons; a parent (`Projects ▸`) → its children newest first +
      **Save here** + **New folder** (asks with a force-reply) + **Back**.
      Choosing sends `add` with `to` (and `reason`, `kind`), so rdl learns.
    - Buttons: 16-character random ids mapped in memory to the action,
      bound to the account, expire after 15 minutes or when the session
      ends.
    - Progress: `Publish(engine.Event)` only updates memory; a flush every
      second edits **one message per job** (the probe message becomes the
      progress message): progress at most every 15 s, state changes at once
      but at most one edit per 3 s; final ✅ (SHA-256) / ❌ (reason) /
      ⏸ (disk space). Jobs from Telegram without a message (after a
      restart) get a new one in the owner's private chat. Owners hear about
      other jobs only with `telegram.notify_owner_all`.
    - Long poll back-off: `retry_after`, 5 min for a rejected token,
      1 s → 1 min for network errors.
  - `pairing.go`: `telegram-paired.json` (`0600`, state folder; re-read on
    every lookup so `rdl unpair` works at once). Codes: 6 digits, single
    use, 5 minutes, constant-time compare; 5 wrong per account and per chat
    per 15 min, 20 wrong overall cancel all codes; a user code never
    demotes an owner.
  - `token.go`, `dpapi_windows.go`: token in `telegram-token` (`0600`) in
    the config folder; on Windows encrypted with `CryptProtectData`
    (crypt32 via `syscall`).
  - `format.go`: all text escaped (`html.EscapeString` after removing
    control/bidi characters, fields capped).
- **`internal/state/redact.go`**: `RedactBotTokens`; `RedactText` and
  `RedactURL` remove `<digits>:<secret>` bot tokens, so no log line or audit
  URL can carry one.
- **API**: `POST /v1/pair` (owner only, hidden on the web listener) and
  `client.Pair`. The code is never logged.
- **CLI** (`cmd/rdl/telegram.go`): `rdl telegram setup` (hidden input,
  checked with `getMe`, enables the bot), `status`, `disable` (off + token
  deleted); `rdl pair telegram [--owner]`, `rdl pair list`,
  `rdl unpair telegram <id|all>`. `rdl serve` starts the bot when
  `telegram.enabled` and a token exist (a missing token is logged, not
  fatal) and stops it before the engine.
- **Config**: `telegram.allow_groups`, `telegram.notify_owner_all`.
- Docs: `docs/TELEGRAM.md` (new), USAGE, CONFIG, THREATS (new section),
  README, HANDOFF.

## Not done / limits
- **Power commands** (`/whendone shutdown` with confirm/countdown): task 09.
- **Discord, Slack, Matrix, WhatsApp** adapters; **inline mode**.
- Text `cd` navigation (spec 9.3): the button picker covers it; `/ls` lists.
- The OS credential store (Windows Credential Manager, Secret Service):
  needs libraries; the token is a `0600` file (DPAPI-encrypted on Windows).
- Open pairing codes and buttons live in memory: a restart cancels them.
- Never run against the real Bot API in the cloud (no network): see HANDOFF.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestUnpairedIgnored` | Links, `/add`, `/list`, `/whoami`, text from an unpaired account and `/start` in a group get no answer and add nothing; `/start` in private gets only the pairing hint | Strangers who find the bot get nothing |
| `TestPairing` | Wrong code refused; right code pairs as user (`/pair@bot` form works); reuse by someone else refused; a code after 5 min refused; after 5 wrong codes even the right one is refused for that account, but works for another, as owner | Pairing is single use, short-lived and not guessable |
| `TestPairCodeLimits` | Wrong codes from many users in one chat lock the chat; the window ends; 20 wrong codes cancel open codes; no agent codes | Brute force across accounts or chats doesn't work |
| `TestAddSaveToAndProgress` | Link → probe message (name, size, resumable) with Save to / Choose folder / Cancel; Save to adds the job as `telegram:1001` via telegram in the suggested folder with a reason; the same message ends ✅ with the real SHA-256; no extra messages; a spent button says expired; `/list` shows it; another user can't `/status` or `/cancel` it | The main flow works, one message per job, own jobs only |
| `TestChooseFolderChildrenAndNewFolder` | Choose folder → `Projects ▸` → children newest first, Save here, Back; picking a child adds the job there and rdl learns it (next suggestion "last: new"); New folder → force-reply → the folder is made and the job goes there | The folder picker and learning work from the phone |
| `TestCallbackBinding` | Another paired user's tap, an unpaired user's tap and made-up data are refused; after 15 minutes the owner's own tap is refused; no job added | Buttons can't be replayed or used by others |
| `TestRolesAndGroups` | A user gets "not allowed" for `/parent add`, `/parent list`, `/power`, `/when-done`; the owner may `/parent list`; `/whoami`, `/folders`, unknown commands; a paired user in a group is ignored | Roles apply through the dispatcher; groups are off by default |
| `TestGroupsAllowed` | With `allow_groups`, a paired user is answered in the group; unpaired members still aren't | The option does only what it says |
| `TestEscaping` | Hostile names (`<b>`, `<a href>`, `&amp;`, bidi override, 500+ characters), links, paths, errors and warnings in every job state, probe, list and result produce only rdl's own tags and escaped entities | A file name can't inject markup or break messages |
| `TestHostileNameEndToEnd` | A server-chosen name with `<b>`, `&` and quotes and a link with `<i>` in it: every message sent is valid, HTML mode | The same end to end |
| `TestProgressThrottleAndFinal` | Injected clock: a restart creates one new message; 14 s of progress → no edit, 15 s → one; a state change waits for the 3 s gap; ⏸ disk space, ✅ with "SHA-256 OK", ❌ with the reason; nothing after done; CLI jobs only notify owners with `notify_owner_all`, once | Telegram limits respected; the final messages are right |
| `TestRateLimit429` | A 429 with `retry_after: 7` waits 7 s and retries; back-off values for 429, 401, network errors; sends are paced | The bot doesn't get banned and never spins |
| `TestPollLoopBacksOffAndHidesToken` | `getUpdates` 429s wait `retry_after`; Run stops within 2 s in the middle of a long poll; with a dead host the log has errors with `REDACTED` and never the token | Clean shutdown; the token never reaches logs |
| `TestDoubleTapAddsOnce` (review) | Four quick taps on Save to add one job; a second take of a save button is expired; an ended session can't be claimed by a late New-folder reply | Taps are handled in parallel: no duplicate downloads |
| `TestLongAndMultiLineAnswers` (review) | Dispatcher answers keep their line breaks (`/disk`, `/why`, `/parent list`) and are capped; `/ls` with 40 long names stays under 4096 characters and says "… and N more" | Long answers were flattened to one 300-character line, and a long `/ls` was refused by Telegram |
| `TestPanicInHandlerRecovered` (review) | A panic while handling one message is logged and the bot keeps answering | One bad update can't stop `rdl serve` |
| `TestFloodLimit` (review) | A stranger's 40 `/start` get 30 hints per minute, taps count too, the next minute works again; owners aren't limited | Nobody can make the bot send without limit and use up its Telegram budget |
| `TestSenderChatIgnored` (review) | Messages with `sender_chat` (anonymous admin, channel) are ignored even if `from` is a paired id | Only a person speaking as themselves acts as `telegram:<id>` |
| `TestGroupStrangersSilent` (review) | With `allow_groups`, `/start` and `/pair` from strangers in a group get no answer and spend no code; the code then works in private | Group members learn nothing; pairing stays private |
| `TestNotifyOwnerAllTelegramJobs` (review) | With `notify_owner_all`, an owner hears about another Telegram user's finished job; the owner's own job gives one message | The setting does what the docs say |
| `TestRedactBotToken` (`internal/state`) | Tokens in URLs, error text and plain text are removed by `RedactText` and `RedactURL`; ordinary text with colons is untouched | Every service log line is safe |
| `TestTokenStorage` | Bad tokens refused; whitespace trimmed; `0600` (Unix) / DPAPI-encrypted, not readable as text (Windows); damaged file refused; delete is idempotent | The token is stored safely on both OSes |
| `TestStore` | Re-pairing replaces; remove one / all; damaged file pairs nobody; `agent`/unknown roles dropped; `0600` | The paired list can't be widened by a bad file |
| `TestPairRoute` (`internal/api`) | No bot → 409; owner gets a code with the requested role; unknown adapter refused; agent downgrade 403; no token 401; the code isn't logged | Only the owner at the PC can make codes |
| `TestTelegramThroughService` (`cmd/rdl`) | `telegram setup` refuses junk, checks with `getMe`, stores the token outside `config.yaml`, enables the bot; `status` hides the token; `pair telegram` needs the service; with `rdl serve` the bot answers nothing to an unpaired account, pairs with the CLI's code, `pair list` shows it, `/whoami` answers `telegram:555 … role user`; `unpair` silences it at once; `serve --stop` stops cleanly; the log has neither token nor code; `disable` deletes the token | The whole thing works end to end in the service |

## Try it
```sh
rdl telegram setup            # token from @BotFather
rdl serve
rdl pair telegram             # send /pair <code> to your bot, then send it a link
rdl pair list; rdl unpair telegram all
go test -race ./internal/adapters/telegram ./cmd/rdl -run 'Telegram|Pair'
```

## Review
**Verdict: APPROVE WITH NOTES** (after the fixes below).

**Checked:** the whole diff; unpaired handling for messages, callbacks and
groups (`allowed_updates` is only `message` and `callback_query`, so edits,
channel posts, inline queries and `my_chat_member` never arrive); identity
from `message.from.id`; pairing (crypto/rand 6 digits, single use, 5 min,
constant-time compare, user code never demotes an owner, `--owner` only via
the owner-only `POST /v1/pair`, hidden on the web listener); brute force: 20
wrong codes from anyone cancel every open code, so one code gets at most 20
guesses: ≤ 2·10⁻⁵ per code (≤ 10⁻⁴ with the maximum 5 open codes), however
many accounts the attacker has; buttons (12 random bytes, bound to the
account, 15 min, map lookup only, so data can't inject anything); New folder
via the dispatcher's `mkdir` (path policy, `SanitizeFilename`); HTML escaping
and bidi removal; token: `0600` + DPAPI (syscall use is correct, errors
returned), redacted from net/http errors, logs and audit; `disable` deletes
it; hidden input; client timeouts (poll 50 s, header 65 s, total 80 s),
proxy, 8 MiB body cap, 429/401/network back-off, clean shutdown before the
engine. gofmt, vet (linux/windows/darwin), `go test -race ./...`, telegram
package `-count=3`, the CLI end-to-end test with the fake Bot API.

**Problems found and fixed** (each with a test, see the table):
- Two quick taps on **Save to** (handled in parallel) could add the download
  twice: Save/Cancel now claim the session under the lock.
- `formatResult` flattened multi-line answers (`/disk`, `/why`,
  `/parent list`) into one line capped at 300 characters; `/ls` with long
  names could exceed Telegram's 4096 characters and be refused. Line breaks
  kept, whole messages capped.
- A panic while handling an update would stop `rdl serve`: now recovered and
  logged.
- No flood limit outside the dispatcher: strangers' `/start` hints and a
  paired user's plain text made the bot send without limit (using up the
  shared 25/s budget). Now 30 updates per account per minute (owners exempt).
- Messages with `sender_chat` (anonymous admins, channel posts) are now
  ignored explicitly.
- With `allow_groups`, strangers in the group got the hint and could `/pair`
  there: now silent, `/pair` private only.
- `notify_owner_all` skipped other Telegram users' jobs, unlike the docs.

**Open items (not blocking):**
- While an attacker keeps sending wrong codes, every new code is cancelled
  at the next wrong guess (pairing is blocked, not broken); the owner sees
  "Wrong or expired". Retry later or after a restart.
- The paired file is read from disk on every update (tiny file; fine), and
  for each event of a Telegram job whose user was unpaired.
- Updates received right before a stop are confirmed only by the next
  `getUpdates`, so one could be handled again after a restart.
- Real Bot API and real Windows DPAPI are covered only by CI's Windows run
  and the fake server.
