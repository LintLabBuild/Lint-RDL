# Reaching rdl from your phone

The web UI (`rdl serve` with `web.enabled: true`, see
[USAGE](USAGE.md#web-ui)) listens on `127.0.0.1:8765` only. To use it from a
phone or another computer, keep that bind and put a **private tunnel** in
front of it. rdl helps you not get this wrong:

- it **refuses to start** with a non-loopback `web.bind` and no password;
- while no password is set, it **refuses every request** that carries a
  tunnel or proxy header (`CF-Connecting-IP`, `X-Forwarded-For`,
  `Forwarded`, `X-Real-IP`, `X-Forwarded-Proto`, `Via`, Tailscale and ngrok
  headers). A forwarder that adds none of them and rewrites the host name to
  `localhost` (plain `ssh -R`, a port forwarder) looks like this PC, so
  **set the password before you open any tunnel**;
- it answers only the host names in `web.hosts` (plus `localhost` and
  `127.0.0.1`), so add your tunnel's name there.

So for every option below, first:

```sh
rdl web password                                   # at the PC, at least 10 characters
rdl config set web.enabled true
rdl config set web.hosts "[<your tunnel host name>]"
rdl serve --stop; rdl serve                        # or: systemctl --user restart rdl
```

| Option | Who can reach the sign-in page | Use it when |
|---|---|---|
| **Tailscale (recommended)** | Only your own devices | Always, if you can install Tailscale on the phone |
| Cloudflare Tunnel + Access | Only people Cloudflare Access lets in (your email) | You can't install Tailscale on the device |
| ngrok with OAuth / basic auth | Only accounts you allow | Quick, temporary access |

> **Use HTTP mode, never TCP mode.** rdl recognises a tunnel by the headers
> an HTTP tunnel adds, and then keeps settings read-only (they can only be
> changed at the PC). A TCP forward (`tailscale serve --tcp`, `ngrok tcp`,
> `ssh -R`, `socat`) adds none, so a remote browser would look like it is at
> the PC and could change every setting.

## Tailscale (recommended)

Install Tailscale on the PC and on the phone, signed in to the same account.
On the PC:

```sh
tailscale serve --bg --https=443 http://127.0.0.1:8765
tailscale serve status            # shows https://<pc-name>.<tailnet>.ts.net
rdl config set web.hosts "[<pc-name>.<tailnet>.ts.net]"
```

Open `https://<pc-name>.<tailnet>.ts.net` on the phone and sign in with the
password. HTTPS comes from Tailscale, so the session cookie is `Secure`.
`rdl web link --host <pc-name>.<tailnet>.ts.net` prints a one-time link with
that name if you'd rather not type the password (send it to yourself; it
works once, for 5 minutes).

**Never use `tailscale funnel`**: it publishes the page to the whole
internet. `tailscale serve` keeps it inside your tailnet. Undo with
`tailscale serve --https=443 off`.

## Cloudflare Tunnel + Cloudflare Access

1. In the Cloudflare dashboard (Zero Trust), create a tunnel and a public
   hostname, e.g. `rdl.example.com` → service `http://127.0.0.1:8765`. Run
   the connector on the PC (`cloudflared tunnel run <name>`). Leave the
   "HTTP Host Header" setting empty, so rdl sees `rdl.example.com`.
2. **Before** using it, add an Access application for `rdl.example.com`
   with a policy that allows only your email (one-time PIN). Without Access,
   anyone who finds the URL reaches the sign-in page.
3. `rdl config set web.hosts "[rdl.example.com]"`, restart the service.

You then sign in twice: Cloudflare Access (your email), then rdl's password.

## ngrok

ngrok's random URL is not protection. Always put ngrok's own login in front:

```sh
ngrok http 127.0.0.1:8765 --oauth=google --oauth-allow-email=you@example.com
# or: ngrok http 127.0.0.1:8765 --basic-auth "me:a-long-passphrase"
rdl config set web.hosts "[<the name ngrok prints>.ngrok-free.app]"
```

Restart the service after changing `web.hosts`. Free ngrok names change on
every start, so this suits occasional use.

## Not a tunnel: binding to the Tailscale address

You can also set `web.bind` to the PC's Tailscale IP (`100.x.y.z:8765`)
instead of using `tailscale serve`. rdl then requires the password, and the
connection is plain HTTP inside the Tailscale tunnel (still encrypted by
WireGuard). `0.0.0.0` (every network, including café Wi-Fi) is possible but
not recommended; rdl warns when it starts.

## Telegram

The Telegram bot (task 06) needs no tunnel: it connects out with long polling.
