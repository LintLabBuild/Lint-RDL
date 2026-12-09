# 04c · UI motion, icon buttons, sidebar layout, theme tokens
**Status:** 🔎 in review · **Issue:** #7 (web UI part) · **PR:** [#18](https://github.com/LintLabBuild/Lint-RDL/pull/18)

## Goal
A friend said the web UI looked AI-generated; the owner mostly liked it but
wanted motion on the progress bar, buttons that look like real buttons and
explain themselves, a page structure where "Add a download" doesn't look
out of place, smooth list changes, and colours that are easy to change
later. Server behaviour and security are unchanged.

![Desktop, light](screenshots/desktop-light.png)

Demo video (add → stripes → pause / resume → finish moves to Finished →
cancel): [`demo.webm`](demo.webm)

## Before / after
Before: [`../04b-ui-polish/screenshots/`](../04b-ui-polish/screenshots/) · After: [`screenshots/`](screenshots/)

| | Before | After |
|---|---|---|
| Desktop, light | ![](../04b-ui-polish/screenshots/desktop-light.png) | ![](screenshots/desktop-light.png) |
| Desktop, dark | ![](../04b-ui-polish/screenshots/desktop-dark.png) | ![](screenshots/desktop-dark.png) |
| Adding a link | ![](../04b-ui-polish/screenshots/desktop-add-light.png) | ![](screenshots/desktop-add-light.png) |
| Phone | ![](../04b-ui-polish/screenshots/phone-light.png) | ![](screenshots/phone-light.png) |

More after shots: [phone, dark](screenshots/phone-dark.png),
[phone add](screenshots/phone-add-light.png),
[tooltip](screenshots/tooltip-light.png),
[Finished view](screenshots/desktop-finished-light.png),
[Folders view](screenshots/desktop-folders-light.png),
[sign-in](screenshots/login-light.png).

## The owner's points → what was done
1. **Progress bar with motion.** While downloading, slanted stripes move
   along the fill (a CSS `background-position` animation of a 45° stripe
   pattern on the bar only). Paused: the same stripes stand still
   (`animation-play-state: paused`) and the bar turns amber. Queued: faint,
   still stripes on the track. Verifying: full bar, a slow purple
   "breathing". Done: full and green. Progress updates now patch the row in
   place (`morph()` in `app.js`), so the bar element, its stripe animation
   and the width transition carry on instead of restarting on every event.
   Under `prefers-reduced-motion` nothing moves.
2. **Real buttons that explain themselves.** Every action is icon + label,
   one height (32 px; 28 px in rows), 8 px radius, a clear hover, a pressed
   state (inset shadow, 1 px down), a focus ring, 150 ms transitions. One
   icon style (24-unit grid, 2 px round strokes), built with DOM calls:
   Pause ⏸, Resume ▶, Retry ↻, Move… (folder + arrow), Clear (broom; the file
   stays), **Why here? (eye)**, Check (magnifier), Download (arrow). **Cancel
   is red: a light red tint, a red border, red text and a ×** (6.7:1 light,
   ≥ 4.5:1 dark; first built as a solid red button, toned down in review by
   the owner because several solid red buttons were too loud). Resume and
   Retry are the same kind of tinted button in the accent colour. A custom tooltip (one `#tip` element, `role=tooltip`,
   linked with `aria-describedby`) shows the label and what the button does
   on hover (after 350 ms) and at once on keyboard focus; Escape, a click or
   scrolling hide it. The same words are in each button's `aria-label`
   (starting with the visible label). On a phone, "Why here?" in a card is
   an icon button with that label.
3. **Layout.** Desktop (> 760 px): a left sidebar with **Downloads** (count),
   **Finished** (count), **Folders**, the live status and Settings; the main
   area shows the selected view. "Add a download" is a link bar at the top of
   the main area (link icon, input, Check); the probe and the folder choice
   open **inside** it, under the bar, so it's one block. Queue and Finished
   are each a bordered group (header with title and count, rows separated by
   hairlines), not loose cards. Phone: a compact top bar, Queue and Finished
   stacked, a bottom navigation (Downloads, Folders, Settings); tapping a
   section's title folds it (chevron, animated height), remembered per
   section in `localStorage` (`rdl.collapsed.queue` / `.finished`).
