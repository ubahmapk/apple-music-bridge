# Handoff: apple-music-bridge

For the next person, or coding agent, who picks this repository up. It records
what was decided and why, what must not change without asking, and what has not
been checked. How to build and release is in `docs/DEVELOPING.md`, the wire
format is in `docs/API.md`, and the code and changelog rules are in `AGENTS.md`
and `CLAUDE.md`. This file does not repeat them.

Keep it current. When you change a decision below, change this file in the same
pull request.

## What this is

A macOS menu bar program in Go. It runs an HTTP + SSE server and controls
Music.app through one fixed `osascript` (JXA) script. It exists so that
Bitfocus Companion, on other computers, can control Music on about eight Macs.

    Companion --HTTP + SSE--> bridge --osascript--> Music

Two repositories make one product. Change them together when the contract
changes:

| Repository | Role |
| --- | --- |
| `ubahmapk/apple-music-bridge` (this one) | the program on each Mac |
| `ubahmapk/companion-module-apple-music` | the Companion module that talks to it |

Both are MIT licensed. The bridge and the module are both at 0.4.0
(2026-12-18).

## Decisions, and why

| Decision | Reason | Revisit when |
| --- | --- | --- |
| Releases are not signed with a Developer ID or notarised | The owner decided against it. The README tells people how to use Open Anyway. | The owner asks |
| Apple silicon only; no Intel or universal build | The owner decided: no Intel build is needed. | The owner asks |
| Delivered as a zip on a GitHub release | Simplest thing that works for a handful of Macs | Self-update is built |
| Only a zip whose ed25519 signature matches a key compiled into the bridge is installed. From the menu it takes a second confirmation. Companion can ask too, only on a Mac where the menu's **Allow Companion to install updates** is ticked (off by default); the request carries no version or address. | The owner started the remote phase (issue #27). The link has no password, so the tick box and the signature are the limits | A password or encryption is added |
| The app stays ad-hoc signed; the update signature is the trust | A rebuild with the same bundle id kept the Music permission on the owner's Mac (2026-12-10), and so did a real in-place update from 0.2.0 to 0.2.1 (2026-12-11), so no certificate is needed | The permission is lost on an update |
| The bridge is a Go program that runs its own script, not a wrapper around `amp` (helmedeiros/amp v0.12.1) | A 2026-12 review found that `amp` copies a playlist into its own "amp queue" playlist, so the caller cannot tell which playlist is playing. It falls back to a fuzzy song search and reports success. A hung `amp` leaves its `osascript` running. It cannot play one exact song. | Never, unless those are fixed |
| No Bitfocus Listener agent | The original design used it. Listener only sends commands one way, so Companion could not get state back. HTTP with SSE replaced it. | Never |
| Mute is held by the bridge: volume 0 plus a remembered level (30 if none is remembered) | Music's own mute property does not work | Music's mute is shown to work |
| Poll Music every 2 s while playing and every 5 s otherwise | The owner set it and said not to change it. Polling stays on the Mac; only changes and heartbeats cross the network. | The owner asks |
| `ok` on a command means the bridge re-read Music and saw the change | Honest reporting. It cannot tell whether sound is audible. | Never |
| No Apple licence wording in the docs | The projects are MIT. The owner decided. | The owner asks |
| No screenshots in the docs | The owner decided | The owner asks |

## Do not change without asking

- **Listening address.** One configured address only. Never `0.0.0.0` or `::`.
  The address is saved only after the bridge is really listening there. No new
  listener, debug endpoint or CORS header.
- **The one JXA script.** Values reach it only as arguments (`argv`). Never build
  script text from a request, the config file or anything read from disk.
- **Outbound network.** The update check, and the two downloads (zip and
  `.sig`), when **Install update** is confirmed or an allowed Companion sends
  `update`, only from the project's release URL and only over https, with the client name `apple-music-bridge`. No
  telemetry.
- **The update trust path.** `publicKeys` in `internal/update/trust.go`, the
  signed message (version and file hash), the unpack rules, and the watchdog's
  path checks. The signing key stays in 1Password, never in GitHub, and is
  never printed or passed as an argument; releases are signed on the owner's Mac
  with `scripts/sign-release.sh`. The first key: add its public half to
  `publicKeys` in the same commit as the release that is meant to be
  installable; a bridge built before the key exists can never self-update and
  needs one manual install.
- **The wire contract** (`X-Music-Bridge: 1`, `/v1/*`, the command names, the
  error codes, the `/v1/info` feature list). The module depends on all of it.
  Change `docs/API.md` and `api/examples/*.json` together with the code.
- **Config file mode** stays `0600`. Real settings stay out of commits, tests and
  fixtures.
- **Commit signing.** Signing is on. If the signing agent is locked, stop and
  tell the owner. Do not turn signing off or work around it.
- **Never commit, push or merge unasked.** Work on a branch, open a pull request,
  and wait for the owner to say merge. Never push to `main`; never force-push.
  Pull requests are merged with a merge commit.

## Contract with the module

- The module's actions and feedbacks depend on `/v1/info` `features`
  (`play_track_once`, `clear`, `mute`, `shuffle`, `repeat`, `remote_update`, `queue`, `fade`, `crossfade`, `tracks`). Add a feature name only together with the
  module change that uses it. Older bridges must keep working.
- The module shows its own status and button texts for the error codes
  (`not_confirmed`, `not_found`, `not_running`, `permission_denied`, `timeout`,
  `busy`, `canceled`, `control_disabled`, `bad_args`, `bad_command`,
  `script_error`, `update_disabled`, `update_unavailable`, `update_busy`,
  `update_pending`, `up_to_date`, `update_failed`, and `address_not_allowed` for
  a refused address). Adding or
  renaming a code means updating the module's text and its `HELP.md` too.
