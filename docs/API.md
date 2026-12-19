# Bridge API (version 1)

This is the interface the Companion module uses. Every request needs the header
`X-Music-Bridge: 1`. Requests are accepted only from this Mac and the addresses
in `allow`; any `Origin` header, a missing header or an unfamiliar `Host` is
refused.

| Route | Purpose |
|---|---|
| `POST /v1/command` | `{"id": "...", "name": "...", "args": {}, "urgent": false}` with `Content-Type: application/json` |
| `GET /v1/events` | Server-sent events: `health`, `state`, `update`, `queue`, `command_result`, `heartbeat` (every 2 s) |
| `GET /v1/playlists` | Playlists and their ids; cached, `?refresh=true` to re-read |
| `GET /v1/tracks` | Every song in the library (`id`, `name`, `artist`, `album`); cached, `?refresh=true` to re-read |
| `GET /v1/search?q=` | Up to 25 tracks and their ids |
| `GET /v1/info` | `{"api": 1, "version": "...", "features": [...], "ok": true}` |

## Commands

`open`, `play`, `pause`, `toggle`, `next`, `previous`, `clear` (stops and unloads
the track), `volume` (`level` 0-100), `mute` and `unmute`, `seek` (`seconds`),
`shuffle` (`on`: true or false), `shuffle_mode` (`mode`: songs, albums or
groupings), `repeat` (`mode`: off, one or all), `play_playlist` (`id`), `play_track` (`id`, and optionally `once`: true to play
that song and then stop, instead of carrying on through the library), `update`
(no arguments; see "Updating from Companion"), `queue_clear` (no arguments; see
"The command queue"), `fade_out` (`seconds`, 1 to 30; see "Fade out") and
`crossfade` (`seconds`, and optionally `track` or `playlist`; see "Crossfade").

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
`clear`, `mute`, `shuffle`, `repeat`, `remote_update`, `queue`, `fade`, `crossfade` and `tracks`. Check there first. A bridge without `play_track_once`
ignores the option and plays on; a bridge without `clear` `mute`, `shuffle`,
`repeat`, `remote_update`, `fade` or `crossfade` refuses those commands, and one without `tracks`
has no `/v1/tracks`.

A song `id` belongs to the library of one Mac. A client that talks to several
Macs has to find a song on each by title and artist. A large library makes a
large reply (about 1 MB for 8,000 songs), so read it once and keep it.

## Results and errors

A command answers `ok` only after the bridge has re-read Music and seen the
result. Otherwise `error_code` says why: `not_confirmed`, `not_found`,
`not_running`, `permission_denied`, `timeout`, `busy`, `canceled`,
`control_disabled`, `not_playing`, `bad_args`, `bad_command`, `script_error`, and, from the
queue, `queued`, `queue_full`, `duplicate` and `expired`.

## The command queue

Commands reach Music one at a time, in the order they arrive.

- A command that arrives while nothing is running or waiting runs at once, and
  the reply carries its result, as always.
- Otherwise it waits. The reply comes straight away with `ok: false`,
  `error_code: "queued"`, its `id` (made up by the bridge if the request had
  none), its `position` among those waiting and `waiting`, the number waiting.
  The result follows as a `command_result` event with the same `id`, in the shape
  of a command reply. `queued` is not a failure; it only means "not yet".
- At most 5 commands wait. A sixth is refused `queue_full`. A command that
  repeats the last one still waiting is refused `duplicate`, but only for
  commands where a repeat is a mistake (`play`, `pause`, `clear`, `mute`,
  `unmute`, `volume`, `play_playlist`, `play_track`, `shuffle`, `shuffle_mode`,
  `repeat`, `open`); two `next`, `previous`, `toggle` or `seek` are two actions.
- A command still waiting after 60 s is dropped with `expired`, when its turn
  comes, so a button pressed long ago does not fire later.
- The `queue` event, `{"waiting": n}`, is sent whenever the number waiting
  changes, and to a new stream if any are waiting.
- `queue_clear` drops everything waiting (each reports `canceled`). A command
  already running finishes. Remote control being switched off drops them too
  (`control_disabled`), and so does an update about to restart the bridge
  (`busy`). The queue is lost if the bridge restarts.

### Urgent commands