4. **Motion for list changes** (WAAPI + CSS, durations from the theme): a new
   row expands and slides down into place (class `enter`); a finished
   download first shows its "done" moment in the queue (bar fills green,
   check icon, "✓ Done" pill), then collapses there and enters Finished (the
   Finished count bumps); Cancel tints the row red, then it collapses and
   shows up under Finished as Cancelled; Clear collapses the row; pause /
   resume stop / start the stripes; sections fold with a height animation;
   the probe panel opens and closes the same way. 150–300 ms, eased, all off
   under reduced motion (durations become 0 and `app.css` turns animations
   and transitions off).
5. **Theming in one place.** `static/theme.css` holds every token: accent
   (+ derived tints via `color-mix`), button colours incl. danger, surfaces,
   borders, text, status colours, pills, radii, a 4 px spacing scale,
   shadows, motion durations / easings, stripe size and speed, bar height,
   fonts, layout widths; light, dark and reduced-motion variants. `app.css`
   uses only tokens (a test enforces it). The accent picker still works (it
   sets `--accent`). Guide: [`docs/THEMING.md`](../../THEMING.md).

Kept: strict CSP (no inline scripts/styles, CSSOM / WAAPI only), no HTML
sinks, the probe-first add flow, suggestions with parent ▸ children, Move,
Why here?, the Folders view, sign-in, relative paths cut by whole segments,
keyboard use with a visible focus ring, contrast ≥ 4.5:1.

## What was built
- `internal/webui/static/theme.css` (new): all design tokens.
- `internal/webui/static/app.css`: rewritten on tokens: shell (sidebar /
  top bar / bottom nav), link bar + probe, grouped sections, buttons,
  tooltip, bar states, motion states, phone layout, reduced motion.
- `internal/webui/static/index.html`: new structure (sidebar nav, link bar,
  groups with toggles, tooltip element), static icons as inline SVG markup.
- `internal/webui/static/app.js`: icon set + `btn()` (icon, label, tooltip,
  aria-label); tooltips; views and sections; keyed list reconcile + `morph()`
  (rows updated in place); enter / leave / finish / cancel motion; probe
  panel animation.
- `login.html` loads `theme.css` too.
- Docs: [`THEMING.md`](../../THEMING.md), USAGE (Web UI), README.

## Not done / limits
- Still checked in headless Chromium only (not Firefox / Safari / real
  phones); Playwright still not in CI.
- On touch screens tooltips don't show (no hover); the words are in the
  `aria-label` for screen readers, and every phone button except "Why here?"
  and "⋯" keeps its visible label.
- Moving between Downloads and Finished on desktop switches views rather
  than animating a row across views; the Finished count bumps instead.
- `color-mix()` still needed (as in 04/04b) for the derived accent tints.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestStylesFollowUIRules` (`internal/webui`, updated) | `theme.css` has no gradient; in `app.css` a gradient appears only in `.bar` rules; `app.css` has no raw colour, defines no token and uses only tokens `theme.css` defines; pill pairs exist for light and dark; key tokens (accent, danger, radius, spacing, shadow, motion, status, stripe) exist; reduced motion is handled in both files | Theming stays in one file, and nobody brings back gradient buttons or a colour that ignores dark mode |
| `TestSecurityHeadersEverywhere` (kept, + `/theme.css`) | CSP and content type on the new stylesheet; no inline scripts / styles / handlers in the HTML | The new layout didn't weaken the CSP |
| `TestNoHTMLSinksInScripts` (kept) | Icons, tooltips and rows are built with DOM calls and `textContent` | No XSS through file names in tooltips or rows |
| `web.e2e.js`: stripes | A downloading bar's fill has `animation-name: bar-stripes`, `running`, a stripe gradient; 1.2 s of progress events later it's still the same element; after Pause it's `paused` and the paused colour; after Resume `running` again | The stripes really move, stop when paused, and don't restart on every update |
| `web.e2e.js`: reduced motion | With `reducedMotion: 'reduce'` every bar has `animation-name: none`, `document.getAnimations()` is empty, a new row gets no enter animation, button transitions are `0s` | People who ask for no motion get none |
| `web.e2e.js`: buttons | Every visible `.btn` has an SVG icon, a visible label or aria-label, a `data-tip` whose words are also in its aria-label, no gradient; icons are pause / play / rotate / x / eye / broom for Pause / Resume / Retry / Cancel / Why here? / Clear; Cancel is tinted red (red text and ×, light red tint, red border, not a solid fill), contrast ≥ 4.5:1; card buttons share one height | "Buttons look like buttons, every button describes itself", and Why here? has the eye |
| `web.e2e.js`: tooltips | Hovering Pause shows "Pause · Stop for now…"; leaving hides it; Tab onto Check shows its tooltip with `aria-describedby="tip"` and a focus ring; Escape hides it | Explanations reach mouse and keyboard users |
| `web.e2e.js`: views | Desktop has the left sidebar; Downloads shows only the queue, Finished only the finished list (`#finished`), Folders only folders; the nav shows counts; the probe opens inside the link bar | The new structure works |
| `web.e2e.js`: phone sections | At 390 px: top bar, fixed bottom nav, both sections stacked; tapping "Queue" collapses it (aria-expanded false, body hidden), still collapsed after a reload, tapping again expands it with a height animation; no overflow; no CSP violation | Collapsing works and is remembered |
| `web.e2e.js`: list motion | The added download arrives with class `enter`; when it finishes it gets `finishing` in the queue, then sits under Finished and not in the queue; Cancel gives the row `cancelling` with a red tint, then it leaves the queue and shows as Cancelled under Finished; Clear removes rows | The motion runs and every item ends in the right place |
| `web.e2e.js`: theme tokens | Injecting `:root:root { --accent: … }` into `theme.css` through the CSSOM recolours the Check button, a running bar and the active nav item; the Settings accent picker still recolours the UI | "Change one variable" really works |
| `web.e2e.js` (kept, adapted) | Sign-in (link once, password), probe, parent ▸ children newest first, download into the chosen folder, Why here?, compact finished rows, relative paths cut by whole segments at 390 px and restored at 1280 px, the "⋯" keyboard flow, pill contrast, no overflow at 1440 / 1280 / 1024 / 853 / 640 / 390 px, hostile names as text, folders view, no CSP violations, no console errors | The old guarantees still hold |

