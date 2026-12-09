# F1 · Fix: Retry and Relink right after a failure
**Status:** ✅ merged · **Issue:** — · **PR:** [#16](https://github.com/LintLabBuild/Lint-RDL/pull/16)

## Goal
When a download fails, pressing Retry (or Relink) right away must work. Before
this fix it sometimes silently did nothing, or said "job is running".

## What was built
- `internal/engine/manager.go`:
  - A run's final state (done, failed, cancelled, paused) and "no longer
    running" are now set in the same locked step, so anyone who sees the
    final state can act on it immediately.
  - Each run has a generation number, so a finishing run never clears the
    state of a newer run that a Retry already started.
- A test-only hook (`testHookRunEnding`) widens the race window in tests.

## How it was found
The task 04b reviewer saw `TestRelinkExpiredLink` fail once in CI
("job … is running; pause it first") and pass 20 times locally. The cause
was not a flaky test but a real race:
1. The engine set the state to "failed" (which wakes up waiters);
2. it marked the job "not running" only a moment later, when the run
   goroutine returned.

In that window, Retry returned without doing anything, and Relink refused.
An agent or the web UI reacting instantly would hit it more often than a
person.

## Not done / limits
- None known.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestRetryRightAfterFailure` | Right after `Wait` reports "failed", Retry really sends a new request, and Relink to a working link finishes the download. Runs 5 rounds with the race window widened by the test hook. | **Fails on the old code** with both symptoms ("retry … did nothing", "job … is running"), and passes with the fix. A test that can't fail on the bug proves nothing, so this was checked explicitly. |

## Try it
`go test -race -run TestRetryRightAfterFailure ./internal/engine`

## Review
Small fix done by the orchestrator. Checks: the test was run with and without
the fix, plus `go vet` for linux, windows and darwin, `go test -race` twice,
and CI on Linux and Windows.