`"urgent": true` puts a command ahead of everything waiting, and cancels the
command now running (it reports `canceled`) unless that one is urgent too.
Urgent commands keep their own order, with their own limit of 5 waiting.
`pause` and `clear` are always urgent, and also drop everything waiting. An
urgent command does not otherwise empty the queue.

### Notes

- Results of queued commands travel only on the event stream. A client with no
  stream (curl, for example) never sees them. A stream that falls behind is
  dropped, and results sent meanwhile are not replayed, so a client should stop
  waiting for a queued command after about 90 s and read the state.
- One queue serves the whole bridge. The design assumes one Companion
  controller per Mac; a second would interleave its commands into the same
  queue.
- A fade is a command like any other: `pause` and `clear` cancel it (see
  "Fade out").

## Fade out

`fade_out` with `seconds` (1 to 30) lowers the volume in a straight line to 0,
stops the player (this unloads the song, like `clear`), and puts the volume back
to where it was. The answer comes when all of that is done, up to about 35
seconds later; a client should allow `seconds` + 30 s. It is refused
`not_playing` unless Music is playing.

- It is never urgent: the `urgent` option is ignored on it, so that `pause` and
  `clear` can always cancel it. They run first. The song is paused and the
  volume then goes back, silently.
- The bridge never raises the volume of a song that is playing by itself. If a
  fade is cancelled or fails and a song is still playing afterwards (for
  example after `play`), the volume is left where it is. Set the volume to fix
  it. `mute` and `unmute` after a cancelled fade use the level from before the
  fade.
- The level to put back is saved in a file, `fade-volume`, next to the settings.
  If the bridge stops mid-fade, the next start puts the level back only when
  the file is under 10 minutes old, nothing is playing and the volume is below
  it.
- Polling and library reads stand down while a fade runs, so the state, with
  its song information, may stand still for up to 30 seconds.
- While a fade runs, other commands wait behind it, and a bridge update waits
  until it ends.

## Crossfade

`crossfade` with `seconds` (1 to 30, the time from the start of the fade down to
the end of the fade up) moves to the next song, or to `track` (a song id) or
`playlist` (a playlist id), one at most. The volume goes down over half the
time, the song is switched while the volume is 0, and the volume goes up over
the other half to the level read at the start. Music plays one song at a time,
so the two songs never overlap. It is refused `not_playing` unless Music is
playing, and `not_found` for a target that does not exist, before anything is
lowered. At volume 0 it only switches.

- The answer comes when it is done, up to `seconds` + 25 s later; a client
  should allow `seconds` + 35 s. A slow playlist start adds to the time, and
  the switch happens in silence for up to 8 s.
- It is never urgent: the `urgent` option is ignored on it, so `pause` and
  `clear` can always cancel it. They run first, and the volume goes back
  silently afterwards, as for `fade_out`.
- The bridge never raises the volume of a song that is playing, except for the
  last ramp after a confirmed switch. If the switch fails while the old song is
  still playing, that song stays silent at volume 0 and the answer is the error.
  The level it had is kept as the level `unmute` returns to, so one Unmute
  brings the sound back while the volume is still 0 (at an audible volume
  `unmute` leaves it alone). The same holds after a cancelled fade, whenever the
  volume owed is dropped because a song is playing.
- If the song ends while the volume comes down, nothing is started: the volume
  settles and the answer is `not_playing`. If the next song has already begun
  by itself, it is not skipped a second time.
- Polling and library reads stand down while it runs, so the song information
  stays on the old song until it ends (up to `seconds` + 25 s). While it runs,
  other commands wait behind it, and an update is refused `busy`.
- If the bridge stops mid-way, the next start puts the volume back only under
  the conditions in "Fade out". A crash can leave a song playing silently at 0
  or part way up; `unmute` returns the level.

## Updating from Companion

`update` installs the project's newest release, if it is newer and signed. The
caller cannot choose a version or a file. It works only when **Allow Companion
to install updates** is ticked in the menu on that Mac (off by default, and not
changeable over the network) and remote control is on. Here `ok` means the
install has started, and `version` says which release.

An `update` sent while any other command is running or waiting is dropped with
`busy`, not queued. While an accepted update swaps the app and restarts, other commands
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
