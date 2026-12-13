# Bridge API (version 1)

This is the interface the Companion module uses. Every request needs the header
`X-Music-Bridge: 1`. Requests are accepted only from this Mac and the addresses
in `allow`; any `Origin` header, a missing header or an unfamiliar `Host` is
refused.

| Route | Purpose |
|---|---|
| `POST /v1/command` | `{"id": "...", "name": "...", "args": {}}` with `Content-Type: application/json` |
| `GET /v1/events` | Server-sent events: `health`, `state`, `update`, `heartbeat` (every 2 s) |
| `GET /v1/playlists` | Playlists and their ids; cached, `?refresh=true` to re-read |
| `GET /v1/search?q=` | Up to 25 tracks and their ids |
| `GET /v1/info` | `{"api": 1, "version": "...", "features": [...], "ok": true}` |

## Commands

`open`, `play`, `pause`, `toggle`, `next`, `previous`, `clear` (stops and unloads
the track), `volume` (`level` 0-100), `mute` and `unmute`, `seek` (`seconds`),
`shuffle` (`on`: true or false), `shuffle_mode` (`mode`: songs, albums or
groupings), `repeat` (`mode`: off, one or all), `play_playlist` (`id`), `play_track` (`id`, and optionally `once`: true to play
that song and then stop, instead of carrying on through the library), `update`
(no arguments; see "Updating from Companion").

`next` moves to the next song and plays it, also when Music was paused. Its `ok`
means a different song is loaded and playing. If no song is loaded after the
skip, for example at the end of a list, nothing is started and the answer is
`not_confirmed`.

`previous` plays the song before from its beginning, however far into the
current song it was, and also when Music was paused. Its `ok` means a different
song is loaded and playing. On the first song there is none before: that song is
rewound and the answer is `not_confirmed`.

With no song loaded, for example after `clear`, neither command is sent to
Music; the answer is `not_confirmed` and nothing is loaded or started.

Shuffle and repeat are settings of all of Music, not of one playlist. The state
has `shuffle` (true or false), `shuffle_mode` and `repeat`, and leaves them out
if Music would not say.

Mute sets the volume to 0 and remembers the earlier level, because Music's own
mute property does not work. Unmute restores that level, or 30 if none is
remembered (for example after the bridge restarted while muted). The state's
`muted` is true when the volume is 0.

## Features

`GET /v1/info` lists optional abilities in `features`: `play_track_once`,
`clear`, `mute`, `shuffle`, `repeat` and `remote_update`. Check there first. A bridge without `play_track_once`
ignores the option and plays on; a bridge without `clear` `mute`, `shuffle`,
`repeat` or `remote_update` refuses those commands.

## Results and errors

A command answers `ok` only after the bridge has re-read Music and seen the
result. Otherwise `error_code` says why: `not_confirmed`, `not_found`,
`not_running`, `permission_denied`, `timeout`, `busy`, `canceled`,
`control_disabled`, `bad_args`, `bad_command`, `script_error`.

## Updating from Companion

`update` installs the project's newest release, if it is newer and signed. The
caller cannot choose a version or a file. It works only when **Allow Companion
to install updates** is ticked in the menu on that Mac (off by default, and not
changeable over the network) and remote control is on. Here `ok` means the
install has started, and `version` says which release.

An `update` sent while any other command is running is dropped with `busy`,
not queued. While an accepted update swaps the app and restarts, other commands
answer `busy` too.

Otherwise `error_code` is `update_disabled`, `update_unavailable` (not run from
the app, or no update key), `update_busy`, `update_pending` (a kept folder from
an unfinished update; remove it from the menu on that Mac), `up_to_date` or
`update_failed` (the check failed).

Progress comes as `update` events: `{"stage": ..., "version": ..., "message":
...}`, with `stage` one of `installing`, `restarting`, `updated` or `failed`.
The bridge restarts after `restarting`; the last result is sent to each new
stream until the bridge next starts. No dialog waits for anyone on that Mac.

## Events

A newer event stream from the same address replaces the older one. A new stream
gets the position as of now. After that, position is re-sent only when it differs
by more than a second from normal playback, so clients count time themselves.

One example of each message, with invented data, is in [`api/examples`](../api/examples).
A test keeps them matching the bridge. After changing the wire format run
`go test ./internal/server -run ExampleMessages -update`.

## Trying it

These change what Music is playing:

    B=http://127.0.0.1:8765/v1; H='X-Music-Bridge: 1'; J='Content-Type: application/json'
    curl -sN -H "$H" $B/events
    curl -s -H "$H" -H "$J" -d '{"name":"play"}' $B/command
    curl -s -H "$H" -H "$J" -d '{"name":"pause"}' $B/command
    curl -s -H "$H" $B/playlists
    curl -s -H "$H" -H "$J" -d '{"name":"play_playlist","args":{"id":"<id>"}}' $B/command
