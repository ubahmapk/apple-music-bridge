# Developing

## Build

Needs macOS, Go and the Xcode command line tools (the menu bar library uses cgo).

    go test ./...
    ./scripts/bundle.sh
    open "dist/Apple Music Bridge.app"

`scripts/bundle.sh` builds for this Mac's architecture only and signs ad hoc, so
macOS may ask for permission to control Music again after each rebuild. The
version is `cmd/apple-music-bridge/VERSION` (a plain `major.minor.patch`), and
that is what the menu, `/v1/info` and the update check show. The script also
stamps the short commit into the build, for example `abc1234` or `abc1234.dirty`,
and the bridge writes it to its log at startup (`starting version=0.2.1
build=abc1234`). A plain `go build` has no commit and logs `build=unknown`.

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

Outbound internet calls happen only when the owner chooses **Check for
update…** (and then **Install update**), with the client name
`apple-music-bridge`:

- a request to
  `https://api.github.com/repos/ubahmapk/apple-music-bridge/releases/latest`;
- on **Install update**, two downloads from
  `https://github.com/ubahmapk/apple-music-bridge/releases/download/<tag>/`:
  the zip and its `.sig`. Nothing else is fetched. Every redirect hop must be
  https, and the zip is not used until its signature has been checked.

## Self-update

- **Trust.** `release-sign` signs `"apple-music-bridge release\n<version>\n<sha256 of the zip>\n"`
  with an ed25519 key. The public key is the `publicKeys` constant in
  `internal/update/trust.go` (a comma separated hex list, so a key can be
  replaced: ship a release that lists both). With no key the bridge refuses to
  install. The first release key was made on 2026-12-10. The app stays
  ad-hoc signed; the signature is what makes an update trusted.
- **The key never goes to GitHub.** It lives in 1Password, and the owner signs
  each release on their own Mac. Making it (once): run
  `go run ./cmd/release-sign keygen` in a terminal, create a 1Password item
  named "Apple Music Bridge release key" in the Private vault with the secret in
  a field `seed` and the public key in a field `public`, then clear the terminal.
  Put the public key in `publicKeys` in `internal/update/trust.go`, in the
  commit of the first release that should be installable. `scripts/sign.env`
  holds only a pointer to the field (change it if the vault or item differs).
  Losing the key means shipping one release by hand with a new key.
- **Signing a release.** After the Release workflow has made the draft, check
  out the tag and run `scripts/sign-release.sh v0.2.0`. It downloads the zip the
  workflow built, checks the checksum, builds `release-sign` from the tagged
  source, checks the key is the one built into that release, signs through
  `op run` (Touch ID), and uploads the `.sig` to the draft. Then read the draft
  and publish. Tags with a suffix such as `v0.3.0-rc.1` become pre-releases and
  are never signed, so nobody is offered them. Unverified: that `gh` can read
  and upload to a *draft* by tag; if it cannot, attach the `.sig` in the draft's
  edit page on github.com.
- **Install steps.** Download and check the signature, unpack safely (one
  top-level app, no links, size caps), check the bundle id and version and
  `codesign --verify`, then swap the app with `renamex_np(RENAME_SWAP)` so the
  path always holds a whole app. The old bridge starts `update-watchdog` from
  the old app's binary and quits. The watchdog opens the new app, waits up to 90
  seconds of awake time for it to report healthy (about 5 seconds after it
  listens), and otherwise swaps the old app back and restarts it. The result is
  in `update-result.json` next to the settings file and is shown once.
- **If something is left over.** A folder `.apple-music-bridge-update` next to
  the app with a `PENDING` file means an update did not finish. The menu shows
  **An update did not finish. Remove the kept version…**, which deletes the
  folder after a confirmation; until it is gone no new update starts. The old app is in `.apple-music-bridge-update/new/`; to go
  back by hand, quit the bridge and move that app over the installed one.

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
5. Sign it (see "Self-update", `scripts/sign-release.sh`), read the draft, then
   publish it. Without the `.sig` installed bridges are not offered the update.
   To try the build first, use **Run workflow** on a branch: it keeps the zip as
   a build artifact and releases nothing.

## Decisions and later work

- Releases are not signed with a Developer ID or notarised, so macOS warns on
  first open. The README says how to open the app anyway.
- Releases are for Apple silicon only; there is no Intel or universal build.
- Later phase: Companion asking a bridge to update remotely. Today the update is
  started from the menu on each Mac.
