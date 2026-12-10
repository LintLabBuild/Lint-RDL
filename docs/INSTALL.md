# Install

## Download

Get the newest build from the repository's **Releases** page
(GitHub → Releases, on the right of the repository page):

| Your computer | File |
|---|---|
| Windows (most PCs) | `rdl-<version>-windows-amd64.zip` |
| Windows on ARM | `rdl-<version>-windows-arm64.zip` |
| Linux | `rdl-<version>-linux-amd64.tar.gz` (or `arm64`) |
| Mac (Apple chip / Intel) | `rdl-<version>-darwin-arm64.tar.gz` / `darwin-amd64` |
| Browser extension | `rdl-<version>-extension-chrome.zip` / `-firefox.zip` |

Unzip it, put `rdl` (`rdl.exe`) in a folder that stays, and run
`rdl setup`. The binaries are not code-signed yet, so Windows SmartScreen
may warn ("More info" → "Run anyway") and macOS needs right-click → Open the
first time. `SHA256SUMS.txt` lists each file's checksum.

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
- **Windows:** creates a Task Scheduler entry named `rdl` that runs
  `"<path to rdl.exe>" serve` at logon
  (`schtasks /Create /SC ONLOGON /TN rdl /TR "\"<exe>\" serve" /F`;
  removed with `schtasks /Delete /TN rdl /F`). For now it runs in a console
  window you can minimise; a windowless start comes with the desktop app.
- **macOS:** not automated yet; start `rdl serve` from a launchd agent.

`rdl serve status` shows whether it runs; `rdl serve --stop` stops it.
Unfinished downloads resume whenever it starts again.

## Uninstall

Run `rdl serve --uninstall` first if you installed the service. Then delete
`rdl.exe`, the config folder (`rdl config path`), the state folder
(`%LOCALAPPDATA%\rdl` or `~/.local/state/rdl`), and any `.rdl` folders left inside
your save folders (these hold unfinished downloads).
