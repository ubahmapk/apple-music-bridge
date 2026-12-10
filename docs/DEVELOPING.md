# Developing

## Build

Needs macOS, Go and the Xcode command line tools (the menu bar library uses cgo).

    go test ./...
    ./scripts/bundle.sh
    open "dist/Apple Music Bridge.app"

`scripts/bundle.sh` builds for this Mac's architecture only and signs ad hoc, so
macOS may ask for permission to control Music again after each rebuild. The
version is `cmd/apple-music-bridge/VERSION` (a semantic version); the script adds
the short commit as build metadata, for example `0.2.0+abc1234`. A plain
`go build` shows `0.2.0`.

Without the menu bar icon, in a terminal:

    go run ./cmd/apple-music-bridge serve --no-tray

The program's commands, run from inside the app
(`Apple Music Bridge.app/Contents/MacOS/apple-music-bridge`) or from `go run`:
`serve`, `status`, `doctor`, `allow <ip>`, `deny <ip>`,
`listen <ip> | --this-mac-only`, and `--version`. They print JSON. For
`listen 192.0.2.5 --yes` the output says whether the running bridge now answers
there (`"bound": "true"`).

## How it works

    Companion --HTTP + SSE--> bridge --osascript--> Music

One fixed script is built into the program; values reach it only as arguments.
One script runs at a time, commands go ahead of reads, and a hung script is
killed. The bridge asks Music for its state every 2 s while playing and 5 s
otherwise; that stays on the Mac. Only changes and heartbeats cross the network.
Every command re-reads Music before it answers, so `ok` means the change was
seen. It cannot tell whether sound is actually audible.

The bridge listens on one address only. It never listens on all addresses. The
address is saved only after the bridge is really listening there. Moving it
drops open connections, and Companion reconnects.

The one outbound internet call is **Check for update…**: a request to
`https://api.github.com/repos/ubahmapk/apple-music-bridge/releases/latest`,
only when chosen, with the client name `apple-music-bridge`. It only reads the
answer and can open the project's releases page.

## Menu test checklist

Run the app, then work through the menu bar icon:

1. The top two lines show the connection state and the current track.
2. Untick **Allow remote control**. A command now answers `control_disabled`.
3. **Change Companion address…** opens a dialog in front. Cancel changes nothing;
   `0.0.0.0` is refused; a valid address appears in the menu.
4. **Check setup** reports each check. **Open log** and **Copy bridge address** work.
   The greyed line above Quit reads **Version** and the build; `--version` and
   `GET /v1/info` give the same. **Check for update…** answers with a dialog: no
   release yet, up to date, or a newer version with an **Open release page** button.
5. **Network address…** lists **This Mac only** and this Mac's addresses. Cancel
   changes nothing. Choosing a network address asks first (Cancel is the default),
   then the line "Listening on" shows it. Choosing **This Mac only** goes back.
6. **Start at login** ticks and unticks. Ticked, it writes
   `~/Library/LaunchAgents/io.github.ubahmapk.apple-music-bridge.plist`; unticked,
   it removes that file. It is greyed out when the program is not run from the
   `.app`. If the app is moved, the next start rewrites the file.
7. **Quit** removes the icon and stops the server.

## Releasing

1. In `CHANGELOG.md`, rename **Unreleased** to the version and date, start a new
   empty **Unreleased**, and add the link references.
2. Set `cmd/apple-music-bridge/VERSION` to the same version.
3. Merge that change to `main`, wait for CI to pass, then push a tag that matches
   the version, for example `git tag -s v0.2.0 && git push origin v0.2.0`.
4. The **Release** workflow (`.github/workflows/release.yml`) checks that the tag
   matches `VERSION`, runs the tests, builds the app on an Apple silicon runner,
   and makes a **draft** GitHub release with `Apple-Music-Bridge-<version>-arm64.zip`,
   its `.sha256`, and the changelog section as the notes. It stops if the
   changelog has no section for the version.
5. Read the draft, then publish it. To try the build first, use **Run workflow**
   on a branch: it keeps the zip as a build artifact and releases nothing.

## Decisions and later work

- Releases are not signed with a Developer ID or notarised, so macOS warns on
  first open. The README says how to open the app anyway.
- Releases are for Apple silicon only; there is no Intel or universal build.
- Later phase: downloading and installing updates from the app. Today
  **Check for update…** only tells and links.
