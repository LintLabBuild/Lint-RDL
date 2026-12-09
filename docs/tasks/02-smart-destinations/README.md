# 02 · Smart destinations v1
**Status:** 🔎 in review (reviewed: approve with notes) · **Issue:** #6 (v1 only) · **PR:** [#12](https://github.com/LintLabBuild/Lint-RDL/pull/12)

## Goal
Every download costs a "where does this go?" decision. rdl now suggests the
right folder from the folders the user chose before, with a short reason,
and Enter accepts the best guess.

## What was built
- **`internal/places`** (new):
  - `FeaturesOf(url, name, kind)`: three opaque keys per download: the site
    (lower-case host without `www.`), the path key (site + first folder of
    the link, e.g. `nexusmods.com/skyrimspecialedition`,
    `huggingface.co/Comfy-Org`; empty for `site.com/file.zip`) and a coarse
    category from the extension table (`.safetensors/.gguf/.ckpt/.pt/.pth/.onnx`
    → model, ...), falling back to the sniffed `inspect` kind.
  - `Store` (`places.json` in the state folder, written with
    `state.WriteFileAtomic`, `0600`; missing or corrupt file = empty):
    `Record`, `Correct` (a move forgets the choice it corrects),
    `AddParent`/`RemoveParent`/`Parents`, injectable clock.
  - `Suggest`: counting with recency decay (half-life 30 days); weights path
    key 4, site+category 3, site 2, category 1. Candidates: earlier choices,
    marked parents, `SaveFolders()` (roots and favorites) and the default
    folder. At most 5. Choices older than 60 days that weren't repeated are
    ignored and pruned on the next write. Every folder is re-checked with
    `ResolveDir`, so gone or no-longer-allowed folders are skipped. Folders
    inside a marked parent collapse into one entry, `Projects ▸ (last: X)`.
    Each suggestion has a reason ("last time for nexusmods.com/cyberpunk2077",
    "you use this for images", "your default folder").
  - `Children`: a parent's subfolders via `PathPolicy.List`, newest first by
    modification time, names only.
- **Command layer** (`internal/command/places.go`): `suggest <url> [name]`
  (all roles), `move <id> <folder>` (own jobs; owner any), `why <id>` (own
  jobs), `parent add|remove|list <folder>` (owner only). `add` with an
  explicit `to` records the choice (owner and user roles; never agents),
  default-folder adds are not recorded, and a `reason` flag is stored on the
  job.
- **Engine**: `Manager.Move` (`internal/engine/move.go`): finished files only,
  Git repositories refused, target through `ResolveDir` +
  `ReserveUniqueName` + `CheckFinalPath`, source re-checked, job's `Dir`,
  `Name`, `FinalPath` and `DestReason` updated and audited.
  `state.Job.DestReason` and `AddRequest.DestReason` are new.
- **CLI**: the `rdl get` picker (`cmd/rdl/interactive.go`) shows up to 5
  suggestions with reasons, Enter = first, `o` or a typed path for another
  folder; a parent opens its children (newest first, `n) New folder` via
  `Mkdir`, `.` the parent itself, `b` back). `get`, `add`, `add-batch` learn
  from an explicit folder. New commands: `rdl suggest`, `rdl move`, `rdl why`,
  `rdl folders parent add|remove|list`.
- **MCP**: read-only `suggest_folder {url, name?}` returning
  `{suggestions: [{path, label, reason, parent?}]}`. `add` still never picks a
  folder for agents.
- Docs: `docs/USAGE.md` (new "Smart destinations" section), `docs/MCP.md`,
  `docs/THREATS.md` (new section), README feature row.

## Not done / limits
- **Auto-save** ("always save .safetensors from huggingface.co to AI/Models")
  is v2.
- **Filename-word matching** (`DBMS_unit4.pdf` → `DBMS`) is v2; names are
  never interpreted.
- **Moved-folder tracking** by file ID / inode: a renamed or moved folder is
  simply no longer suggested until it is chosen again.
- **Per-device profiles** (phone → `Downloads/From Phone`) need the daemon.
- **Choice log + replay** and `rdl places stats` (top-1/top-3 accuracy).
- **Web, Telegram and extension pickers** come with tasks 03–06; they will
  call the same `suggest` command.
