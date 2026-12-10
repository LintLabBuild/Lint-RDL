# 10 · Setup page in the web UI (at the PC only)
**Status:** 🔄 in review · **Issue:** — · **PR:** —

## Goal
Set rdl up from the web UI instead of a terminal: web password, Telegram,
torrents, faster downloads, save folders, MCP. At the PC the page can change
everything; through a tunnel (phone, Tailscale, Cloudflare) it only shows the
state, and the **server** refuses every change, even when someone sends the
exact request the page would send.

## What was built
- **At the PC or remote, per request** (`internal/webui/guard.go`, `AtPC`):
  a web request is "at the PC" only when all hold:
  - `RemoteAddr` is a loopback address;
  - no tunnel or proxy header (`ViaTunnel` is false);
  - `Host` is `localhost`, `127.0.0.1`, `::1` or the bind host when it is a
    loopback address, and never one of `web.hosts`.

  It is decided for every request, never for the session: a session signed in
  at the PC and then used through a tunnel is remote for that request. The web
  handler puts the answer into the request context
  (`command.WithAtPC`). `GET /session` also returns it as `at_pc`.
- **The check is in the dispatcher** (`internal/command/setup.go`). The new
  `setup <action>` command is owner only (users and agents get "not allowed
  for your role"). Every action except `status` also needs `command.AtPC`:
  - the CLI owner (`via cli`, also through the socket) is at the PC;
  - a web request is at the PC only with the per-request mark;
  - Telegram, MCP and the browser extension never are.

  The list of remote actions is an allowlist (`SetupRemoteActions`, only
  `status`), so a new action is at the PC only by default. A refusal says "this
  setting can only be changed at the PC" and goes into the audit log as
  `setup <action>`. The runner checks once more (defence in depth).
- **Setup actions** (`internal/setup`, runs inside `rdl serve`):
  - `status`;
  - `web-password` (flag `password`), `web-password-clear`, `web-hosts <name...>`;
  - `telegram-token` (flag `token`), `telegram-disable`,
    `telegram-pair` (flag `role` user|owner), `telegram-unpair <id|all>`;
  - `torrent-test`, `torrent-save` (flags `client`, `url`, `user`,
    `password`, `keep-password`), `torrent-disable`;
  - `roots-add|roots-remove <full path>`, `deny-add|deny-remove <full path>`;
  - `segments <1..16>`, `interfaces off|auto|<adapter...>`.
- **Shared with the CLI, not copied** (`internal/setup/shared.go`):
  - `SetTelegramToken`/`DisableTelegram` (checks the token with Telegram,
    0600 file plus DPAPI on Windows);
  - `Torrent.Connect`/`Save`, `DisableTorrent` (password in its own 0600
    file);
  - `EditList` (roots/deny/allow-private: absolute path, must exist, no
    overlap with protected folders);
  - `MCPConfig`.

  `rdl telegram setup|disable`, `rdl torrent setup|disable`,
  `rdl roots|deny|allow-private` and `rdl mcp --print-config` call these now.
  The web password uses the same `webui.Passwords` (salted PBKDF2 hash).
- **Secrets**:
  - they arrive only in flags, which are never logged (the API logs the
    command name and arguments, the audit log `setup <action>` and the
    result);
  - the runner also replaces any typed secret in an error message with
    `[hidden]`;
  - a pairing code comes back in `Data`, never in the logged message;
  - `status` only says set / not set.
- **`setup status`** gives one object:
  - web: password set, bind, hosts, the `tailscale serve` command;
  - Telegram: enabled, token set, bot running, paired accounts;
  - torrent: client, address, user, password set, connected (3 s check);
  - network: segments, interfaces, adapters as in `rdl net list`;
  - save folders: roots and deny;
  - start at login installed (`Autostart.Installed`, new);
  - browser registration (`rdl browser status`);
  - MCP snippet with this rdl's path;
  - `restart_needed`: `config.yaml` differs from the config the service
    started with, or the Telegram token changed.

  Away from the PC it is stripped to yes/no values and counts: no paths, host
  names, addresses, account names or IDs.
- **UI** (`static/index.html`, `app.js`, `app.css`): a **Setup** item in the
  sidebar (and in the phone's bottom bar), with these sections:
  - Web & phone access;
  - Telegram, where the pairing code is shown large with Copy;
  - Torrents, with Test connection;
  - Faster downloads: connections per file, and adapters off / auto / ticked;
  - Save folders and blocked folders;
  - AI agents (MCP), with copyable snippets;
  - Start at login & browser extension: status plus the command to copy.

  A "Restart rdl to apply" notice appears when needed. Through a tunnel, a
  banner says "You're away from the PC", each section shows its state and
  "Change this at the PC", and no controls are shown. Password fields are
  always empty and are cleared after sending.

## Screenshots
| | |
|---|---|
| At the PC | ![pc](screenshots/setup-pc.png) |
| At the PC, dark | ![pc dark](screenshots/setup-pc-dark.png) |
| At the PC, phone width | ![pc phone](screenshots/setup-pc-phone.png) |
| Through a tunnel, phone | ![remote](screenshots/setup-remote-phone.png) |
| Through a tunnel, phone, dark | ![remote dark](screenshots/setup-remote-phone-dark.png) |

## Not done / limits
- **Known limit of "at the PC":** a plain TCP forward (`ssh -L`, `socat`,
  a port forwarder) adds no proxy header and connects from 127.0.0.1, so it
  looks local. Whoever can set that up on this PC can already run programs
  as you, so this is not a new hole. The same limit is in docs/TUNNELS.md.
- Start at login (`rdl serve --install`) and browser registration
  (`rdl browser install`) are shown with their status and the command to
  copy, not run from the page: they write to the OS (systemd, Task Scheduler,
  registry).
- Most changes need a restart of the service (the page says so). Only the web
  password, pairing and unpairing work at once. There's no "Restart" button
  because the service can't restart itself without a supervisor.
- `allow-private`, `domain_allowlist`, `proxy` and `torrent.remote` remain
  CLI only.
- The torrent password is not DPAPI-protected on Windows yet (as in the CLI;
  it's on the cleanup list).
- The e2e test doesn't save a real Telegram token: there's no fake Bot API
  in the browser test. The Go tests cover it with a fake `getMe`.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestAtPC` (`internal/webui`) | Loopback with no header and a local host name → true. Each tunnel header, a `web.hosts` name, an unknown host, a LAN or Tailscale `RemoteAddr`, or a LAN bind host → false | The whole rule depends on this one function |
| `TestSessionAtPC` | The same session gives `at_pc: true` locally and `false` with a tunnel header or tunnel host | Decided per request, not per session |
| `TestAtPCActionsRefusedRemotely` (`internal/setup`) | For **every** action in `setup.Actions()` except `status`, and five ways in (Tailscale serve, a proxy that rewrites the host, a tunnel name without headers, another device, Cloudflare), a forged request with a valid cookie, CSRF token and Origin is refused. The runner refuses too. `config.yaml`, the password and the token are unchanged. Every refusal is audited. The same actions are not refused at the PC. No secret reaches the audit log | The owner's rule: "even if someone sends the request themselves, it must not happen". New actions are covered automatically |
| `TestOtherInterfacesNotAtPC` | Telegram, browser and MCP identities, even as owner, and a web identity without the per-request mark, are refused. The CLI owner is allowed | Only the person at the PC changes settings |
| `TestSetupRolesOverAPI` | Through the socket API's handler, agent- and user-role identities get "not allowed for your role", even for `status`. The owner CLI may | Agents and other users never see or touch setup |
| `TestStatusHasNoSecrets` | With a known token, torrent password and web password stored, `status` contains none of them (nor the hash). The remote status also lacks folders, host names, account names, IDs, adapter names and addresses, and the rdl path, but keeps the yes/no values and counts | Status is the one thing a tunnel may read |
| `TestActionsAtPC` | The web password is stored as a PBKDF2 hash. A short password, a bad token, 99 segments, a relative folder and a bad host name are refused, and the typed value is not echoed. A Telegram token is stored and the bot turned on. The pairing code is in `Data` only. Segments and adapters are saved. `restart_needed` turns on. Unknown actions are refused. The audit log has no secrets | The actions do what the CLI does |
| `TestInstalled` (`internal/service`) | Start at login is reported correctly on Linux (unit file) and Windows (`schtasks /Query`), and not supported on macOS. Looking changes nothing | The status shown is true |
| Existing `TestTelegramThroughService`, `TestTorrentCLI`, `TestServiceAndClientMode` | The CLI still behaves the same after moving its code to `internal/setup` | Refactor without regressions |
| `internal/webui/e2e/setup.e2e.js` (Playwright, not in CI) | At the PC (1280 px): every section and control is there and password fields start empty. Saving connections per file reaches `config.yaml` and shows the restart notice. Adding a save folder works. A wrong token is refused, not echoed, and its field cleared. The torrent error doesn't show the password. Dark mode and 390 px have no overflow. Through a tunnel (proxy headers on every request, 390 px, light and dark): an "away from the PC" banner, every section's state, no inputs or action buttons, no folder paths, and `at_pc: false`. A `fetch` with the real session and CSRF token is refused and the config is unchanged. No overflow, CSP violations or console errors, and no secrets in the audit log | The page really works, and the read-only view is backed by the server |
| `TestStylesFollowUIRules`, `TestNoHTMLSinksInScripts` (existing) | The new CSS uses only theme tokens and no gradients; the new JS has no HTML sinks | UI rules and XSS safety stay |

## Try it
```sh
rdl config set web.enabled true; rdl serve
rdl web open                         # at the PC → Setup: everything editable
go test ./internal/setup ./internal/webui
NODE_PATH=/opt/node22/lib/node_modules SHOTS=1 node internal/webui/e2e/setup.e2e.js
```

## Review
Independent review of `feature/10-setup-page` against `origin/main`.

**Checked:**
- `AtPC`: Host case, trailing dot (`localhost.` is refused), port, IPv6
  brackets, `127.0.0.2`, `::ffff:127.0.0.1`, an empty Host, a LAN or
  non-loopback `web.bind`, `web.hosts` names. Tunnel headers: Tailscale
  serve (`httputil.ReverseProxy` with `Rewrite`) always sets
  `X-Forwarded-Host` and, with TLS, `X-Forwarded-Proto`; cloudflared passes
  Cloudflare's `Cf-Connecting-Ip`/`Cf-Ray`/`X-Forwarded-For`; ngrok sets
  `X-Forwarded-For`. A `Connection: X-Forwarded-For` hop-by-hop trick can't
  strip them: Go's ReverseProxy removes hop-by-hop headers before
  `Rewrite`, and a `Director` proxy appends `X-Forwarded-For` after.
- The at-PC mark is per request: it is computed in `ServeHTTP` for every
  `/v1/` call, isn't stored in the session, and its context key is
  unexported. `X-Rdl-Identity` can't fake `cli:` as owner (a chosen
  identity is always lowered to user/agent). SSE, Telegram, MCP, the
  native host and the socket API: only the CLI owner (socket token) and a
  marked web request count as at the PC.
- Owner-only check, the allowlist, audit lines (`setup <action>`, no
  flags), the API log (name and args only), redaction of typed secrets,
  pairing code only in `Data`, remote status stripping.
- UI: every server string goes through `h()`/`textContent`; password
  fields are `type=password`, empty on render and cleared on send; CSP
  unchanged; theme tokens only. Playwright `setup.e2e.js` passes locally.
- CLI refactor (`telegram`, `torrent`, `roots/deny/allow-private`, `mcp
  --print-config`): same messages and behaviour; the only difference is
  that `rdl torrent setup --client aria2 --user x` no longer stores a user
  name aria2 never uses.
- Mutation checks: making `WithAtPC` always true, or adding `segments` to
  the allowlist, fails the tests. Adding `web-password` to the allowlist,
  or removing the dispatcher's check, did **not** (fixed below).
- `go vet ./...`, `go test -race ./...`, `GOOS=windows go vet`.

**Findings and fixes:**
1. *Medium, fixed.* `ViaTunnel` used `Header.Get`, which only sees the
   first value. A client sending an empty `X-Forwarded-For:` behind a proxy
   that appends its own header line (HAProxy `option forwardfor`), with
   `Host: localhost`, looked at the PC; the same hole let a tunnel in with
   no web password set. Any presence of a tunnel header now counts.
   Test: `TestAtPCEmptyTunnelHeader`.
2. *Medium (tests), fixed.* `TestAtPCActionsRefusedRemotely` takes its
   list from `SetupRemoteActions`, so adding `web-password` to that map
   allowed a remote password change with every test green; and since the
   runner re-checks, deleting the dispatcher's check went unnoticed too.
   Tests: `TestSetupRemoteAllowlist` (pins the map to `status`),
   `TestDispatcherSetupGuard` (a fake runner must never be called for a
   remote caller).
3. *Low (Windows), fixed.* The status runs `schtasks /Query` and `reg
   query` from the service. Started by the browser extension, the service
   has no console, so each Setup page load flashed console windows. They
   now run with `CREATE_NO_WINDOW`. Test: `TestQuietCommandNoWindow`
   (Windows CI).

**For the owner:** the "plain TCP forward" limit also covers TCP-mode
tunnels the owner sets up on purpose (`tailscale serve --tcp`, `ngrok
tcp`, `ssh -R`): anyone who reaches one, signs in and sends
`Host: localhost` is "at the PC". Only HTTP-mode tunnels are safe for the
Setup rule; the docs could say so explicitly.
