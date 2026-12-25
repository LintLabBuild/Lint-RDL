# Browser extension

Keep using your browser: click a download link as usual and rdl takes it
over. The browser's own download is cancelled, a small rdl window shows what
the link is (type, size, resumable, checksum, files inside) and suggests the
folder, and rdl downloads it in the background: it resumes after drops and
restarts and checks the SHA-256 when the server publishes one (Hugging Face
does). On GitHub, a **Download with rdl** button next to **Code** clones the
repository with your Git.

Works in Chrome, Edge, Brave and Chromium (one Manifest V3 build) and in
Firefox (its own build of the same source).

![The rdl window for a captured download](tasks/05-browser-extension/screenshots/popup-light.png)

## Install

You need rdl itself first ([INSTALL.md](INSTALL.md)), with at least one save
folder (`rdl setup`). Starting the service at login is recommended
(`rdl serve --install`); if it isn't running, the extension starts it.

### 1. Register rdl with your browsers

```sh
rdl browser install
```

This writes the native messaging manifest `com.lintlab.rdl.json` (the
browser's way to start a local program; no network port is opened):

| OS | Where |
|---|---|
| Linux | `~/.config/google-chrome/NativeMessagingHosts/` always; `~/.config/chromium/…`, `~/.config/BraveSoftware/Brave-Browser/…`, `~/.config/microsoft-edge/…` and `~/.mozilla/native-messaging-hosts/` when that browser's folder exists |
| macOS | `~/Library/Application Support/Google/Chrome/NativeMessagingHosts/` and the Chromium, Brave, Edge and Mozilla equivalents |
| Windows | `%APPDATA%\rdl\browser\com.lintlab.rdl.json` (and `.firefox.json`), registered under `HKCU\Software\Google\Chrome\NativeMessagingHosts\com.lintlab.rdl` and the Chromium, Microsoft\Edge, BraveSoftware\Brave-Browser and Mozilla equivalents (`reg.exe`, current user only) |

The manifest points at the rdl you ran it with (absolute path), so run it
again after moving rdl. `rdl browser status` shows each browser;
`rdl browser uninstall` removes everything. A custom profile folder:
`rdl browser install --dir <profile>/NativeMessagingHosts`.

Only the rdl extension may talk to rdl: Chrome-type manifests list its ID,
`hifjggkfgfbbhjdkmpljflgoapmllbfn`, the Firefox one `rdl@lintlab`. A copy
with another ID (for example a store copy) is added with
`rdl browser install --extension-id <id>`.

### 2. Get the extension

**Chrome, Edge, Brave, Chromium:** nothing to download. rdl carries the
extension and keeps it in one folder, which `rdl browser install` prints
(`%LOCALAPPDATA%\rdl\extension` on Windows, `~/.local/state/rdl/extension` on
Linux, `~/Library/Application Support/rdl/state/extension` on macOS).

**Firefox:** download `rdl-<version>-extension-firefox.zip` from the
[Releases page](https://github.com/LintLabBuild/Lint-RDL/releases) and unzip
it, or build it from the source with `go run ./extension/build` (it writes
`extension/dist/firefox`).

### 3. Load it

**Chrome / Brave / Chromium:** open `chrome://extensions` (Brave:
`brave://extensions`), turn on **Developer mode** (top right), click **Load
unpacked** and pick rdl's extension folder. The ID shown must be
`hifjggkfgfbbhjdkmpljflgoapmllbfn` (the manifest carries a fixed public key,
so every unpacked copy gets this ID).

**Edge:** open `edge://extensions`, turn on **Developer mode** (left), click
**Load unpacked**, pick rdl's extension folder.

**Updates.** A Chrome, Edge or Brave extension loaded from rdl's folder
follows rdl by itself: after `rdl update` it sees the new files (when the
browser wakes it, at latest after 15 minutes) and reloads, unless one of its
windows or tabs is open. GitHub tabs that were already open need a page
refresh. A copy loaded from another folder cannot do this; its popup says
which folder to load instead.

**Firefox (128 or newer):** open `about:debugging#/runtime/this-firefox`,
click **Load Temporary Add-on…** and pick the unzipped `manifest.json`.
A temporary add-on is removed when Firefox closes; a permanent install needs
a Mozilla-signed copy (see "Store publishing" below). In Firefox, allow the
github.com access in the add-on's **Permissions** tab for the GitHub button.

Then restart the browser if it was open when you ran `rdl browser install`,
and open the extension's settings: **rdl connection** should say
"Connected".

## How capture works

1. You click a download. The browser starts its download and the extension
   sees it (`downloads.onCreated`).
2. Unless a setting says otherwise (below), the extension cancels and erases
   the browser's download and opens the rdl window with the link, the page it
   came from, the browser's name for the file, its type and size.
3. rdl probes the link (it follows the redirects itself, each one checked by
   its URL policy) and the window shows what it is, then up to 5 folders with
   their reasons. A folder with `▸` opens its subfolders, newest first, with
   **New folder**; **Other…** browses the save folders, and **+ New folder**
   creates one inside a save folder and picks it.
4. **Download with rdl** queues it in that folder (and rdl learns from your
   choice). **Let the browser download it** starts the browser's download
   again, once; it isn't captured a second time.

rdl gets the link you clicked, not the browser's final (redirected) link:
signed CDN links expire, and Hugging Face sends the file's SHA-256 on the
redirect (`X-Linked-ETag`), so rdl verifies the file and can re-request the
link when the signed one expires.

**Right-click** a link, image, video or audio → **Download with rdl** opens
the same window (direct `http(s)` links only; streaming sites are refused by
rdl).

**GitHub "Download raw file":** that button saves through a link made inside
the page, which rdl can't fetch, so the extension takes the click and opens
the rdl window with the file's own link. For a private repository choose
**Let the browser download it** there (rdl has no GitHub login). Turning
capture off or excluding github.com leaves the button alone.

**GitHub:** on a repository's main page or a folder view (`/tree/<branch>`)
a **Download with rdl** button appears next to **Code**. It opens the rdl
window for the repository (kind `git`: description, whether Git is
installed), then the folder picker; rdl clones it with your Git (latest
commit; `git_full_history: true` for all of it). If GitHub changes its page
so the Code button can't be found, no button is added; the page is never
changed otherwise.

**The toolbar button** shows how many rdl downloads from this browser are
active, and its popup lists them with **Pause**, **Resume**, **Retry** and
**Cancel**.

## Settings

Open them from the gear in the toolbar popup or the extension's
**Options**.

| Setting | Default | What it does |
|---|---|---|
| Hand browser downloads to rdl | on | Off: the browser keeps every download; the context menu and GitHub button still work |
| Only files of at least N MB | 1 MB | Smaller files stay in the browser. When the browser doesn't know the size, rdl gets it |
| Hold Alt while clicking to let the browser download it | off | Turning it on asks for access to all sites (a tiny script only notes that Alt was held on a link); turning it off gives the access back |
| Sites rdl leaves alone | none | One per line; the site and its subdomains, matched against the link, the redirected link and the page |

## Troubleshooting

| You see | Do this |
|---|---|
| "rdl isn't connected to this browser yet" | Run `rdl browser install`, then restart the browser. `rdl browser status` shows what is registered |
| "rdl doesn't accept this copy of the extension" | The extension's ID isn't in the manifest: check it is `hifjggkfgfbbhjdkmpljflgoapmllbfn`, or run `rdl browser install --extension-id <id>` |
| "rdl isn't running: run `rdl serve --install`" | The extension tried to start the service and it didn't come up. Run `rdl serve` in a terminal to see why (often: no save folder; run `rdl setup`) |
| The manifest "points to another rdl" | You moved or reinstalled rdl: run `rdl browser install` again |
| A download still goes to the browser | It's below the size limit, the site is excluded, Alt was held, it was a `blob:`/`data:` download made by the page, or it finished before the extension could cancel it |
| A download from a form (a "Download" button that submits a form) fails in rdl | The browser doesn't say a download was a POST, so rdl repeats it as a plain GET. Exclude the site in the settings (Alt only works on links) |
| A link needs your login | Cookie forwarding isn't built yet: use **Let the browser download it** |

The host logs one line per request (command and result, never the link's
secrets) to `native-host.log` in rdl's state folder.

## Permissions, and why

| Permission | Why |
|---|---|
| `downloads` | See new downloads, cancel and erase the browser's copy, and restart it when you choose the browser |
| `nativeMessaging` | Talk to rdl on this PC (`com.lintlab.rdl`); the only way the extension reaches rdl |
| `contextMenus` | The **Download with rdl** right-click item |
| `storage` | Your settings (on this browser only) |
| `https://github.com/*` | The GitHub button (a content script on github.com only) |
| optional: all sites + `scripting` | Only if you turn on the Alt key setting |

The extension never reads cookies or page contents, has no remote code
(strict CSP: `script-src 'self'`, no inline scripts or styles), and puts
text from rdl and from links into pages as text only. It checks every
message from a content script (only a GitHub repository or raw file link, from
github.com). rdl treats it as a normal user (`browser:<name>`, role
**user**): it sees and controls only its own downloads, can't change
settings, mark parent folders, power off the PC or stop the service, and
the host only forwards an allowlist of commands (probe, suggest, children,
folders, ls, add, list, status, pause, resume, cancel, retry, why, mkdir, remove, move, reveal).
See [THREATS.md](THREATS.md).

## Store publishing (not done)

Publishing would need: a Chrome Web Store developer account and listing
(screenshots, privacy policy, a justification for `nativeMessaging` and
`downloads`), an Edge Add-ons listing, and Mozilla signing on AMO (listed, or
unlisted self-distribution) so Firefox keeps it after a restart. The store
IDs then go into rdl's manifests (`ChromeExtensionID` in
`internal/nativehost`, or `--extension-id`). The zips from
`go run ./extension/build` are what would be uploaded.
