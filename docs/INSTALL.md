# Install

## Download

Get the newest build from the repository's **Releases** page
(GitHub → Releases, on the right of the repository page):

| Your computer | File |
|---|---|
| Windows (most PCs) | `rdl-setup-<version>-windows-amd64.exe` (installer) or `rdl-<version>-windows-amd64.exe` (program only) |
| Windows on ARM | the same with `windows-arm64` |
| Linux | `rdl-<version>-linux-amd64.tar.gz` (or `arm64`) |
| Mac (Apple chip / Intel) | `rdl-<version>-darwin-arm64.tar.gz` / `darwin-amd64` |
| Browser extension | `rdl-<version>-extension-chrome.zip` / `-firefox.zip` |

**"This app can't run on your PC"?** You picked the wrong chip: `windows-arm64` only runs on ARM PCs (Copilot+, Snapdragon). Almost every PC needs `windows-amd64`.

**Windows:** double-click `rdl-setup-<version>-windows-amd64.exe`. A setup
wizard opens (logo, welcome page, then you choose the install folder, the
download folder and a few options such as Start menu, PATH and start at
login). Or run the program-only file with `install`, e.g.
`.\rdl-<version>-windows-amd64.exe install` in PowerShell. That copies rdl to
`%LOCALAPPDATA%\Programs\rdl`, adds it to PATH and the Start menu (the entry opens the desktop window when it
was part of the download), and starts
it at login with an icon in the system tray (left-click opens the web page,
right-click shows the menu). No administrator rights. Undo it with
`rdl uninstall` or Settings, Apps. The command line takes the same choices:
`rdl install --dir <folder> --root <download folder> --no-path --no-startmenu --no-autostart`. `rdl install` also turns on the web page
(this PC only) and creates a save folder (`~\Downloads`) if none is set.

**Linux / macOS:** unpack it, put `rdl` in a folder that stays, and run
`rdl setup`. The binaries are not code-signed yet, so Windows SmartScreen
may warn ("More info" → "Run anyway") and macOS needs right-click → Open the
first time. `SHA256SUMS.txt` lists each file's checksum; `SHA256SUMS.txt.sig` signs it (see [RELEASING.md](RELEASING.md#signed-checksums)).

Found a bug? Open an issue with the "Report a bug" form and include
`rdl version`.

### Making a release (maintainers)

Push a version tag; the `release` workflow tests, builds every file above
and publishes the release:

```sh
git tag v0.1.0 && git push origin v0.1.0
```

Or on GitHub: Releases → "Draft a new release" → type a new tag such as
`v0.1.0` → Publish. Versions `v0.x` are marked as pre-releases.
The files are attached by the workflow a few minutes later; don't upload
anything by hand.

If the workflow failed, fix the cause on `main`, then rebuild the files of
the existing release: Actions → release → **Run workflow** → enter the tag
(e.g. `v0.1.1`). No new version needed.

## Build

```sh
git clone <repo> && cd <repo>
go build -trimpath -o rdl ./cmd/rdl                     # Linux / macOS
GOOS=windows GOARCH=amd64 go build -trimpath -o rdl.exe ./cmd/rdl
```

Signed release binaries come in phase 6; until then the release files are unsigned.

## Set up

```sh
rdl setup                 # uses ~/Downloads, or: rdl setup D:\Downloads
rdl roots add "D:\files\A_Project_folder"
rdl deny add "D:\files\A_Project_folder\secrets"
```

## Autostart

`rdl serve --install` starts the background service (`rdl serve`) when you
log in. `rdl serve --uninstall` undoes it. Both use the absolute path of the
`rdl` you run, so install the binary where it will stay first.

- **Linux:** writes the systemd *user* unit `~/.config/systemd/user/rdl.service`
  (`ExecStart=<path to rdl> serve`, `Restart=on-failure`; `RDL_CONFIG`,
  `RDL_CONFIG_DIR` and `RDL_STATE_DIR` are kept if set), then runs
  `systemctl --user daemon-reload` and `systemctl --user enable --now rdl`.
  Logs: `journalctl --user -u rdl`, or `rdl-service.log` in the state folder.
  To keep it running while you're logged out (a home server), also run
  `loginctl enable-linger $USER`. Without systemd, rdl writes the unit file,
  tells you where, and you start `rdl serve` with your own init system.
- **Windows:** `rdl install` (above) is the easy way and replaces this: the
  tray app starts at login and keeps the service running without a console
  window. `rdl serve --install` still works for a headless setup; it creates a Task Scheduler entry named `rdl` that runs
  `"<path to rdl.exe>" serve` at logon
  (`schtasks /Create /SC ONLOGON /TN rdl /TR "\"<exe>\" serve" /F`;
  removed with `schtasks /Delete /TN rdl /F`). For now it runs in a console
  window you can minimise; a windowless start comes with the desktop app.
- **macOS:** writes the launchd user agent `~/Library/LaunchAgents/com.lintlab.rdl.plist`
  (`RunAtLoad`, restarts if it crashes; output goes to `rdl-service.log` in the
  state folder) and loads it with `launchctl bootstrap gui/<your uid>`.
  `--uninstall` unloads and deletes it.

You can also turn this on or off from the web UI: Setup, Start at login (at the PC).

`rdl serve status` shows whether it runs; `rdl serve --stop` stops it.
Unfinished downloads resume whenever it starts again.

## Uninstall

Run `rdl serve --uninstall` first if you installed the service. Then delete
`rdl.exe`, the config folder (`rdl config path`), the state folder
(`%LOCALAPPDATA%\rdl` or `~/.local/state/rdl`), and any `.rdl` folders left inside
your save folders (these hold unfinished downloads).
