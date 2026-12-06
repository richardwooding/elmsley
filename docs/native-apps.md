# Desktop apps

Elmsley can turn a stack into a desktop app for macOS, Windows or Linux: a
window onto the stack, with its seed data, that runs offline on one computer.
Use it to hand a finished tool to someone without a server, or to try a stack
out as an app.

## Exporting

In the editor (`elmsley serve`, then **Edit**), the inspector of any card has
a **Desktop app** section. Choose a platform and press **Export as app**;
the browser downloads:

| Platform | Download | Inside |
|---|---|---|
| macOS (Apple silicon and Intel) | `<Name>-macOS.zip` | `<Name>.app` |
| Windows x64 or Arm | `<Name>-Windows-<arch>.zip` | `<Name>.exe` |
| Linux x64 or Arm | `<slug>-linux-<arch>.tar.gz` | `<slug>`, executable |

From the command line, the same:

```sh
elmsley export --platform darwin-universal examples/calculator     # writes Calculator-macOS.zip
elmsley export --platform windows-amd64 -o calc.zip examples/calculator
```

`--platform` defaults to this computer's. Platforms are `darwin-universal`,
`windows-amd64`, `windows-arm64`, `linux-amd64` and `linux-arm64`. A stack
with errors is refused, as `serve` refuses it.

## What the app does

- It shows the stack as the browser does, in a native window titled with
  the stack's name. Its server runs inside the app, on 127.0.0.1 only.
- Records start from the stack's `seed/` files, and every save is kept in
  `data.db` (SQLite; see [Where records live](data.md)) in the app's folder: `~/Library/Application Support/Elmsley
  Apps/<slug>/` on macOS, `%AppData%\Elmsley Apps\<slug>\` on Windows,
  `~/.config/Elmsley Apps/<slug>/` on Linux. A newer export of the same stack
  keeps them; new fields start empty. (Apps from v0.12 and v0.13 kept a
  `records.json`; a newer app brings its records over once.)
- There is no editing, AI, MCP or live data. Email is written to
  `email.log` in the same folder instead of being sent.
- `the user` is the computer's user name, with the role `admin`.

Only the files the stack format owns go into the app (`stack.yaml`,
`stack.pat`, `cards/`, `backgrounds/`, `seed/`, `emails/` and served files
in `assets/`). A workspace's `elmsley.yaml`, with its secrets, never does.

## Opening it

The apps are not signed by Apple or Microsoft yet:

- **macOS:** the first time, right-click the app and choose **Open**, or run
  `xattr -dr com.apple.quarantine <Name>.app`.
- **Windows:** if SmartScreen warns, choose **More info**, then **Run
  anyway**. The app uses WebView2, part of Windows 10 and 11.
- **Linux:** the app needs GTK 4 and WebKitGTK 6.0, for example
  `sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` on Debian or Ubuntu.

## How it works

An app is a prebuilt **player** (`cmd/elmsley-player`, built with
[Wails](https://wails.io) v3) with the stack joined to it. On Windows and
Linux the stack's zip follows the executable, with its length and a marker;
on macOS it is `Contents/Resources/stack.zip` inside the bundle, so the
executable's signature is untouched. The player unpacks the stack into its
folder (once per version), loads it, and points its window at its own
server (`internal/bundle`, `internal/player`).

Each release carries the players (`elmsley-player_<version>_<platform>.zip`,
with `elmsley-player_<version>_checksums.txt`). Exporting downloads the one
it needs from the release matching `elmsley version` (the latest release for
a development build), checks it against the checksums and caches it.

## Building players locally

```sh
cmd/elmsley-player/build.sh darwin-universal   # on macOS, with Xcode's command line tools
cmd/elmsley-player/build.sh linux-amd64        # on Linux, with gcc, libgtk-4-dev, libwebkitgtk-6.0-dev
cmd/elmsley-player/build.sh windows-amd64      # anywhere: pure Go
elmsley export --players dist/players examples/calculator
elmsley serve --players dist/players examples/calculator   # or set ELMSLEY_PLAYERS
```

The player is behind the `player` build tag (`go build -tags
player,production ./cmd/elmsley-player`), so `go build ./...` and the tests
don't need Wails's native toolchain.
