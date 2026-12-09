# 04b · UI polish: buttons, status pills, depth, icons, compact finished rows
**Status:** 🔎 in review · **Issue:** #7 (web UI part) · **PR:** [#15](https://github.com/LintLabBuild/Lint-RDL/pull/15)

## Goal
The owner found the web UI "a little too bland": "Why here?" looked like a
link, "Done" didn't look like a tag, and there were no shadows. Keep the
restraint, add clarity and a bit of character. Server behaviour and
security are unchanged.

![Desktop, light](screenshots/desktop-light.png)

## Before / after
Before: [`../04-web-ui/screenshots/`](../04-web-ui/screenshots/) · After: [`screenshots/`](screenshots/)

| | Before | After |
|---|---|---|
| Desktop, light | ![](../04-web-ui/screenshots/desktop-light.png) | ![](screenshots/desktop-light.png) |
| Desktop, dark | ![](../04-web-ui/screenshots/desktop-dark.png) | ![](screenshots/desktop-dark.png) |
| Phone | ![](../04-web-ui/screenshots/phone-light.png) | ![](screenshots/phone-light.png) |

More after shots: [add, light](screenshots/desktop-add-light.png),
[add, dark](screenshots/desktop-add-dark.png),
[phone, dark](screenshots/phone-dark.png),
[phone add](screenshots/phone-add-light.png),
[phone folders](screenshots/phone-folders-light.png),
[sign-in](screenshots/login-light.png).

