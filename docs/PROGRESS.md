# Progress log (cloud work queue)

Any Claude session (cloud chat or the Lint-RDL project) continues from here.
Update this file with every step and commit it with the change.

Rules from Vaibhav: one item at a time (usage limits), small PRs, merge each
once CI is green, keep closing PRs as the work goes.

## Queue (cloud-fixable, in order)

1. [x] Flaky `TestSegmentsPauseResumeCancel` (fixed 400 ms sleep failed on a
   slow ubuntu runner: "expected several connections at work, got 0").
   Fix: poll for up to 5 s. Merged as PR #76.
2. [x] PR #68 (Windows setup test fixture): merged 18 Dec.
3. [x] PR #69 (delete leftover rdl.old.exe after update): merged 18 Dec.
4. [x] Issue #54: web sessions already survive a restart (commit 6a88215,
   `web-sessions.json`). Left: say in the CLI, web UI, Telegram button text
   and docs that a restart cancels pairing codes and buttons; fix USAGE.md,
   which still said a restart signs you out. Merged as PR #77.
5. [x] Issue #53: run the Playwright browser tests in CI: new `browser` job
   in ci.yml (ubuntu, Playwright 1.63.0, the 4 e2e scripts). Trimming them
   waits on #40. Merged as PR #78, which also fixed a service hang on
   Clear/`rdl remove` that the new job found.

6. [x] Issue #72: sign SHA256SUMS.txt. Vaibhav chose (a): ed25519 key,
   private half only in the repo secret `RDL_SIGNING_KEY` (Claude never
   makes or sees it). New `cmd/rdl-sign` (keygen/sign/verify/haskey),
   `internal/update/signkey.go` (public key, empty until Vaibhav fills it
   in), rdl update checks `SHA256SUMS.txt.sig` when a key is built in and
   re-hashes the file just before swapping it in; release.yml signs.
   Setup steps for Vaibhav: docs/RELEASING.md "Signed checksums".
   Merged as PR #79.

7. [x] Browser e2e failed on main after PR #79 (docs/code unrelated):
   "actions seen" lacked retry/clear and the Pause hover hit Retry. The
   failed test job (textures-pack.zip) showed up after the 500 ms wait on a
   busy runner. Fix: wait for its Retry button before the button checks.
   Merged as PR #80.

## In progress

- Nothing. Race tests and staticcheck are clean (20 Dec); every open
  issue needs a decision or a real PC (lists below).
- Vaibhav (20 Dec): keep fixing what the cloud can; signing setup (#72
  key pair, secret, public key) waits for him on his PC.
- Releases v0.1.3 and v0.1.4 have the Clear/remove hang fixed in PR #78:
  push a new tag so users get the fix.

## Waiting on Vaibhav's decision

- #72 after merge: Vaibhav makes the key pair on his PC, sets the secret
  and commits the public key (docs/RELEASING.md "Signed checksums").
- #58 Proxy DNS rebinding: (a) document "proxy must be trusted", (b) refuse
  hostnames when a proxy is set unless the proxy is local/trusted,
  (c) resolve locally and send the proxy the IP.
- #62 Extract after download: accept the risk (opt-in, hard limits) or keep
  the "rdl never extracts" promise.
- #40 Trim tests: Claude can propose a list; Vaibhav picks what to drop.

## Needs Vaibhav's PC or money

- Real Windows tests: #43, #55, #36, and rdl-app.exe from PR #75 (push a new
  tag, then test the tray "Open rdl window").
- #37 code signing certificate (must be bought).