- rdl does not yet *offer* to mark a parent when you save into different
  children of one folder; the owner marks it with `rdl folders parent add`.
- Two rdl processes recording at the same moment: the last write wins (one
  choice may be lost). The daemon (task 03) will be the single writer.
- `rdl move` does not cross drives (a rename only); it says so.

## Tests and why
| Test | What it proves | Why it matters |
|---|---|---|
| `TestFeatures` (`internal/places`) | Site without `www.`/port/case, path key only when the link has a folder, extension table (models, images, ...) and kind fallback; non-http links refused | The keys are the whole model; they must be stable and opaque |
| `TestAcceptanceCyberpunk` | `nexusmods.com/cyberpunk2077/...` after one Cyberpunk choice → that folder first, reason "last time for nexusmods.com/cyberpunk2077" | HANDOFF acceptance row 1 |
| `TestAcceptanceUnseenGameSameSite` | `nexusmods.com/skyrimspecialedition` never seen → the other nexusmods.com folders first; with `Games` marked parent, one `Games ▸` entry instead | Acceptance row 2: the site key covers new editions |
| `TestAcceptanceCollegePDF` | PDF from drive.google.com after PDFs went to `College/Sem 5/DBMS` with `College` marked parent → `College ▸ (last: DBMS)` | Acceptance row 3 |
| `TestAcceptancePinterestPNG` | PNG from pinterest.com after one choice → that folder first; a PNG from another site still finds it ("you use this for images") | Acceptance row 4 |
| `TestAcceptanceProjectsParent` | Three projects under a marked `Projects` → one entry `Projects ▸ (last: Lint-RDL)`; children listed newest first | Acceptance row 5 |
| `TestChildrenUsesPathPolicy` | Children skip hidden and `.rdl` folders and files; folders outside the save folders can't be listed | The child list obeys the path policy |
| `TestAtMostFive` | 8 learned folders → 5 suggestions | The picker stays short |
| `TestDecayAndPruning` | With an injected clock: a recent pick beats an older double pick; after 60 days a stale choice is ignored and pruned from the file; a reinforced one stays | Choices fade as designed |
| `TestDeletedFolderSkipped` | A recorded folder that was deleted is not suggested; the default folder still is | A gone folder must not break the picker |
| `TestCorruptFileTolerated` | Garbage `places.json` → default suggestion; next choice rewrites valid JSON (`0600` on Unix) | A damaged file must never block downloads |
| `TestNeverSuggestsOutsideSaveFolders` | Recorded folders or parents outside the save folders, hidden, or denied later are never suggested | Suggestions can't widen where rdl writes |
| `TestHostileFile` | A `places.json` with outside, `..`, relative paths and an outside parent only yields the valid folder; a file over 4 MB is not read and is replaced on the next choice | A damaged or planted file can't steer or stall rdl |
| `TestParentsAddRemove`, `TestCorrectionReplacesChoice` | Parent bookkeeping; a correction removes the wrong choice and keeps unrelated ones | `rdl move` teaches right away |
| `TestAddLearnsOnlyExplicitUserChoices` (`internal/command`) | Default-folder adds and agent `to` are not learned; a user's `to` is, with a reason; `why` shows the stored reason and is own-jobs only; bad links refused | Learning only from explicit user choices |
| `TestMove` | Move never overwrites (`file (1).bin`, existing file intact), refuses outside / `../` / missing / same folder / someone else's job / unfinished jobs, updates `FinalPath`, replaces the wrong choice, `why` explains | The correction path is safe and teaches |
| `TestParentOwnerOnly` | User and agent can't mark parents; outside folders and the default save folder refused; agents still get the parent in suggestions | Stored preferences change only by the owner |
| `TestMoveRefusals` (`internal/engine`) | Git repositories and files outside the save folders are not moved; unknown ids | The engine refuses even without the command layer |
| `TestConcurrentMoves`, `TestMoveErrorMessages` | Two moves of one job at once run one after the other: one file, no leftover placeholder, the job points at it; cross-drive (EXDEV / `ERROR_NOT_SAME_DEVICE`) and vanished-file errors say so | Moves stay safe when racing, and failures are understandable |
| `TestMoveKeepsMarkOfTheWeb` (Windows) | The `Zone.Identifier` stream is still on the file after `rdl move` | Windows keeps warning before a moved download is opened |
| `TestSuggestFolder` (`internal/adapters/mcp`) | `suggest_folder` is listed read-only, returns the learned folder first with its reason, ≤ 5; an agent's `add` with `to` is not learned; `add` without `to` uses the default folder; bad links error | The MCP tool works and agents can't steer learning |
| `TestProtocolBasics` (changed) | The tool list includes `suggest_folder` | Tool list matches the docs |

