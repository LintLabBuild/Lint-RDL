# 01 · Cleanup: remove the Hugging Face helper, fix CI lint, redact secrets in logs
**Status:** 🔎 in review (reviewed) · **Issue:** — · **PR:** [#11](https://github.com/LintLabBuild/Lint-RDL/pull/11)

## Goal
Drop a helper nobody needs (Ollama, llama.cpp and LM Studio already pull from
Hugging Face), get CI's `staticcheck` green again, and stop signed-URL secrets
from landing in the audit log.

## What was built
- **Hugging Face helper removed:** `internal/hf` (and tests), `rdl hf` and its
  usage text (`cmd/rdl/main.go`), the `hf` dispatcher command and the
  `HFToken` field (`internal/command/command.go`), the `hf_add` MCP tool
  (`internal/adapters/mcp/tools.go`, `server.go`), `RDL_HF_TOKEN` handling
  (`cmd/rdl/app.go`) and `engine.Options.Authorize` plus `Manager.Client()`, which only the helper used.
  Plain Hugging Face file links still download like any other link, and the
  probe still reads `X-Linked-ETag` as the SHA-256 (generic, kept). Clicking
  Download on a Hugging Face page will reach rdl through the browser extension
  (task 05), with a suggested folder from smart destinations (task 02).
- **CI lint:** `TestModelSetInFewCalls` built a `files` slice it never read
  (SA4010); it now keeps the expected bytes per file name and compares every
  saved file with them. The unused `rebindDialer` type is gone from
  `internal/policy/urlpolicy_test.go` (U1000).
- **Redaction:** `state.RedactURL` (`internal/state/redact.go`) replaces the
  values of sensitive query and fragment parameters (case-insensitive:
  `x-amz-signature`, `x-amz-credential`, `x-amz-security-token`, `signature`,
  `sig`, `token`, `access_token`, `auth`, `key`, `policy`, `key-pair-id`,
  `x-goog-signature`, `x-goog-credential`, `code`, `password`, `secret`) and
  the password in `user:password@` with `REDACTED`. `Audit.Log`, the single
  write path for the audit log, applies it to every entry's URL, and
  `state.RedactText` applies it to links inside the `Result` text (Go's
  error messages quote the full URL, e.g. `failed: Get "https://...": ...`).
- **Probe (review fix):** `X-Linked-ETag` / `X-Linked-Size` are also read
  from the redirect responses (`linkedHeader`, `internal/engine/probe.go`).
  Hugging Face sends them on the redirect to its CDN, so before this the
  SHA-256 of a plain Hugging Face link was never found.
- Docs: README, `docs/USAGE.md`, `docs/MCP.md`, `docs/SPEC.md` (decision row,
  §5.3 marked removed), `docs/THREATS.md` (new row), `docs/HANDOFF.md`.

## Not done / limits
- **The journal keeps full URLs** on purpose: resuming needs the real signed
  link. It lives in the user-only state folder (`0700`/`0600` on Linux).
- Only exact parameter names are redacted; a secret under an unusual name
  (e.g. `X-Custom-Auth`) is still logged, as is a token used as the user
  name (`https://<token>@host/`) or inside the path.
- `staticcheck` could not be run here (module downloads are blocked); the
  touched code was checked by eye for unused code and capitalised errors.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestRedactURL` (`internal/state`) | S3, CloudFront and GCS signatures, generic `token`/`sig`/`key`/... (any case, percent-encoded names), fragment tokens and URL passwords are redacted; harmless parameters, look-alike names (`keyword`) and plain Hugging Face links are untouched; non-URL text still works | The audit log must not hold secrets, but must still say which file was fetched |
| `TestRedactText` (`internal/state`) | Links inside free text (quoted in error messages, any case of `http(s)://`) are redacted, other text kept | A failed download's error quotes the signed URL into the audit `Result` |
| `TestAuditRedactsURL` (`internal/state`) | A signed URL written through `Audit.Log` comes back redacted from `Tail`, in both `URL` and `Result` | `Log` is the single choke point, so every caller (engine and dispatcher) is covered |
| `TestJournalKeepsFullURL` (`internal/state`) | The journal stores the full signed URL unchanged | Redacting it would break resume |
| `TestProbeHuggingFaceLinkedETag` (`internal/engine`) | The SHA-256 in `X-Linked-ETag` on a redirect (Hugging Face style) is found by the probe | Without it plain Hugging Face links are not verified; fails on the code before the review fix |
| `TestModelSetInFewCalls` (`internal/adapters/mcp`, changed) | Besides SHA-256 verification, every saved file's bytes equal what the server sent | Fixes SA4010 by making the unused slice an actual check |
| `TestProtocolBasics` (`internal/adapters/mcp`, changed) | The tool list no longer expects `hf_add` | Tool list matches the docs |

## Try it
```sh
go test ./internal/state ./internal/adapters/mcp
rdl get https://huggingface.co/<owner>/<repo>/resolve/main/<file>   # a normal download
rdl audit -n 5                                                     # signed links show REDACTED
```

## Review
**Verdict: APPROVE WITH NOTES** (after the fixes below).

Checked: the diff; no references left to `internal/hf`, `rdl hf`, `hf_add`,
`RDL_HF_TOKEN`, `Authorize`, `Manager.Client` (`rdl hf` now says "unknown
command"); README, USAGE, MCP, SPEC, THREATS, HANDOFF consistency; RedactURL
edge cases (no query, repeated and mixed-case names, encoded names, invalid
URLs, fragments, userinfo with `@` in the password); every audit write path
(`engine.audit`, `Dispatcher.log`); unused unexported identifiers and
capitalised error strings repo-wide (by script and by eye); `gofmt -l .`
empty, `go vet` for linux/windows/darwin, `go test -race ./...`, and every
package run twice.

Problems found and fixed:
- **Secrets still reached the audit log through `Result`:** a failed
  download logs `failed: <error>`, and Go's error quotes the full URL
  (including after redirects). Added `state.RedactText`, applied in
  `Audit.Log`.
- **Probe missed Hugging Face's SHA-256:** `X-Linked-ETag` was read only from
  the final (CDN) response; Hugging Face puts it on the redirect. Fixed with
  `linkedHeader` plus a test that fails on the old code.
- Added common names to the redaction list (`api_key`, `apikey`,
  `client_secret`, `refresh_token`, `id_token`, `private_token`).
- **CI still red after the lint fix:** `govulncheck` failed (on `main` too)
  because Go 1.24.13 has standard-library vulnerabilities fixed only in
  1.26.x. `ci.yml` now builds with `1.26.x` (go.mod keeps 1.24 as the
  minimum). All four checks green after that, `staticcheck` included.
- Removed a stray `fakeResolver` comment left by the deleted type; SPEC's
  "HF token" decision row marked removed.

Open: redaction is by parameter name only (see "Not done"). Release builds
should also use a patched Go (1.26.x or later).
