# 05 · Browser extension + native messaging
**Status:** ✅ merged · **Issue:** #1 · **PR:** [#17](https://github.com/LintLabBuild/Lint-RDL/pull/17)

## Goal
People download in the browser. Now rdl takes those downloads over (resume,
verify, suggest the folder) without the user doing anything different, and
a GitHub repository is one click from a clone with the folder picker.

| The rdl window (light) | Dark | GitHub repository |
|---|---|---|
| ![](screenshots/popup-light.png) | ![](screenshots/popup-dark.png) | ![](screenshots/popup-git-light.png) |

GitHub button: ![](screenshots/github-button-light.png)
([dark](screenshots/github-button-dark.png)) · Toolbar popup:
[light](screenshots/toolbar-light.png), [dark](screenshots/toolbar-dark.png)
· [Settings](screenshots/options-light.png) · [Link rdl can't get](screenshots/popup-refused-light.png)

## What was built
- **`rdl native-host`** (`internal/nativehost`, `cmd/rdl/browser.go`):
  - Chrome/Firefox framing: 4-byte little-endian length + JSON; messages over
    1 MB refused unread, answers over 1 MB turned into an error; stdout
    carries only frames (logs go to `native-host.log`, through
    `state.RedactText`, never arguments).
  - Requests `{id, browser?, cmd, args, flags}` (unknown fields refused),
    answered `{id, ok, message, data}`; up to 4 run at once, so a slow probe
    doesn't hold up the job list.
  - Allowlist: probe, suggest, children, folders, ls, add (`to`, `name`,
    `sha256`, `reason`, `kind`, `size`), list, status, pause, resume, cancel,
    retry, why, mkdir, with exact argument counts. Everything else is refused
    in the host.
  - Identity `browser:<name>` (chrome, edge, brave, chromium, firefox, opera,
    vivaldi) with the **user** role, sent to the service through
    `internal/client` as a downgrade of the owner's token.
  - Not running: starts `<absolute rdl path> serve` detached (no shell,
    null stdio, own session; Windows: detached process group, breaking away
    from the browser's job when allowed) and waits up to 8 s; otherwise
    "rdl isn't running: run `rdl serve --install`". A cached connection is
    health-checked per request, so a restarted service (new token) is found
    again.
  - rdl recognises being started directly by the browser: first argument
    `chrome-extension://…` (plus `--parent-window=` on Windows), or Firefox's
    manifest path followed by `rdl@lintlab`.
- **`rdl browser install | uninstall | status`** (`internal/nativehost/install.go`):
  manifests `com.lintlab.rdl.json` (stdio, absolute rdl path;
  `allowed_origins` = the extension ID, `allowed_extensions` = `rdl@lintlab`
  for Firefox). Linux: Chrome always, Chromium / Brave / Edge / Firefox when
  their folder exists; macOS the same under `Library/Application Support`;
  Windows: manifests in `%APPDATA%\rdl\browser` and `reg add HKCU\Software\…\NativeMessagingHosts\com.lintlab.rdl /ve /t REG_SZ /d <file> /f`
  for Chrome, Chromium, Edge, Brave and Mozilla through an injectable runner.
  `--dir` (custom profile), `--extension-id` (another copy).
- **Stable extension ID** `hifjggkfgfbbhjdkmpljflgoapmllbfn` from a fixed
  public `key` in the manifest (the private key isn't kept; the stores sign
  their own copies). Firefox: `rdl@lintlab`.
- **The extension** (`extension/src`, plain JS, no libraries, no build step
  besides copying): one source, built by `go run ./extension/build` into
  `extension/dist/chrome` (MV3 service worker) and `extension/dist/firefox`
  (MV3 background scripts, gecko ID), icons drawn by the script, plus zips.
  - `background.js`: `downloads.onCreated` → the settings decide → cancel
    and erase the browser's download → the rdl window (`pick.html`) with the
    link, referrer, browser file name, MIME and size. Too-quick downloads
    that already finished stay in the browser. Context menu on links and
    media (`http(s)` only). Badge = active rdl downloads (polls while any are
    active, then closes the host). Messages are validated (`lib.js`
    `validateMessage`).
  - `pick.html`: probe first (type, size, resumable, SHA-256, signed link,
    Git installed, contents, warnings), then up to 5 suggestions with
    reasons, a parent's subfolders newest first with **New folder**,
    **Other…** to browse; **Download with rdl** (`add` with `to`, `reason`,
    `kind`, `sha256`, `size`) or **Let the browser download it** (restarts
    the browser download once; not captured again).
  - `popup.html` (toolbar): this browser's rdl downloads with Pause / Resume
    / Retry / Cancel, refreshed every 2 s by patching rows in place (a text
    selection survives). A finished row shows the full saved path and a Copy
    path button; if the file was deleted or moved (`file_missing`, checked by
    rdl on each `list`) the row is hidden, or marked "File deleted" when
    *Hide finished downloads whose file was deleted* is off. **Remove from
    list** / **Clear finished** call `remove` (history only; files stay).
  - Context menu: one entry per context with its own title (link, image,
    video, audio, page), so the browser's submenu never shows two identical
    "Download with rdl" lines.
  - `options.html`: capture on/off, minimum size (1 MB; unknown size is
    captured), excluded sites (subdomains included), hold Alt to skip rdl
    (asks for the optional all-sites + `scripting` permissions and registers
    `alt.js` only then), whether the popup lists finished downloads and
    hides those whose file is gone.
  - `github.js` + `github.css`: on `/owner/repo` and `/owner/repo/tree/<ref>`
    a **Download with rdl** button after the Code button, styled with
    GitHub's own button variables (light and dark). Code button found by
    three strategies (React primary button / `<get-repo>` / a "Code"
    button or summary); none found → nothing injected. Turbo/pjax events and
    a throttled MutationObserver (250 ms) handle client-side navigation; the
    button follows the URL (`/tree/dev`) and leaves non-repository pages.
  - Same look as the web UI (its tokens: one accent, pills, thin borders,
    soft shadows, light/dark); strict CSP, no inline scripts or styles, all
    text through `textContent`.
- Docs: [`docs/BROWSER.md`](../../BROWSER.md) (install per browser,
  capture, settings, troubleshooting, permissions, store publishing),
  USAGE, README, THREATS (new section), HANDOFF (Windows checks).

### Decisions
- **rdl gets the clicked link, not the browser's final link.** rdl follows
  the redirects itself (each hop through the URL policy), signed CDN links
  expire, and Hugging Face sends the SHA-256 on the redirect
  (`X-Linked-ETag`). The e2e test checks that the HF resolve link is what
  rdl receives.
- **`downloads.onCreated` in both browsers** (Firefox has no
  `onDeterminingFilename`); the size comes from `totalBytes` when known.
- **The badge isn't refreshed at browser start**: that would start rdl's
  service every time the browser opens.
- **Browser name in the request**, from a fixed list (Chrome, Edge and Brave
  look the same to the host). It only separates job lists; the role is
  always user.

## Not done / limits
- **Cookie forwarding** for logged-in or gated downloads (issue #1's opt-in
  per-site cookies). Such links fail in rdl; **Let the browser download it**
  is the way out. The Referer isn't sent by rdl either.
- **Store publishing** (Chrome Web Store, Edge Add-ons, AMO signing): see
  BROWSER.md. Firefox loads it only as a temporary add-on until it is signed.
- **Safari** (needs an Xcode app wrapper).
- "**All links on this page**" in the context menu (batch).
- `blob:`/`data:` downloads stay in the browser. A download started by a
  form **POST** can't be recognised (the downloads API doesn't give the
  method): it is captured, rdl's GET usually fails, and "Let the browser
  download it" repeats it as a GET too. Exclude the site (or turn capture off) for
  such sites.
- Not tested in Edge, Brave or Firefox here (only Chromium); not tested on
  Windows or macOS by hand (HANDOFF lists the checks). GitHub's live DOM
  wasn't reachable: the button is tested on a fixture shaped like GitHub's
  current header.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestFraming` (`internal/nativehost`) | Little-endian length; two messages read one byte at a time; clean EOF vs cut header/body (`ErrUnexpectedEOF`); exactly 1 MB accepted, 1 MB + 1 and 4 GB refused unread; oversize writes refused | The browser's pipe delivers partial reads, and a bad length must not make the host allocate gigabytes |
| `TestAllowlistAndIdentity` | All 15 allowed commands reach the runner as `browser:chrome` (or `browser:firefox`) with role user and their flags; parent, power, when-done, move, relink, whoami, limit, disk, verify, `dup`, `resume-mode`, wrong argument counts, an unknown browser, a 9 KB argument, an upper-case name, an `identity` field and junk are refused without reaching it | The browser can only do what a user may, and never choose the owner |
| `TestOversizeMessageAndAnswer` | An answer over 1 MB becomes an error answer with the request's ID; a message over 1 MB gets an error and ends the connection | Chrome drops oversized answers, and the host must not hang on a huge message |
| `TestAutoStart` | Not running → started once and found; a healthy connection is reused; a restarted service is found again (old one closed); a failed start or a service that never comes up → the "run `rdl serve --install`" error; a service that refuses us is reported, not restarted | The extension works without a manual `rdl serve`, and says what to do when it can't |
| `TestStartDetached` | A real detached child (the test binary) starts and runs on Linux and Windows; a missing executable errors | The Windows creation flags and the Unix session are accepted by the OS |
| `TestLaunchedByBrowser` | Chrome's origin argument (with `--parent-window`), Firefox's manifest path + ID (also on Windows, `.JSON`) are recognised; `get chrome-extension://x`, another extension ID, no args are not | rdl can be the manifest's `path` itself, without a wrapper script |
| `TestExtensionIDMatchesKey` | The key in `extension/src/manifest.json` gives exactly `ChromeExtensionID` | The ID in the host manifests always matches the extension |
| `TestManifests` | Exact Chrome manifest (`allowed_origins` with the ID and an extra one) and Firefox manifest (`allowed_extensions`) | Wrong fields mean the browser refuses to start rdl |
| `TestLinuxPaths`, `TestMacPaths` | Only Chrome on a bare home; all five folders once the browsers exist; Firefox gets its manifest; status installed / points to another rdl / not installed; uninstall removes; a relative rdl path is refused | Manifests go where each browser reads them, and only for installed browsers |
| `TestWindowsRegistryArgs` | The exact `reg add … /ve /t REG_SZ /d <file> /f` calls for Chrome, Chromium, Edge, Brave and Mozilla (Firefox gets its own manifest), `reg query … /ve` for status, `reg delete … /f` for uninstall (fake runner) | The registry is right without touching the real one in tests |
| `TestNativeHostThroughService` (`cmd/rdl`) | Started as Chrome would (`chrome-extension://…/ --parent-window=0`), the host starts the service (injected starter), lists, probes and adds through it; the job is owned by `browser:chrome` via `browser` with the reason; parent, power, move, whoami, `dup` refused; Firefox sees none of Chrome's jobs; `native-host.log` has the result and no `SECRET123` from the link | The whole path from browser frames to a finished download, on Linux and Windows CI |
| `TestNativeHostNotRunning` | Started as Firefox would; a start failure answers with the request ID and the `rdl serve --install` advice | The user gets a clear message, not a silent failure |
| `TestBrowserInstallDir` | `rdl browser install --dir` writes a manifest with this rdl's absolute path and the extra ID; status; bad ID refused; uninstall; bad subcommand | The command a user and the e2e test run |
| `TestBuild` (`extension/build`) | Both builds: Chrome has the key and a service worker, Firefox the gecko ID and background scripts without the key; exactly the 4 permissions and github.com; CSP has `script-src 'self'` and nothing unsafe; icons and zips; no `innerHTML`, `eval`, `new Function`, `document.write` or remote URLs in any source | Minimal permissions and no HTML/code sinks stay that way |
| `extension/test/lib.test.js` (Node, `node --test`) | Capture rules (off, size threshold incl. unknown size, excluded link/final/page host with subdomains, blob/data, finished, bypass, own download, Alt only when enabled); a Hugging Face resolve link is captured; site normalising; GitHub repo paths (root, `/tree/<ref>`, reserved names, issues/blob refused); `validateMessage` (sender ID, github.com only for the button, exact keys, https GitHub repo links only, pages only for browser downloads, no `file:`/`javascript:`) | The extension's decisions, tested without a browser |
| `extension/test/e2e.js` (Playwright, Chromium, **not in CI**) | The real unpacked extension in Chromium (new headless) with a real `rdl serve`: its ID is the fixed one; **(a)** a link to `rdl-testserver` is captured, the browser's download cancelled, the window shows size and resumable, Other… → New folder "From browser" → Download → the file on disk with the right SHA-256; **(b)** a Hugging Face-style resolve link (302 with `X-Linked-ETag`/`X-Linked-Size` to a signed "CDN" link) is captured with the resolve link, shows the SHA-256, suggests the folder learned in (a) first, and the file is verified; **(c)** on a GitHub fixture page (route interception of `github.com/octocat/Hello-World`) the button sits right after Code, survives a Turbo-style re-render to `/tree/dev`, leaves `/issues`, comes back, and opens the window with kind git (Git installed, no browser fallback); **(d)** "Let the browser download it" makes one browser download and no new rdl window; **(e)** a 10 KB file and an excluded site are not captured; the toolbar popup lists the 2 jobs; every job is `browser:chromium`; **(g)** a download that needs the browser's cookie: rdl's probe says "Access denied (403)", the browser button becomes the main one, and the browser completes the download; **(h)** a link rdl's policy refuses shows the reason and keeps the browser fallback; **(i)** a page script's `click()` on the GitHub button opens nothing; **(f)** no console errors or CSP violations on any page | The two cases the owner named, end to end, in a real browser |

## Try it
```sh
go build -o rdl ./cmd/rdl && ./rdl browser install
go run ./extension/build          # then Load unpacked: extension/dist/chrome
./rdl browser status
go test ./internal/nativehost ./cmd/rdl ./extension/build
node --test extension/test/lib.test.js
NODE_PATH=/opt/node22/lib/node_modules node extension/test/e2e.js --screenshots
```

## Review
**Verdict: APPROVE WITH NOTES.**

Checked: the whole diff; framing (4 GB / over-1 MB lengths refused unread,
partial reads, garbage, unknown fields); allowlist (exact commands, argument
counts, flags; parent/power/remove/config/`serve --stop` unreachable, the
service also applies the user role); identity always `browser:<name>` user
(a message can pick only another fixed browser name, which only separates
job lists); auto-start (absolute exe, `serve` only, no shell, null stdio);
argv detection; manifests (exact IDs, absolute path), `reg` arguments
(Go quotes paths with spaces), uninstall touches only what install wrote;
background message validation, no HTML sinks, CSP, permissions; bypass
can't loop (one-shot + `byExtensionId`) and only extension pages can ask
for it. gofmt, vet (linux/windows/darwin), `go test -race` (new packages
×3), `node --test`, the Playwright e2e in Chromium: all pass. Screenshots
follow the UI rules.

Found and fixed (with tests):
- The page's own scripts could `click()` the injected GitHub button and open
  rdl windows without the user; `alt.js` likewise trusted synthetic Alt
  clicks. Both check `isTrusted` now (e2e (i), `TestBuild`).
- A link rdl can't get (403 needing the browser's login, 404, refused by
  policy) still offered "Download with rdl" as the main button, which would
  only fail. Now the reason is a warning, a line says the browser may have
  the login, and "Let the browser download it" is the main button (e2e
  (g), (h)).
- The limits said form-POST downloads stay in the browser; they are
  captured (the downloads API has no method). Documented here and in
  BROWSER.md.

Open: cookie forwarding (gated files go through the browser fallback);
POST downloads need the site excluded; badge + popup polling use ~50 of
the 60 commands/minute a non-owner gets (fine now, watch it if more
polling is added); options page: the size field is indented slightly
differently from the checkboxes; Windows/macOS/Firefox by hand (HANDOFF).
