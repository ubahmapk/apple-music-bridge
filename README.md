# apple-music-bridge

Let [Bitfocus Companion](https://bitfocus.io/companion) control the Music app on a
Mac and see what it is playing. A small menu bar app runs on each Mac; Companion
connects to it over the network.

**Status: early.** Tested on two Macs, one running the bridge and one running Companion. The Companion module is
[companion-module-apple-music](https://github.com/ubahmapk/companion-module-apple-music).
Not affiliated with or endorsed by Apple.

## Build

Needs macOS, Go and the Xcode command line tools (the menu bar library uses cgo).

    go test ./...
    ./scripts/bundle.sh
    open "dist/Apple Music Bridge.app"

The first run asks for permission to control Music. The app is ad-hoc signed, so
macOS may ask again after a rebuild.

Without the menu bar icon, in a terminal:

    go run ./cmd/apple-music-bridge serve --no-tray

Nothing is installed and nothing starts at login yet.

## Settings

`~/Library/Application Support/apple-music-bridge/config.toml`, created when first
changed. The log is `~/Library/Logs/apple-music-bridge/bridge.log`.

    listen = "127.0.0.1:8765"   # one IP address of this Mac; see "Listening on the network"
    allow = ["192.0.2.10"]      # Companion; this Mac itself is always allowed
    allow_control = true        # false: report state, refuse every command
    hosts = []                  # extra DNS names Companion may use for this Mac

Companion can reach the bridge by this Mac's IP address, `localhost`, or its own
`.local` name without any setting. To use any other DNS name, list it in `hosts`
(plain names only: no port, wildcard or IP address). The refusal message names the
Host header it saw, so a wrong name is easy to spot.

A running bridge picks up every change at once, `listen` included. A file it
cannot read is ignored and the last good settings stay in force.

Commands print JSON: `status`, `doctor`, `allow <ip>`, `deny <ip>`,
`listen <ip> | --this-mac-only` (see below).

## Listening on the network

By default the bridge listens on this Mac only (`127.0.0.1`), so no other computer
can reach it. For a Companion on another machine, choose the one address of this
Mac it should listen on:

- Menu bar icon, **Network address…**: pick **This Mac only** or one of this Mac's
  IPv4 addresses. A network address asks for confirmation first. The setting is
  saved only after the bridge is really listening there.
- Or in a terminal: `apple-music-bridge listen 192.0.2.5 --yes`, and
  `apple-music-bridge listen --this-mac-only` to go back. The output says whether
  the running bridge now answers there (`"bound": "true"`).

Then list the Companion machine's address under `allow` (**Change Companion
address…**, or `apple-music-bridge allow <ip>`). Until you do, nobody but this Mac
can send commands. In Companion, use this Mac's address and the port.

Only one specific address is accepted: `0.0.0.0`, `::`, host names and broadcast
or multicast addresses are refused. The bridge answers on that address only, so
once it is a network address, `127.0.0.1` no longer works: a Companion running on
this same Mac must use the network address too (it is accepted as this Mac). Moving the bridge drops open connections, and
Companion reconnects to the new address. A program on this Mac that connects to
this Mac's own network address is treated as this Mac, not as a stranger.

Reserve the address for this Mac in your router, or give it a fixed one. If the
saved address is not available when the bridge starts (for example after a change
of address), the bridge listens on this Mac only, shows a problem in the menu, and
tries the saved address again every 10 seconds. It never listens on all addresses.

## API

Every request needs the header `X-Music-Bridge: 1`.

| Route | Purpose |
|---|---|
| `POST /v1/command` | `{"id": "...", "name": "...", "args": {}}` with `Content-Type: application/json` |
| `GET /v1/events` | Server-sent events: `health`, `state`, `heartbeat` (every 2 s) |
| `GET /v1/playlists` | Playlists and their ids; cached, `?refresh=true` to re-read |
| `GET /v1/search?q=` | Up to 25 tracks and their ids |
| `GET /v1/info` | Version |

Command names: `open`, `play`, `pause`, `clear` (stops and unloads the track), `toggle`, `next`, `previous`,
`volume` (`level` 0-100), `mute` and `unmute` (volume 0, and back to the earlier level; `state` carries `muted`, true when the volume is 0), `seek` (`seconds`), `play_playlist` (`id`),
`play_track` (`id`, and optionally `once`: true to play that song and then stop,
instead of carrying on through the library). `GET /v1/info` lists optional
abilities in `features`. Check there first: a bridge without `play_track_once`
ignores the option and plays on, and a bridge without `clear` or `mute` refuses those commands.

A command answers `ok` only after the bridge has re-read Music and seen the
result. Otherwise `error_code` says why: `not_confirmed`, `not_found`,
`not_running`, `permission_denied`, `timeout`, `busy`, `canceled`,
`control_disabled`, `bad_args`, `bad_command`, `script_error`.

A newer event stream from the same address replaces the older one. A new stream
gets the position as of now; after that, position is re-sent only when it differs
by more than a second from normal playback, so clients count time themselves.

One example of each message, with invented data, is in [`api/examples`](api/examples).
A test keeps them matching the bridge; after changing the wire format run
`go test ./internal/server -run ExampleMessages -update`.

## Security

There are no passwords or tokens. The bridge accepts only the addresses in
`allow` and this Mac itself (loopback and its own addresses), and refuses
browser-style requests (any `Origin`, a
missing header, or an unfamiliar `Host`).

That means:

- A device that takes over Companion's address, or any program on an allowed
  machine, can control Music.
- **Anyone who can use Companion's own web interface can control every Mac it can
  reach. Set Companion's admin password.**
- Traffic is not encrypted. Use it on a network you trust.

## How it works

    Companion --HTTP + SSE--> bridge --osascript--> Music

One fixed script is built into the program; values reach it only as arguments.
One script runs at a time, commands go ahead of reads, and a hung script is
killed. The bridge asks Music for its state every 2 s while playing and 5 s
otherwise; that stays on the Mac. Only changes and heartbeats cross the network.

The one thing the bridge sends to the internet is **Check for update…**, and
only when you choose it: one request to GitHub's releases page for this project,
with the client name `apple-music-bridge` and nothing about this Mac. It tells
you what it found and can open the release page. It never downloads or installs
anything.

It cannot tell whether sound is actually audible.

## Test checklist

Run the app, then work through the menu bar icon (a pair of notes):

1. The top two lines show the connection state and the current track.
2. Untick **Allow remote control**. A command now answers `control_disabled`.
3. **Change Companion address…** opens a dialog in front. Cancel changes nothing;
   `0.0.0.0` is refused; a valid address appears in the menu.
4. **Check setup** reports each check. **Open log** and **Copy bridge address** work.
   The greyed line above Quit reads **Version** and the build (`0.2.0+abc1234` from
   `scripts/bundle.sh`, plain `0.2.0` from a `go build`); `apple-music-bridge --version` and `GET /v1/info` give the same.
   **Check for update…** answers with a dialog: no release yet, up to date, or a
   newer version with an **Open release page** button.
5. **Network address…** lists **This Mac only** and this Mac's addresses. Cancel
   changes nothing. Choosing a network address asks first (Cancel is the default),
   then the line "Listening on" shows it. Choosing **This Mac only** goes back.
6. **Start at login** ticks and unticks. Ticked, it writes
   `~/Library/LaunchAgents/io.github.ubahmapk.apple-music-bridge.plist`, which opens
   the app at the next login; unticked, it removes that file. It is greyed out when
   the program is not run from the `.app`. If the app is moved, the next start
   rewrites the file to point at the new place.
7. **Quit** removes the icon and stops the server.

For commands (these change what Music is playing):

    B=http://127.0.0.1:8765/v1; H='X-Music-Bridge: 1'; J='Content-Type: application/json'
    curl -sN -H "$H" $B/events
    curl -s -H "$H" -H "$J" -d '{"name":"play"}' $B/command
    curl -s -H "$H" -H "$J" -d '{"name":"pause"}' $B/command
    curl -s -H "$H" $B/playlists
    curl -s -H "$H" -H "$J" -d '{"name":"play_playlist","args":{"id":"<id>"}}' $B/command

## Not done yet

Install and start at login, signing and notarising, universal (Intel) build, and
testing of sleep, screen lock, Music closed and a denied permission prompt.

## Changelog

Notable changes are listed in [CHANGELOG.md](CHANGELOG.md), which follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Add a line under
**Unreleased** with each change a user would notice.

## License

MIT.