## What was built
All in `internal/webui/static` (`app.css`, `app.js`, `index.html`):
- **Actions look like buttons.** Every job action (Pause, Resume, Retry,
  Move…, Why here?, Cancel, Clear) is a small secondary `<button>` with a
  light border, one height (30 px in cards, 28 px in rows). Cancel and Clear
  are destructive: subdued red text and border, never a filled red. The
  "open" hint on a parent-folder suggestion is drawn as a small button chip.
  Breadcrumbs in the folder dialog stay links (they're navigation).
- **Status is a real tag.** A filled pill with a dot: tinted background and
  matching text per state. Downloading = accent (blue by default, follows
  the accent setting), Done green, Failed red, Paused / waiting for space /
  folder missing amber, Queued / Retrying / Cancelled grey, Verifying
  purple. Separate light and dark colours; text contrast ≥ 4.5:1 (checked
  in the browser test).
- **Depth you can see.** Light: a soft two-layer shadow on cards
  (`0 1px 2px` + `0 4px 12px`, 6 % black), a little stronger on hover for
  clickable cards (folder suggestions); the top bar gets a hairline shadow.
  Dark: no shadows; the page is darker (`#0f1114`) than the cards
  (`#1a1d21`) and cards get a faint 1 px top highlight.
- **A little character.** An inline-SVG file-type icon per download (model,
  video, audio, image, archive, document, program, repository, other; from
  the job kind and the file extension, drawn with DOM calls). Progress bar
  6 px in the accent colour with speed and time left beside it. Bolder
  header (bigger logo, heavier wordmark, active tab in accent text).
- **Finished downloads are compact rows** under "Finished (n)": icon · name
  over size · folder · Done pill · Move… / Why here? / Clear. Active,
  queued, paused and failed jobs stay full cards in "Queue"; when nothing is
  moving it says "Nothing downloading right now." On a phone a finished row
  is one line: its actions open under a "⋯" button.
- **Paths relative to their save folder**: `to Downloads › Projects ›
  Lint-RDL` (deepest matching save folder or pinned folder, its label first;
  outside any save folder the path is shown as it is). The full path is in
  the tooltip. When a path is too long, **whole segments** are dropped
  from the start (`… › Games › Cyberpunk 2077 › Mods`), so the last folder
  stays visible (review note from task 04); only when the last segment
  alone doesn't fit is its end cut with "…". Done in `app.js` by measuring
  the element (a `ResizeObserver` re-fits it on resize). The same in the
  add card ("to Downloads › Models"), the folder dialog, and the folders
  view (`…/Downloads/Projects`).
- **"Remove" is now "Clear"**, with the tooltip "Clear from the list. The
  file stays where it is."

## Not done / limits
- Icons come from the file extension only (`.bin` stays "other"), not from
  the probe's type detection, which the job doesn't store.
- Still checked in headless Chromium only (not Firefox / Safari / real
  phones); Playwright still not in CI.
- The CSS still uses `color-mix()` (as in task 04), so very old browsers get
  untinted pills.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestStylesFollowUIRules` (`internal/webui`) | `app.css` has no gradient; every pill colour pair (`--pill-*-bg/fg`) is set for light **and** dark | A later CSS edit can't bring back gradients or leave a pill unreadable in one mode |
| `TestNoHTMLSinksInScripts`, `TestSecurityHeadersEverywhere` (kept) | Icons and paths are built with DOM calls and `textContent` only; strict CSP, no inline styles or scripts | The polish didn't weaken XSS defences |
| `web.e2e.js`: pills | Every visible pill has its own background (not the card's) and text contrast ≥ 4.5:1, in light and in dark | "Done" reads as a tag, and stays readable |
| `web.e2e.js`: buttons | Every job action is a `<button>` with a visible border, one height per layout; Cancel / Clear are not filled red | Actions look like what they are |
| `web.e2e.js`: depth | Light cards have a box shadow; in dark the card surface differs from the page and has an inset top highlight | The owner asked "where are the shadows?" |
| `web.e2e.js`: compact rows | Finished jobs are `.compact` rows under "Finished (n)" and < 72 px tall at 1280 px; no finished job among the full cards; at 390 px each row is one line (< 64 px), its actions hidden until "⋯" is pressed, and opening it overflows nothing | Attention goes to what's moving |
| `web.e2e.js`: paths | A finished job shows `Downloads › Models` with the absolute path as `title`; the long one shows the whole relative path at 1280 px; at 390 px (also in the phone light/dark runs) every path starts with `… ›` or a whole first segment, every shown segment is whole, only a lone last segment may be cut at its end; "to" and the path are ≤ 8 px apart; back at 1280 px the full path returns | Short, readable paths; never a cut word at the start ("…loads"); the useful end is never hidden (task 04 review note, 04b review) |
| `web.e2e.js`: keyboard (review) | Enter on "⋯" (aria-label "Actions for …") opens the row and keeps focus, Tab reaches "Move…" with a visible focus ring, Escape closes it and returns focus | The phone menu works without a mouse |
| `web.e2e.js`: icons, Clear | Jobs carry `model` / `other` icons; no button says "Remove", every "Clear" on a done job says the file stays | Small cues; no one fears losing a file |
| `web.e2e.js` (kept) | No overflow at 1280 / 1024 / 853 / 640 / 390 px; hostile `<img onerror>` folder and 200-character names render as text without overflow; no CSP violations or console errors; sign-in, probe, picker, pause/resume, password | The old guarantees still hold |

## Try it
```sh
go test ./internal/webui
NODE_PATH=/opt/node22/lib/node_modules node internal/webui/e2e/web.e2e.js
SHOTS=1 node internal/webui/e2e/web.e2e.js   # rewrites docs/tasks/04b-ui-polish/screenshots
```

## Review
**Verdict: APPROVE** (after the fixes below).

**Checked:** the whole diff; all 9 screenshots against task 04's and the
UI rules (one accent, no gradients, visible but soft depth, pills read as
tags, actions as buttons, no clipping); CSP unchanged, no inline
styles/scripts/handlers in the HTML, JS only sets CSSOM styles (allowed by
`style-src 'self'`, no CSP violations logged), no HTML sinks; the hostile
name step; pill contrast ≥ 4.5:1 light and dark; "⋯" has an aria-label;
focus ring visible; add flow, parent children, download, pause/resume,
folders view, sign-in (link and password). `gofmt`, `go vet`
(linux/windows/darwin), `go test -race -count=1 ./...`, Playwright with
screenshots: all pass.

**Found and fixed:**
- Long paths were cut **mid-word at the start** ("to …loads › Games ›
  Cyberpunk 2077 › Mods", "…ust not clip the layout"), and the RTL box
  left an extra gap after "to". Now whole segments are dropped from the
  start in JS (DOM measurement, re-run on resize); only a lone last
  segment is cut at its end. Playwright checks it at 390 px, in both
  phone runs, and that 1280 px restores the full path. The old code fails
  the new checks.
- "⋯" re-rendered the row, so keyboard focus was lost and Escape did
  nothing: it now toggles in place, keeps focus, and Escape closes it
  (Playwright keyboard check).

**Open:** Playwright still not in CI; "Why here?" still re-renders its
card (focus goes back to the page), as before this task. CI on the review
commit: one of two ubuntu runs failed `TestRelinkExpiredLink`
(`internal/engine`, "job … is running; pause it first" right after the
job was seen failed): a flaky engine test this task doesn't touch
(passes 20× locally with `-race`; the other ubuntu run and both Windows
runs passed). Worth a look in the engine.
