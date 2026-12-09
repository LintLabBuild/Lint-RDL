# Theming the web UI

Every colour, radius, spacing step, shadow and motion timing of the web UI
lives in **one file**: [`internal/webui/static/theme.css`](../internal/webui/static/theme.css).
The components (`app.css`) use only these variables (design tokens), never
raw colours, so changing the look means editing `theme.css` and rebuilding
(`go build ./cmd/rdl`: the files are embedded in the binary).

A test keeps it that way: `TestStylesFollowUIRules` (`internal/webui`) fails
if `app.css` uses a raw colour (`#hex`, `rgb()`…), defines its own token,
uses a token `theme.css` doesn't define, or uses a gradient anywhere except
the progress bar's stripes.

## How the file is laid out

1. **Base tokens** (light mode) in `:root`.
2. **Derived tokens**: computed from the accent with `color-mix()`. Don't
   edit these; change `--accent` and they follow.
3. **Dark mode**: `@media (prefers-color-scheme: dark)` overrides the
   surfaces, text, borders, status colours and shadows.
4. **Reduced motion**: `@media (prefers-reduced-motion: reduce)` sets every
   duration to `0ms` (and `app.css` turns all animations off).

## Change the accent colour

One line:

```css
:root {
  --accent: #0f7f86;     /* teal */
  --on-accent: #fff;     /* text on an accent fill: keep contrast >= 4.5:1 */
}
```

Primary buttons, links, the moving progress bar, the active sidebar item and
its count, focus rings, the "Downloading" pill and tinted backgrounds all
follow. Note: where the browser knows the system accent (`AccentColor`,
e.g. Chromium, Firefox, Safari), the two `@supports` blocks right below
win, so the UI follows the system colour (the second one nudges it 15% away
from the system's text colour, because system accents don't promise a
4.5:1 contrast). To force your own colour for everyone, delete both blocks.

People can also pick an accent per browser in **Settings → Accent colour**;
that overrides `--accent` for them only (stored in `localStorage`).

## Change the button colours

```css
:root {
  --btn-bg: var(--surface);         /* normal buttons */
  --btn-fg: var(--text);
  --btn-border: var(--border-strong);
  --btn-hover-bg: var(--surface-2);
  --btn-active-bg: var(--surface-3);

  --danger: #c4291c;                /* the red itself */
  --danger-text: #a3201a;           /* Cancel's text and ×: keep >= 4.5:1 on the tint */
  --on-danger: #fff;                /* text on a solid red fill (error toast) */
}
```

Cancel is tinted like Resume / Retry, but red: a light red fill
(`--danger-tint-bg`, `--danger-tint-hover` on hover / press), a red border
(`--danger-tint-border`), red text and ×. The tints are derived from
`--danger` with `color-mix()` (stronger in dark mode, where `--danger-text`
is a light red). For a solid red Cancel instead, set
`--danger-tint-bg: var(--danger); --danger-tint-hover: var(--danger-hover);
--danger-text: var(--on-danger);`.

Size and shape: `--btn-height` (32 px), `--btn-height-sm` (28 px, job
actions), `--btn-pad-x`, `--btn-radius`, `--btn-font-size`,
`--btn-font-weight`, `--icon-size` (16 px) and `--icon-stroke` (2).
Example, rounder and a bit larger:

```css
:root {
  --btn-radius: 999px;
  --btn-height: 36px;
  --btn-height-sm: 32px;
}
```

Buttons are flat: no gradients (a UI rule; the test checks it).

## Change the corner radius

```css
:root {
  --radius-xs: 5px;   /* code, small chips */
  --radius-sm: 8px;   /* inputs, choices, tooltips, nav items */
  --radius: 12px;
  --radius-lg: 14px;  /* the link bar, Queue / Finished groups, dialogs */
}
```

Square look: set them all to `2px`.

## Spacing

A 4 px scale: `--space-1` (4) … `--space-8` (32). The page padding, the gap
between sections and the row padding use it.

## Surfaces, text, status

- Surfaces: `--bg` (page), `--surface` (groups, link bar), `--surface-2` /
  `--surface-3` (hover, pressed), `--side-bg` (sidebar).
- Lines: `--border`, `--border-strong`, `--divider` (between rows).
- Text: `--text`, `--text-muted`, `--text-faint` (all three stay at least
  4.5:1 on the page, the sidebar and the cards; the browser test measures
  every visible text in light and dark).
- Status: `--status-paused`, `--status-done`, `--status-verifying`,
  `--status-queued` (bar colours), and the pill pairs `--pill-*-bg` /
  `--pill-*-fg` (green, red, amber, grey, purple; blue comes from the
  accent). Keep each pill pair at a contrast of at least 4.5:1, in light and
  dark; the browser test measures it.

## Shadows

`--shadow-sm`, `--shadow` (cards, groups), `--shadow-lg` (dialogs,
tooltips), `--shadow-btn`, `--shadow-pressed`. Dark mode turns shadows off
and uses `--highlight` (a faint top edge) instead. No shadows at all:

```css
:root { --shadow: 0 0 #0000; --shadow-sm: 0 0 #0000; --shadow-btn: none; }
```

## Motion

```css
:root {
  --dur-fast: 150ms;    /* hover, press, colour changes */
  --dur: 220ms;         /* rows leaving, panels opening */
  --dur-slow: 300ms;    /* rows entering, sections folding, bar width */
  --dur-done: 900ms;    /* how long a finished row shows "Done" before it moves */
  --dur-tip-delay: 350ms;
  --ease-out: cubic-bezier(.2, .8, .2, 1);
  --ease-in-out: cubic-bezier(.4, 0, .2, 1);

  --stripe: rgb(255 255 255 / .24);  /* the stripes on a downloading bar */
  --stripe-size: 16px;
  --stripe-speed: 800ms;             /* lower = faster */
  --breathe-speed: 1400ms;           /* the "Verifying" pulse */
  --bar-height: 8px;
}
```

`app.js` reads the same tokens for its height animations (a new row
sliding in, a row collapsing, a section folding), so one change moves
everything. Calmer UI: double the durations and set `--stripe-speed: 1600ms`.
No motion at all for everyone: set every `--dur*` to `0ms` and
`--stripe-speed` to a huge value, or rely on the system's "reduce motion"
setting, which already does that.

## Try a change without rebuilding

Open the web UI, open the browser's developer tools, select `<html>` and add
`--accent: #c03d68` to its style: the whole UI follows at once. Copy what
you like into `theme.css`.
