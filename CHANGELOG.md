# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

<!--
Add a line under [Unreleased] with each change a user would notice, in plain
words, under Added, Changed, Deprecated, Removed, Fixed or Security. When a
release is tagged, rename [Unreleased] to the version and date (YYYY-MM-DD), add
a new empty [Unreleased] above it, and add the link references at the bottom,
for example:
[Unreleased]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/ubahmapk/apple-music-bridge/releases/tag/v0.2.0
-->

## [Unreleased]

## [0.4.0] - 2026-12-18

Update the Companion module together with the bridge (module 0.4.0).

### Added

- Commands sent in quick succession now wait their turn instead of failing
  `busy` after 10 seconds. A command that has to wait is answered `queued` at
  once, and its result follows as an event. Up to 5 can wait, and one that
  waits more than 60 seconds is dropped.
- An `urgent` option on any command runs it ahead of those waiting and cancels
  the command now running. Pause and Clear always do this, and also empty the
  queue.
- A new `queue_clear` command drops everything waiting.
- A new `crossfade` command (1 to 30 seconds) goes to the next song, a chosen
  song or a playlist: the volume goes down, the song is switched while it is 0,
  and the volume comes back up to the level it had. Pause and Clear cancel it.
  A target that does not exist is refused before anything is lowered. If a
  switch fails while the old song plays, that song stays silent at volume 0 and
  one Unmute brings the sound back.
- A new `fade_out` command (1 to 30 seconds) fades the volume to 0 in a
  straight line, stops and unloads the song, and puts the volume back. Pause
  and Clear cancel it. The bridge never raises the volume of a song that is
  playing by itself, whatever goes wrong. The level to put back is saved to a
  `fade-volume` file next to the settings, and the bridge restores it at the
  next start if it stopped mid-fade (only if the file is under 10 minutes old
  and nothing is playing).

### Changed

- Unmute after a cancelled fade that left a song playing now returns to the
  level from before the fade, instead of 30.
- A command sent while another is running no longer answers `busy`; it answers
  `queued`. Update the Companion module together with the bridge, since an
  older module shows `queued` as a failure.
- An update is now refused while commands are waiting, as well as while one is
  running. Switching off remote control or restarting for an update drops the
  waiting commands.

### Fixed

- Music sometimes ignored a volume change that came right after another, so a
  fade could end a few points short of its level. The bridge now reads the
  volume back and sets it again if it did not take. This also covers the plain
  `volume` command.
- Companion can list every song on the Mac, to pick one from a searchable list.
  Each Mac has its own ids for its songs.

## [0.3.1] - 2026-12-13

### Fixed

- After **Clear**, a second press of **Next** or **Previous** could start music.
  With nothing loaded, both now do nothing.

## [0.3.0] - 2026-12-13

Update each Mac from its menu with **Check for update…** to get this version.
Companion can ask for later updates only after that.

### Added

- Companion can install a newer release of the bridge, on Macs where you tick
  **Allow Companion to install updates** in the menu. It is off by default.
- Companion can turn shuffle on or off, choose what it shuffles by, set repeat,
  and show all three.

### Changed

- **Previous** now plays the song before from its beginning, instead of only
  restarting the current one, also when Music was paused.
- **Next** and **Previous** no longer start music after **Clear**.
- **Next** now plays the song it moves to, also when Music was paused. At the end
  of a list it reports that nothing happened, and does not start other music.
- The install steps in the README now say what the macOS warning really looks
  like (choose **Done**, then **Open Anyway**), give a Terminal fallback, and the
  troubleshooting table covers a Companion that reaches the Mac by a name such
  as `host.docker.internal`.

## [0.2.1] - 2026-12-11

This is the first release that a bridge on 0.2.0 can offer through **Check for
update…**.

### Changed

- The version in the menu, in `GET /v1/info` and in the update messages is now
  just the release number, for example `0.2.1`. It no longer has a commit code
  added after it. The commit is still written to the log when the bridge starts.

## [0.2.0] - 2026-12-10

The first release.

### Added

- **Check for update…** can now install the update: it downloads the new
  version, checks it is signed by the project, swaps it in and restarts. If the
  new version does not start, the bridge goes back to the old one and says so.
  It asks before it begins. A release without a signature is only offered as a
  link to its page.

- A menu bar app that lets Bitfocus Companion control the Music app on a Mac and
  see what it is playing.
- Commands: play, pause, play or pause, next, previous, set the volume, mute and
  unmute, jump to a time in the song, open Music, and clear (stop and unload the
  track).
- Play a playlist, and play one song by its id, optionally stopping after it.
  Lists of playlists and a song search.
- Live player state (playing, paused or stopped, track, playlist, volume, muted,
  position) sent to Companion as it changes.
- Every command answers `ok` only after the bridge has seen Music do it, and
  otherwise says why. With nothing loaded, a command fails in about a second.
- Mute works by setting the volume to 0 and remembering the level, because
  Music's own mute setting does not work.
- Access control: only the addresses in the allow list and this Mac can use it,
  browser-style requests are refused, remote control can be switched off, and
  extra host names can be allowed in the settings file.
- Choose the one network address of this Mac to listen on, from the menu or the
  command line, with a confirmation before it is exposed.
- Start at login, from the menu.
- Menu items for the Companion address, the network address, a setup check and the
  log.
- The version in the menu, and **Check for update…**, which asks GitHub for the
  latest release only when chosen and sends nothing about the Mac.
- `GET /v1/info` reports the version, the API version and the optional features
  (`play_track_once`, `clear`, `mute`), so a client can tell an older bridge.

[Unreleased]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/ubahmapk/apple-music-bridge/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/ubahmapk/apple-music-bridge/releases/tag/v0.2.0
