# 04 · Web UI (served by the service)
**Status:** 🔎 in review · **Issue:** #7 (web UI part) · **PR:** [#14](https://github.com/LintLabBuild/Lint-RDL/pull/14)

## Goal
Control downloads from a phone or any browser (over Tailscale or a tunnel),
and give desktop users a real UI, without anyone else on the network or any
website being able to drive rdl.

![Desktop, light](screenshots/desktop-light.png)

| Adding a link (probe + suggested folders) | Dark | Phone |
|---|---|---|
| ![Add](screenshots/desktop-add-light.png) | ![Dark](screenshots/desktop-dark.png) | ![Phone](screenshots/phone-light.png) |

More: [phone add](screenshots/phone-add-light.png),
[phone folders](screenshots/phone-folders-light.png),
[sign-in](screenshots/login-light.png).

## What was built
- **Web listener in `rdl serve`** (`cmd/rdl/serve.go` `startWeb`): only when
  `web.enabled: true`, on `web.bind` (default `127.0.0.1:8765`). It refuses
  to start with a non-loopback bind and no password (clear error), warns on
  `0.0.0.0`, and serves the UI plus the same API (`/v1/command`,
  `/v1/events`, `/v1/health`) through a second `api.Server` that shares the
  dispatcher and gets every engine event. `/v1/stop` and `/v1/web/link` don't
  exist there.
- **`internal/api/session.go`**: `Sessions` (in memory, random 256-bit ID +
  CSRF token, idle 12 h, absolute 7 days, injectable clock) and
  `SessionAuth`, a new `Authenticator` acting as `web:owner` (owner role)
  that also wants the CSRF header on anything but GET. New socket route
  `POST /v1/web/link` (owner only) and `client.WebLink`.
