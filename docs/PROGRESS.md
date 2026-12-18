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
5. [ ] Issue #53: run the Playwright browser tests in CI: new `browser` job
   in ci.yml (ubuntu, Playwright 1.63.0, the 4 e2e scripts). Trimming them
   waits on #40.

## In progress

- Item 5 (#53), PR #78, branch `claude/project-thread-1t5758`. The new browser
  job found a real bug: `Manager.Remove` emitted its event with the lock
  held, the service's hook called `List`, and the whole service hung on the
  first Clear / `rdl remove`. Fixed in the same PR (regression test
  `TestRemoveEventHookMayCallManager`). Also: setup e2e tunnel visitor now
  signs in with the password; extension e2e uses a 256 MB file. Next: get the new
  `browser` CI job green (fix real failures, not by skipping tests), merge,
  close #53. After that the cloud queue is empty: only the decisions below.

## Waiting on Vaibhav's decision

- #72 Sign SHA256SUMS.txt: (a) ed25519/minisign key, private key kept as a
  GitHub secret by Vaibhav, or (b) cosign keyless (no secret, bigger binary).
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
