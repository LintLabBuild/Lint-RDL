# Telegram bot

On a train, send a link to your bot from the phone, and the PC at home
downloads it. No AI, no web tunnel, no open port: `rdl serve` asks Telegram
for new messages (long polling, outbound HTTPS only).

## Set up (once, at the PC)

1. In Telegram, open **@BotFather**, send `/newbot`, pick a name and a
   user name ending in `bot`. BotFather answers with a token like
   `123456789:AAH...`. Treat it like a password.
2. At the PC:

   ```sh
   rdl telegram setup        # paste the token (hidden); rdl checks it with Telegram
   rdl serve                 # or restart the service if it already runs
   ```

   `setup` stores the token in `telegram-token` in the config folder
   (`0600`; on Windows also encrypted for your account with DPAPI), never
   in `config.yaml`, and sets `telegram.enabled: true`.
3. Pair your phone:

   ```sh
   rdl pair telegram         # shows: /pair 123456 (works once, 5 minutes)
   ```

   Send `/pair 123456` to your bot. Your Telegram account is now paired with
   the **user** role (`rdl pair telegram --owner` pairs it as owner).

   Paired accounts are saved and survive a restart. Open pairing codes and
   the bot's buttons (save-folder choices, 15 minutes) are kept in memory on
   purpose, so restarting rdl cancels them: run `rdl pair telegram` again,
   or send the link again.

`rdl telegram status` shows whether the bot is on and how many accounts are
paired; `rdl pair list` lists them; `rdl unpair telegram <id|all>` removes
them (at once, even while the service runs); `rdl telegram disable` turns
the bot off and deletes the token.

## Use it

Send a link (or `/add <link>`). The bot first says what it is, then offers
where to save it:

```
You:  https://huggingface.co/.../model.safetensors
rdl:  🔗 model.safetensors
      safetensors model · 6.5 GB · resumable
      📦 291 tensors, F16
      [💾 Save to Models]  [📂 Choose folder…]  [✖ Cancel]
You:  (taps Choose folder…)
rdl:  Where to?
      1) Models: last time for huggingface.co/Comfy-Org
      2) Projects ▸ (last: Lint-RDL): you use this for models
      [1) Models] [2) Projects ▸] [◀ Back] [✖ Cancel]
You:  (taps Projects ▸)  → its folders, newest first, + ✅ Save here, ➕ New folder, ◀ Back
rdl:  ⬇️ model.safetensors
      42% · 2.7 GB of 6.5 GB · 11 MB/s · ETA 5m50s
      To /home/me/Projects/Lint-RDL · id k3j9a2
      …(the same message is edited as it goes)…
rdl:  ✅ model.safetensors done · 6.5 GB
      SHA-256 OK (matches) 3f9a…
      Saved to /home/me/Projects/Lint-RDL/model.safetensors
```

Choosing a folder teaches rdl, exactly like the picker in `rdl get`.

| Command | |
|---|---|
| `/add <link>` or just the link | Probe, then pick a folder |
| `/list` | Your downloads (newest 15) |
| `/status <id>` · `/why <id>` | One download; why it went to its folder |
| `/pause` `/resume` `/cancel` `/retry <id>` | Control your downloads |
| `/folders` · `/ls [folder]` · `/disk` | Save folders, their subfolders, free space |
| `/whendone sleep\|hibernate\|shutdown\|nothing` · `/power <action>\|status` · `/cancelpower` | Owners only: asks Confirm, then every owner gets a countdown message with a Cancel button (see [USAGE.md](USAGE.md#power-sleep-hibernate-or-shut-down-when-done)) |
| `/whoami` · `/help` | |

A **user** sees and controls only the downloads they added. Owner-only
commands (`/parent`, power actions) answer "not allowed" for users.

**Progress:** one message per download, edited at most every 15 seconds
(state changes at once, but never more than one edit per message every
3 seconds). Final edit: ✅ done with the SHA-256, ❌ failed with the reason,
or ⏸ paused for disk space. You hear about the downloads you added; owners
also hear about every other finished job when `telegram.notify_owner_all`
is `true`.

Links you send while the PC is off wait at Telegram (up to 24 hours) and are
handled when `rdl serve` starts.

## Settings

| Key | Default | |
|---|---|---|
| `telegram.enabled` | `false` | Start the bot in `rdl serve` (`rdl telegram setup` sets it) |
| `telegram.allow_groups` | `false` | Answer paired users in group chats too. Off: group chats are ignored |
| `telegram.notify_owner_all` | `false` | Paired owners hear about every finished or failed job |

The bot uses rdl's `proxy` setting if set (else the system proxy). Restart
the service after changing these.

## Privacy: what goes to Telegram

Telegram's servers see what you send the bot (the links) and what it
answers: file names, sizes, file types and contents summaries from the
probe, folder names and paths on your PC, progress, SHA-256 hashes and error
messages. **Never file contents**: the bot can't upload or open files. If
folder names are private, keep that in mind. Telegram chats with bots are
not end-to-end encrypted.

## Security

- Only paired accounts are answered; everyone else is ignored (only `/pair`
  and `/start` get a short "pair at the PC" hint). Pairing codes are
  6 digits, single use, 5 minutes; 5 wrong codes lock that Telegram account
  and that chat out of `/pair` for 15 minutes, and 20 wrong codes from
  anyone cancel every open code.
- Inline buttons carry a random id, bound to the account that got them, and
  expire after 15 minutes or once used; taps from anyone else are refused.
- Every name, path, link and error is HTML-escaped before it is shown.
- The token never appears in logs (rdl removes `bot<token>` from every log
  line).

Details: [THREATS.md](THREATS.md#telegram-bot-internaladapterstelegram-task-06).