- A remote update is refused while a command is running, and commands are held
  while it swaps and restarts. Fades, crossfades and waiting commands count as
  running (the update is refused `busy`); anything added later that acts on its
  own must too.
- Companion 5.0.2 accepts only module base 2.0 to 2.1. The module pins
  `@companion-module/base` at 2.1.3 for that reason.

## How "done" is judged

The four commands in `AGENTS.md` (`gofmt -l .`, `golangci-lint run`,
`go test -race -shuffle=on ./...`, and `govulncheck ./...` after dependency
changes). Report which you ran. The same four run in CI
(`.github/workflows/ci.yml`, on a macOS runner) for every pull request and push
to `main`. The lint rules are in `.golangci.yml`; a `//nolint`
names the linter and gives a reason.

Changelog: every change a user would notice gets a line under `[Unreleased]` in
the same pull request (`CLAUDE.md`).

## Verified on a real Mac

What was seen on the owner's Mac, so the next person does not repeat it or
overstate it.

- **A real self-update, 2026-12-11.** From the menu, **Check for update…** found
  0.2.1, **Install update** and its confirmation swapped the app in
  /Applications, and the new bridge came back by itself. The log shows the swap,
  `update finished` and `updated`, the update marker reads `healthy`, no rollback
  ran, and no staging folder was left behind. macOS App Management allowed the
  swap, and the Music permission survived it (`/v1/info` answered and the state
  stream reported `control: true`). The update went from 0.2.0 to 0.2.1, both
  ad-hoc signed with the same bundle id.
- **Installing the real 0.2.0 zip, 2026-12-10.** Downloaded, dragged into
  /Applications, opened. macOS showed the warning with only **Done** and **Move
  to Trash**; choosing **Done** and then **Open Anyway** in Privacy & Security
  worked. **Check setup** passed.
- **Preset buttons pressed in Companion, 2026-12-13.** Companion 5.1.4 in Docker
  with module 0.3.0 against bridge 0.3.0: transport, volume, mute, shuffle,
  repeat, the default and "Favorite Songs" playlist buttons, and **Update
  bridge** (which answered that it was up to date). From Docker the bridge needs
  `hosts = ['host.docker.internal']` in its settings.
- **An update asked for by Companion, 2026-12-13.** Twice on the owner's Mac,
  from 0.3.0 to 0.3.1, pressing **Update bridge** in Companion 5.1.4: the swap,
  the restart and `update finished` were logged, no rollback ran, and Music
  could still be controlled.
- **The signed release.** The 0.2.1 zip's signature was checked against the key
  built into the bridge with an independent program, and a wrong version, the
  0.2.0 signature and a wrong key were each rejected.

- **Queue, fade out, crossfade and the song list, 2026-12-18.** Against
  the real Music app on the owner's Mac (playing "Favorite Songs" and the
  Christmas playlist): fades and crossfades to the next song, a song and a
  playlist, cuts by pause, clear, play and mute during both halves, a SIGKILL
  mid-fade with the restore on restart, and the read-back retry for volume sets
  Music drops. `GET /v1/tracks` read the owner's 8,180 songs in about 0.3 s
  (about 1 MB). In Companion 5.1.4 in Docker with module 0.4.0 code: the
  Crossfade and Fade out buttons, a second press and Next ignored while one
  runs, Pause cancelling a fade, and the searchable song list.

## Not verified

Say so in your own reports if you still have not checked these.

- **A first install on a Mac that has never run the bridge.** The owner's Mac had
  run earlier builds, so the macOS Music permission prompt did not appear, and
  that prompt (README step 5) has not been seen with the release build. The same
  goes for an update on such a Mac.
- **A failed or rolled-back update on a real Mac.** Only the success path has run
  for real. The rollback paths are covered by tests. The health check proves the
  bridge is listening, not that it can control Music, so a lost permission would
  not roll back.
- **The menu, by hand.** The checklist in `docs/DEVELOPING.md` has been run only
  in part: **Check for update…**, **Install update**, **Check setup** and the
  version line were used. Copy bridge address, Open log, Network address…, Change
  Companion address… and the other dialogs have not been run since the lint pull
  request touched `internal/tray`.
- **Some preset buttons.** The playlist buttons other than "Favorite Songs" and
  the red under-10-seconds countdown have not been pressed or seen on a real Mac.
- **How the fades sound.** The ramps run about 10 steps a second; nobody has
  listened to judge them. The 60-second queue expiry and SIGTERM mid-fade have
  only been run in tests.
- **Start at login file modes.** The launch agent file is written at 0o755/0o644
  with a `nolint:gosec` and a reason. Whether launchd accepts tighter modes was
  not tested, so they were left alone.

## Open items, none started

- Some indirect Go modules have newer versions and were not bumped
  (`godbus/dbus`, `spf13/pflag`, `go-md2man`, `go.yaml.in/yaml`). `x/sys` was
  brought to v0.51.0. Run `govulncheck` before any bump.

## Planned features

Features are tracked in GitHub issues, not here. Each has one issue per
repository, linked to each other, labelled `enhancement`:

- [apple-music-bridge issues](https://github.com/ubahmapk/apple-music-bridge/issues?q=is%3Aissue+label%3Aenhancement)
  (the full plan for each)
- [companion-module-apple-music issues](https://github.com/ubahmapk/companion-module-apple-music/issues?q=is%3Aissue+label%3Aenhancement)
  (the module half)

**Being listed is not approval to build.** The owner reads the plan first and
says go. The suggested build order is bridge issues #20 to #27, in number order.