- **`internal/webui`**: the handler (`webui.go`), checks (`guard.go`) and
  passwords (`password.go`):
  - security headers on every response: CSP `default-src 'none';
    script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self';
    form-action 'self'; frame-ancestors 'none'; base-uri 'none'`, `nosniff`,
    `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, COOP/CORP;
  - `Host` allowlist (bind host, `localhost`, `127.0.0.1`, `::1`,
    `web.hosts`), `Origin` must equal the host on every non-GET request,
    CSRF token in `X-Rdl-Csrf`;
  - sign-in: one-time codes (256-bit, single use, 5 min) and the password
    (salted PBKDF2-SHA256, 600 000 rounds, `web-password` `0600` in the
    config folder, read on every check so a new password needs no restart,
    one hash at a time); per-address backoff after 5 failures (1 s doubling
    to 15 min);
  - cookie `rdl_session`: `HttpOnly`, `SameSite=Strict`, `Secure` when the
    request is HTTPS (TLS or `X-Forwarded-Proto: https`); logout;
  - all files embedded with `go:embed` (`static/`), no CDN, no fonts.
- **The UI** (`internal/webui/static`, plain HTML/CSS/JS, no build step):
  - Queue: live progress over SSE (state, speed, ETA, next retry, errors and
    notices), pause / resume / cancel / retry / remove / move… / "Why here?",
    a live dot, toasts when a download finishes or fails.
  - Add: paste a link → probe first (type, size, resumable, SHA-256, signed
    link expiry, warnings, notes, verdict, contents list for ZIP / folder /
    repository / safetensors) → "Save to": up to 5 suggestions with their
    reasons (the first is preselected); a parent `▸` opens its subfolders
    newest first with "New folder"; "Other…" browses the save folders →
    Download sends `add` with `to`, `reason` and `kind`, so rdl learns. Web
    folders need "Download all N files" ticked.
  - Folders: save folders (and pinned ones), parent folders (mark / unmark
    while browsing), free space per save folder.
  - Settings: accent colour (system `AccentColor` where the browser has it,
    else a calm blue; 7 presets or your own, kept in `localStorage`), sign
    out.
  - Design rules: one accent, no gradients, thin borders, very light
    shadows, light/dark from the system, every long name ends in "…" with
    a tooltip, phone layout below 560 px. Server text only ever goes into
    `textContent`.
- **Commands**: `children <folder>` (subfolders newest first, all roles,
  path-policy checked) for the picker; `rdl web [status]`, `rdl web link
  [--host]`, `rdl web open` (runs only the system opener with the URL:
  `xdg-open`, `open`, `rundll32 url.dll,FileProtocolHandler`),
  `rdl web password [--clear]` (no echo: `stty` / `SetConsoleMode`).
- **Config**: `web.hosts: [a, b]` (validated plain host names, lower-cased).
- Docs: USAGE (Web UI), CONFIG (`web.*`, password file), TUNNELS (Tailscale
  serve, Cloudflare Tunnel + Access, ngrok with auth, `web.hosts`), THREATS
  (new section), README, HANDOFF.

### Decisions
- **Login links use a button, not the GET.** Opening `/login?code=…` only
  shows "Sign in to rdl"; the code is spent by the button's POST (Origin
  checked). Chat apps that preview links can't use the code up or get a
  session, and the code leaves the address bar at once.
- **Tunnels: password required, links allowed.** While no password is set,
  any request with a tunnel/proxy header is refused (403), even with a valid
  link: a password-less UI must never be reachable through a tunnel. With a
  password set, login links also work through a tunnel: they are 256-bit,
  single-use, 5-minute secrets that only the owner can make at the PC over
  the socket, so they are no weaker than the password, and handy for a phone
  (`rdl web link --host <tunnel name>`).
- **Rate limit key = remote IP.** Behind a tunnel every browser shares the
  tunnel's address; that only slows an attacker more (the owner can always
  use `rdl web link` at the PC). Tunnel headers are not trusted for this,
  since they can be forged by direct clients.
- **Origin must equal Host** (same host and port): a page on another local
  port (`localhost:3000`) is same-site for cookies but still refused.
- Sessions in memory: a service restart signs out (simple, nothing to leak).
- The bind check fails `rdl serve` as a whole: a security misconfiguration
  should be loud, and the person is at the PC.

## Not done / limits
- **Pairing for more users** (user-role web accounts, QR pairing): one owner
  account is enough for now; task 06 brings pairing.
- **Power panel** (sleep/shutdown when done): task 09.
- **Browser extension** (task 05) and **Telegram** (task 06).
- **Desktop window / tray** (Wails/Tauri, systray): needs libraries and a
  screen, on the PC.
- Chat box (spec 9.2) and TOTP: not built.
- Sessions don't survive a service restart; all tunnel clients share one
  failed-login budget.
- Tried in headless Chromium only; real phones, Firefox, Safari (and the
  `AccentColor` there) and Windows' accent colour are for the PC.
- The Playwright test is not in CI (CI has no Playwright).

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestLoginCodeSingleUseAndExpiry` (`internal/webui`) | Opening a link twice sets no cookie; the POST signs in once, the second POST is 401; an expired (5 min + 1 s, injected clock) or made-up code is 401; links for `0.0.0.0` use 127.0.0.1, tunnel links need a `web.hosts` name and use https; codes are never logged | Passwordless sign-in at the PC can't be replayed, guessed or used up by a link preview |
| `TestPasswordHashVerify` | Hash format `pbkdf2-sha256$600000$salt$hash`, random salt; right password verifies, wrong/empty don't; tampered, truncated or foreign hashes never verify; the store refuses < 10 characters, writes only the hash, `0600`, clears | The password can't be read from disk and verification is sound |
| `TestRefuseNonLoopbackWithoutPassword` | 127.0.0.1, localhost, ::1 start without a password; 0.0.0.0, ::, 100.x, 192.168.x, `:8765` need one; a bad bind is an error | Nobody exposes a password-less UI by mistake |
| `TestHostAllowlist` | Bind host, localhost, 127.0.0.1, ::1 and `web.hosts` are answered; `evil.example` → 421 on every route; empty Host refused; `0.0.0.0` is never a valid Host | DNS rebinding can't reach the UI |
| `TestOriginAndCSRF` | A command with session + Origin + CSRF works (as `web:owner`); no Origin, `null`, another site, another local port, no or wrong CSRF → 403; `SessionAuth` alone also refuses a POST without CSRF; foreign-origin login and logout without CSRF are refused; after logout the session is dead | Websites can't make your browser drive rdl |
| `TestSessionCookieFlags` | `HttpOnly`, `SameSite=Strict`, `Path=/`, 64-hex (256-bit) ID; no `Secure` on plain http, `Secure` over TLS and with `X-Forwarded-Proto: https` | The cookie can't be read by scripts, sent cross-site or leak over http behind a tunnel |
| `TestSessionExpiry`, `TestSessionsExpiry` (`internal/api`) | Used every 11 h a session lives until 7 days, then dies; 12 h idle kills it; an expired session on `/` redirects to `/login` | Stolen or forgotten sessions end |
| `TestLoginRateLimit` | 5 failures free, the 6th starts a wait: the right password then gets 429 + `Retry-After`; another address is unaffected; the wait doubles; a bad login link counts; after waiting the right password works and resets; cap 15 min; the password is never logged | Password guessing is slow |
| `TestLoginRateLimitParallel`, `TestLoginRateLimitIPv6Prefix` (review) | 40 parallel wrong guesses: at most 6 are checked, the rest get 429; IPv6 addresses in one /64 share a budget | Parallel requests or address rotation can't skip the backoff |
| `TestNoHTMLSinksInScripts` (review) | `app.js` and `login.js` contain no `innerHTML`, `outerHTML`, `insertAdjacentHTML`, `document.write`, `eval`, `new Function` | Server text can't become HTML or code by a later edit |
| `TestSecurityHeadersEverywhere` | CSP (no `unsafe`, no http), nosniff, no-referrer, DENY on `/`, redirects, the sign-in page, JS, CSS, SVG, 404, path tricks, API 401/200 and the refused-Host answer; right content types; the HTML has no inline scripts, styles, handlers or outside URLs | The CSP holds on every response, so injected content can't run |
| `TestUnauthenticatedAPI` | Command, events, health, session with a made-up cookie → 401; `/v1/stop` and `/v1/web/link` don't exist on the web listener; the socket's bearer token isn't accepted there | The API needs a web session, and the browser can't stop the service or mint links |
| `TestSSEWithSession` | Without a session 401; with one the stream has CSP, and gets `done` and `progress` events of jobs added by others (web owner sees all); after logout a new stream is 401 | Live progress works, only for a signed-in owner |
| `TestTunnelHeaders` | Without a password, CF/X-Forwarded-For/Tailscale/ngrok/Forwarded requests → 403, even with a valid link; the same request without the header works; with a password the page, the link (Secure cookie) and the password work through the tunnel | A tunnel never exposes a password-less UI; the documented decision holds |
| `TestWebLinkRoute` (`internal/api`) | Web off → clear message; the owner gets the link; a downgraded agent → 403; the link isn't logged | Only the person at the PC mints login links |
| `TestWebThroughService` (`cmd/rdl`) | `serve` with `0.0.0.0` and no password fails; `web link` without a service says so; `web password` refuses two different entries, then stores only a hash (not in config.yaml); `serve` starts the web UI; `web link` / `--host` / `open` (fake opener, URL only) work; the link signs in, `whoami` runs as `web:owner` with Origin + CSRF; the link works once; the code isn't in the log | The whole feature end to end, on Linux and Windows CI |
| `TestChildrenNewestFirst` (`internal/command`) | `children` lists subfolders newest first, refuses folders outside the save folders, survives the API decode | The picker's parent ▸ view |
| `TestWebHosts` (`internal/config`) | `hosts: [A, 'b']` parses, lower-cases, round-trips through Render; schemes, ports, paths, wildcards and a bind without host are refused | Tunnel names can't widen the Host allowlist by accident |
| `internal/webui/e2e/web.e2e.js` (Playwright, not in CI) | Real service + test server: sign in with `rdl web link` (code leaves the address bar, second use refused), cookie flags, probe shown first (size, resumable), ≤ 5 suggestions + Other… with reasons, parent ▸ shows children newest first, download into the picked folder with live progress to done, pause and resume another job, "Why here?", no "null" text, no element overflowing its container at 1280 / 1024 / 853 / 640 / 390 px (100–200 % zoom and a phone), folders view and free space, a folder named `<img src=x onerror=…>` and a 200-character file name render as text (no `<img>` created, nothing runs) and overflow nothing at 1280 / 390 px, no CSP violations, no console errors, wrong password refused, password sign-in works | The UI really works in a browser and isn't clipped |