## Try it
```sh
go test ./internal/webui
NODE_PATH=/opt/node22/lib/node_modules node internal/webui/e2e/web.e2e.js
SHOTS=1 node internal/webui/e2e/web.e2e.js   # rewrites screenshots/ and demo.webm here
```

## Review
**Verdict: approve** after the fixes below (pushed on this branch).

Checked: the diff; all screenshots against 04b; CSP (no inline style /
script, no violations in any view, desktop and phone); no HTML sinks;
hostile names; stripes kept across progress events and paused / resumed;
reduced motion; ten downloads finishing within a second; idle CPU; tooltips
by mouse and keyboard (Escape); aria-labels; focus order; contrast of every
visible text light and dark; theme.css as the single source and the
THEMING.md examples; no overflow at 1440 → 390 px; add flow, parent ▸
children, Move, Why here?, Folders, sign-in, accent picker. `gofmt`, `go
vet` (linux / windows / darwin), `go test -race ./...` and the browser
script (with `SHOTS=1`) pass.

Found and fixed:
- **Cancel** (owner's call in review): tinted red like Resume / Retry (red
  text and ×, light red tint, red border) instead of a solid red fill;
  tokens `--danger-text`, `--danger-tint-bg / -hover / -border`, light and
  dark (6.7:1 light, ≥ 7:1 dark).
- **Contrast**: `--text-faint` was 3.0–3.2:1 in light (the "Live" text,
  the link placeholder) and 4.46:1 in dark; the system accent (Chromium's
  default blue under white text) was 4.2:1 on Check and the nav count; links
  and folder crumbs used `--accent` (3.5:1 in dark). Now all ≥ 4.5:1; the
  system accent is nudged 15% away from its text colour where the browser
  supports relative colours.
- **Desktop section titles** were a focusable button with `aria-expanded`
  that did nothing (sections only fold on a phone): no tab stop and no
  `aria-expanded` on desktop now.
- **Every progress event re-measured every path** (a forced layout per
  row): an unchanged path now keeps its fitted text.
- The logo stroke was a raw `#fff` (now `--on-accent`); the verifying pulse
  speed is a token (`--breathe-speed`); THEMING.md listed wrong radius
  values.
- The hostile test folder showed up as "Projects ▸ (last: <img …>)" in the
  add screenshot: the e2e now deletes it before the screenshots.
- New browser checks: ten downloads finishing at once (one row each, no
  duplicate ids, nothing stuck mid-collapse, no long task), clearing ten at
  once, idle (no `requestAnimationFrame` loop, no running animation, one 1 s
  ticker that only re-renders while a job is retrying), contrast of all
  visible text in light / dark at 1280 and 390 px, desktop titles.

Open: tooltips don't exist on touch (words are in the aria-label); still
only headless Chromium; a job removed from the CLI stays in an open page
until the next refresh (no server event; older than this task).
