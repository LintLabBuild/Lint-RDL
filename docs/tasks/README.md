# Build log: one folder per task

Every feature is a **task**. Each task gets one folder with one short
`README.md`, kept up to date by the agent that builds it and the agent that
reviews it. This page is the index.

| # | Task | Issue | Status | PR |
|---|---|---|---|---|
| 01 | [Cleanup: remove the Hugging Face helper, fix CI lint, redact secrets in logs](01-cleanup-hf-lint/) | — | ✅ | [#11](https://github.com/LintLabBuild/Lint-RDL/pull/11) |
| 02 | [Smart destinations v1](02-smart-destinations/) | #6 | ✅ | [#12](https://github.com/LintLabBuild/Lint-RDL/pull/12) |
| 03 | [Background service + local API (`rdl serve`)](03-daemon-api/) | #7 | ✅ | [#13](https://github.com/LintLabBuild/Lint-RDL/pull/13) |
| 04 | [Web UI (served by the service)](04-web-ui/) | #7 | ✅ | [#14](https://github.com/LintLabBuild/Lint-RDL/pull/14) |
| 04b | [UI polish: buttons, status pills, depth, icons, compact finished rows](04b-ui-polish/) | #7 | ✅ | [#15](https://github.com/LintLabBuild/Lint-RDL/pull/15) |
| 04c | [UI motion, icon buttons, sidebar layout, theme tokens](04c-ui-motion/) | #7 | ✅ | [#18](https://github.com/LintLabBuild/Lint-RDL/pull/18) |
| F1 | [Fix: Retry/Relink right after a failure (race)](F1-retry-race/) | — | ✅ | [#16](https://github.com/LintLabBuild/Lint-RDL/pull/16) |
| F2 | [Fix: accent-coloured text was hard to read](F2-accent-contrast/) | — | ✅ | [#23](https://github.com/LintLabBuild/Lint-RDL/pull/23) |
| 05 | [Browser extension + native messaging](05-browser-extension/) | #1 | ✅ | [#17](https://github.com/LintLabBuild/Lint-RDL/pull/17) |
| 06 | [Telegram bot](06-telegram/) | spec section 9.3 | ✅ | [#19](https://github.com/LintLabBuild/Lint-RDL/pull/19) |
| 07 | [Parallel segments + multiple networks](07-segments-multinet/) | #2 | 🔶 | [#20](https://github.com/LintLabBuild/Lint-RDL/pull/20) |
| 08 | [Torrents: bring your own client](08-torrent-clients/) | #4 | 🔶 | [#21](https://github.com/LintLabBuild/Lint-RDL/pull/21) |
| 09 | [Power actions: sleep / shutdown when done](09-power/) | spec section 10 | 🔶 | [#22](https://github.com/LintLabBuild/Lint-RDL/pull/22) |
| 10 | [Setup page in the web UI (at the PC only)](10-setup-page/) | — | 🔄 | — |

## Cleanup list (next phase)
- ~~Flaky test `TestSegmentsDropFailingAdapter` (task 07)~~ fixed: the working adapter could finish the file before the failing one gave up, so the drop notice never came (62 of 200 runs failed). The test server is now throttled (0 of 200).
- Extension badge polling uses most of a non-owner's 60 commands/minute: switch it to the event stream.
- Torrent client password: protect with DPAPI on Windows like the Telegram token.
- `:` in torrent file paths is refused, which rejects some legitimate torrents.
- Delete merged branches on GitHub, and turn on "Automatically delete head branches".

Status: ⏳ not started · 🔨 building · 🔎 in review · 🔄 PR open, not merged · ✅ merged · 🔶 merged with known gaps

**Not buildable in the cloud** (no Go libraries, no Windows, no screen):
the desktop tray/window app, real multi-network speed tests, the real Windows
checks. These are listed in [`../HANDOFF.md`](../HANDOFF.md).

## Task page template (keep it short)

```markdown
# NN · Title
**Status:** ✅ / 🔶 / ⏳ · **Issue:** #x · **PR:** #y

## Goal
One to three lines: the user's pain this removes.

## What was built
- Bullet per piece, with the main files.

## Not done / limits
- What's missing and why (e.g. needs Windows, needs a library).

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|

## Try it
Commands a person can run.

## Review
(Filled by the reviewer: verdict, what was checked, problems found and fixed.)
```

## Rules for every agent

**Git**
- Repo-local author is VaibhavBansa1 (already configured).
- One branch per task: `feature/NN-short-name` from the latest `main`.
- Never force-push, never delete branches, never merge: the orchestrator merges
  after review.
- Commit messages end with the session's attribution trailer lines.
- No model names in commits, code or docs.

**PRs**
- Open with `gh api repos/LintLabBuild/Lint-RDL/pulls -f title=... -f head=... -f base=main -f body=...`
  (`gh pr` doesn't work here).
- The body starts with `@VaibhavBansa1` and says "Closes #x" if there's an issue.
- It ends with the generated-by footer.

**Code**
- **Go standard library only.** Module downloads are blocked in the cloud.
  `node` and Playwright are available for extension and web UI tests.
- Before pushing:
  - `gofmt -l .` must be empty;
  - `go vet ./...` with `GOOS=linux`, `windows` and `darwin`;
  - `go test -race ./...` must pass.
- CI also runs `staticcheck`: no unused code, and error strings start
  lowercase.
- **Windows behaviour is tested on Windows:** CI runs every test on a real
  `windows-latest` machine. Windows-only code gets a test that runs there:
  - skip it elsewhere with `runtime.GOOS`, or use a `_windows_test.go` file;
  - examples: read the Mark of the Web back, create a junction with
    `mklink /J`, a second instance being refused.
- **After pushing, check CI:**
  `gh api repos/LintLabBuild/Lint-RDL/commits/<sha>/check-runs`. Read the logs
  of failed jobs (`gh api .../actions/jobs/<id>/logs`) and fix them.
- Every feature and every bug fix gets a test. The task page says why each
  test exists.
- Security rules stay (see `docs/THREATS.md`), and new defences get a row there:
  - never run, open or upload downloaded content;
  - only public URLs (the policy package);
  - writes only inside save folders;
  - the agent role has no power or config access;
  - streaming services are refused.
- UI rules: see "UI rules" in `docs/HANDOFF.md` (no gradient buttons, one
  accent colour, subtle shadows, comfortable spacing, no clipping).
- Keep it simple: build the smallest version that solves the pain, and list
  the rest under "Not done".

**Docs**
- Update `docs/USAGE.md`, `docs/CONFIG.md` and the README where the feature
  shows up.
- Update this index row and the task page.