## Try it
```sh
rdl config set web.enabled true
rdl serve                      # log says: web UI on http://127.0.0.1:8765
rdl web open                   # in another terminal: opens the UI, press "Sign in"
rdl web password               # for a phone or a tunnel (see docs/TUNNELS.md)

go test ./internal/webui ./internal/api ./cmd/rdl
# Browser test (needs Node + Playwright with Chromium; not run in CI):
node internal/webui/e2e/web.e2e.js
SHOTS=1 node internal/webui/e2e/web.e2e.js   # also refreshes the screenshots
```

## Review
**Verdict: APPROVE WITH NOTES** (after the fixes below).

**Checked:** the whole diff; login codes (POST only, single use, 5 min,
GET can't spend them), PBKDF2 (random salt, 600 000 rounds, constant-time,
`0600`, never logged), sessions (256-bit, new on sign-in so no fixation,
`HttpOnly`/`SameSite=Strict`/`Secure` on HTTPS, idle + absolute expiry,
logout kills it), non-loopback refused without a password, tunnel headers
refused without one, Host allowlist, Origin + CSRF on every non-GET
(all of `/v1/command`, login, logout), SSE needs a session, no `/v1/stop`
or `/v1/web/link` on the web listener, web owner = CLI owner with no config
commands. Every JS render path (no `innerHTML`/`eval`, no `href`/`src`
from data), CSP and headers on every response. All 7 screenshots against
the UI rules (one accent, no gradients, light borders/shadows, ellipsis,
phone and dark fine). `gofmt`, `go vet` (linux/windows/darwin),
`go test -race ./...`, webui/api `-count=3`, Playwright (all pass).

