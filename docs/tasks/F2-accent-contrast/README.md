# F2 · Fix: accent-coloured text was hard to read
**Status:** ✅ merged · **Issue:** — · **PR:** [#23](https://github.com/LintLabBuild/Lint-RDL/pull/23)

## Goal
Text drawn in the accent colour must be readable with any accent: the system
one (some Android phones report a dull grey-blue) or one picked in Settings.
That text is the Retry and Resume buttons, the active nav item, the
"Downloading" pill and folder breadcrumbs.

## What happened
On a phone in light mode, the UI demo page showed that text almost
invisible. There were two causes:
1. **The demo page, not rdl.** The script that builds the standalone demo
   moved the dark-mode accent mixes (accent mixed with white) out of the
   dark `@media` block, so light mode used them too. The script was fixed and
   the demo rebuilt; the real app never had this.
2. **A real but smaller gap in rdl.** In light mode the text was 72% accent +
   28% black. A light accent such as yellow (#c9a227) gave 3.95:1 against
   its tinted background, under the 4.5:1 that normal text needs.

## What was built
- `internal/webui/static/theme.css`: light-mode `--accent-text` and
  `--pill-blue-fg` are now 62% accent + 38% black. With the default blue this
  is a little darker; yellow now gives 5.1:1, and a grey accent 6:1.

## Tests
| Test | What it proves | Why it matters |
|---|---|---|
| `TestAccentTextIsReadable` | For 8 accents (default blue, phone grey, dark slate, yellow, light blue, orange, green, violet), redoes the theme's color-mix in light and dark mode and checks accent text against the strongest accent tint is ≥ 4.5:1. Fails on the old 72% (yellow: 3.95). | The accent is chosen by the system or the user, so the theme must hold up for colours we never see; a later theme edit can't quietly make it unreadable again. |

Checked by hand in headless Chromium (light, dark, Pixel 7 size) with a grey
and a slate accent forced: all accent text measured ≥ 4.8:1.

## Not done / limits
- White text on a solid fill (the Check button) with a very light accent
  picked in Settings is still low (yellow: 2.4:1). The system accent already
  pairs with its own text colour; for picked colours, choosing black or white
  text by brightness is a follow-up.
