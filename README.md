# apple-music-bridge

Let [Bitfocus Companion](https://bitfocus.io/companion) control the Music app on a
Mac and see what it is playing. A small menu bar app runs on each Mac; Companion
connects to it over the network.

**Status: early.** Tested on one Mac, listening on that Mac only. The Companion
module does not exist yet. Not affiliated with or endorsed by Apple.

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

    listen = "127.0.0.1:8765"   # change to a network address to reach it from Companion
    allow = ["192.0.2.10"]      # Companion; this Mac is always allowed
    allow_control = true        # false: report state, refuse every command
    hosts = []                  # extra DNS names Companion may use for this Mac

Companion can reach the bridge by this Mac's IP address, `localhost`, or its own
`.local` name without any setting. To use any other DNS name, list it in `hosts`
(plain names only: no port, wildcard or IP address). The refusal message names the
Host header it saw, so a wrong name is easy to spot.

A running bridge picks up changes at once, except `listen`, which needs a restart.
A file it cannot read is ignored and the last good settings stay in force.

Commands print JSON: `status`, `doctor`, `allow <ip>`, `deny <ip>`.

## API

Every request needs the header `X-Music-Bridge: 1`.

| Route | Purpose |
|---|---|
| `POST /v1/command` | `{"id": "...", "name": "...", "args": {}}` with `Content-Type: application/json` |
| `GET /v1/events` | Server-sent events: `health`, `state`, `heartbeat` (every 2 s) |
| `GET /v1/playlists` | Playlists and their ids; cached, `?refresh=true` to re-read |
| `GET /v1/search?q=` | Up to 25 tracks and their ids |
| `GET /v1/info` | Version |

Command names: `open`, `play`, `pause`, `stop`, `toggle`, `next`, `previous`,
`volume` (`level` 0-100), `seek` (`seconds`), `play_playlist` (`id`),
`play_track` (`id`, and optionally `once`: true to play that song and then stop,
instead of carrying on through the library). `GET /v1/info` lists optional
abilities in `features`. Check there first: a bridge without `play_track_once`
ignores the option and plays on.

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
`allow` and this Mac itself, and refuses browser-style requests (any `Origin`, a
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

It cannot tell whether sound is actually audible.

## Test checklist

Run the app, then work through the menu bar icon (a pair of notes):

1. The top two lines show the connection state and the current track.
2. Untick **Allow remote control**. A command now answers `control_disabled`.
3. **Change Companion address…** opens a dialog in front. Cancel changes nothing;
   `0.0.0.0` is refused; a valid address appears in the menu.
4. **Check setup** reports each check. **Open log** and **Copy bridge address** work.
5. **Quit** removes the icon and stops the server.

For commands (these change what Music is playing):

    B=http://127.0.0.1:8765/v1; H='X-Music-Bridge: 1'; J='Content-Type: application/json'
    curl -sN -H "$H" $B/events
    curl -s -H "$H" -H "$J" -d '{"name":"play"}' $B/command
    curl -s -H "$H" -H "$J" -d '{"name":"pause"}' $B/command
    curl -s -H "$H" $B/playlists
    curl -s -H "$H" -H "$J" -d '{"name":"play_playlist","args":{"id":"<id>"}}' $B/command

## Not done yet

Companion module, install and start at login, signing and notarising, universal
(Intel) build, and testing of sleep, screen lock, Music closed, a denied
permission prompt and use from another machine.

## License

MIT.