**Found and fixed:**
- **Parallel guesses skipped the backoff**: the throttle was checked
  before the (serialized) PBKDF2, so 40 parallel wrong passwords were all
  verified. Throttle check, verification and failure count now share one
  lock (`TestLoginRateLimitParallel`: at most 6 checked).
- IPv6 clients could rotate addresses to reset the budget: now counted per
  /64 (`TestLoginRateLimitIPv6Prefix`).
- More tunnel headers count (`Tailscale-Funnel-Request`,
  `X-Forwarded-Proto`/`-Port`, `Via`); TUNNELS/THREATS say a forwarder
  that adds no header and rewrites Host to localhost (`ssh -R`) can't be
  detected, so set the password first.
- Added `TestNoHTMLSinksInScripts` and an e2e step with a hostile
  `<img onerror>` folder name and a 200-character file name (renders as
  text, no overflow).

**Open items (not blocking):**
- Paths end in "…" on a phone, so the last (most useful) folder is the
  part hidden; the full path is in the tooltip. A middle ellipsis would be
  nicer.
- The web session is a full owner, so once task 09 lands it can sleep or
  shut down the PC; decide then whether that needs a confirm step.
- The failed-login map is pruned only after 24 h (bounded by the number
  of addresses/64s an attacker controls); the cookie could use the
  `__Host-` prefix on HTTPS.
- Playwright stays out of CI.