## Try it
```sh
rdl folders parent add Projects
rdl add https://www.nexusmods.com/cyberpunk2077/mods/107 --to "Games/Cyberpunk 2077/Mods"
rdl suggest https://www.nexusmods.com/cyberpunk2077/mods/3858     # that folder first, with its reason
rdl get <url>                                                     # picker: Enter takes the first
rdl move <id> Projects/Lint-RDL                                   # fix a mistake; rdl learns it
rdl why <id>
go test ./internal/places ./internal/command ./internal/adapters/mcp
```

## Review
**Verdict: APPROVE WITH NOTES** (after the fixes below).

**Checked**
- Read the whole diff against #6 and HANDOFF step 2.
- Security: suggestions, parents, children and moves all go through
  `ResolveDir` / `CheckFinalPath`, so `..`, hidden, denied and symlinked-out
  folders are refused (also tried by hand: `move <id> ../`, `.hidden`, a link
  to `/etc`). Moves never overwrite. Only the owner marks parents, and users
  and agents move only their own jobs. Agents never teach the ranker, and MCP
  `add` can't set a reason. `places.json` is written atomically, `0600`.
- Ranking: decay and pruning maths, cap 5, nested parents (the longest
  wins), a choice exactly at the parent, children newest first, reason and
  label text, deleted folders.
- By hand in a scratch state with the test server: `suggest`, `add --to`,
  `suggest` again, `folders parent add`, the `rdl get` picker (Enter, then
  the parent's newest child), `move` (same folder, outside, hidden, symlink),
  `why`.
- `gofmt`; `go vet` for linux, windows and darwin; `go test -race ./...`;
  `places`, `command` and `engine` with `-count=2`. CI on Ubuntu and Windows
  (including staticcheck).

**Problems found and fixed** (commit "02 review: ...")
- Marking the default save folder as a parent collapsed every suggestion
  into one `dl ▸` entry. It is now refused (`TestParentOwnerOnly`).
- `places.json` was read whole at any size, and recorded paths were
  resolved (stat'ed, and on Windows a `\\server\share` path would reach the
  network) before being refused. Now a file over 4 MB is ignored, and only
  folders inside a save folder are resolved (`TestHostileFile`).
- A failed move always said "another drive, or in use?". It now tells
  cross-drive (EXDEV / `ERROR_NOT_SAME_DEVICE`) apart from a file that
  vanished, for example in a concurrent move (`TestMoveErrorMessages`,
  `TestConcurrentMoves`).
- Concurrent moves of one job could leave it pointing at a path where the
  file no longer was. On Windows two renames of one file can both succeed, so
  the new `TestConcurrentMoves` failed on the Windows runner. `Manager.Move`
  now runs moves one at a time.
- Added a Windows test that the Mark of the Web stays on a moved file
  (`TestMoveKeepsMarkOfTheWeb`).

**Open items (not blocking)**
- Two processes recording at once: the last write wins (already listed; the
  daemon fixes it).
- A choice is learned when the job is queued, even if the download then
  fails (for example a 404).
- `suggest_folder` shows an agent which sites the user downloaded from, but
  only for the link it asks about. It is read-only and shows only folders
  that `folders`/`ls` already show.
- A user's `rdl move` can replace a matching choice the owner made, because
  the store is shared. That is fine for now.
- Typed folders still go to `ResolveDir` directly, so a typed UNC path is
  looked up before it is refused. That code is older than this task.
