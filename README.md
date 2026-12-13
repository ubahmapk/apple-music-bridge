# Apple Music Bridge

A small menu bar app for a Mac. It lets [Bitfocus Companion](https://bitfocus.io/companion)
control the Music app on that Mac (play, pause, volume, playlists and more) and
see what it is playing. Companion talks to the bridge over your network, so one
Companion can run Music on several Macs.

You also need the Companion module,
[companion-module-apple-music](https://github.com/ubahmapk/companion-module-apple-music).
Its help page covers the buttons, feedbacks and variables. This page covers the
Mac.

Not affiliated with or endorsed by Apple. Released under the MIT license.

## What you need

- A Mac with the Music app, signed in the way you normally use it. The bridge
  controls Music; it does not play anything itself.
- An Apple silicon Mac. Releases are not built for Intel Macs.
- Bitfocus Companion 5 on any computer that can reach the Mac over the network.

## Install

1. Download the zip from the [Releases page](https://github.com/ubahmapk/apple-music-bridge/releases)
   and open it. You get **Apple Music Bridge.app**.
2. Move the app to the Applications folder and open it.
3. The app is not signed or notarised by Apple, so macOS refuses to open it the
   first time. The warning offers only **Move to Trash** and **Done**: choose
   **Done**, not Move to Trash. Then open **System Settings, Privacy & Security**,
   scroll down to the message about Apple Music Bridge, choose **Open Anyway**,
   and confirm with your password or Touch ID.
   If there is no such message, run this in Terminal instead. It removes the
   "downloaded from the internet" mark from this one app, and then you can open it:

       xattr -dr com.apple.quarantine "/Applications/Apple Music Bridge.app"
4. A music note appears in the menu bar. There is no window and no Dock icon.
5. macOS asks whether Apple Music Bridge may control Music. Choose **OK**. If you
   chose Don't Allow, turn it on in **System Settings, Privacy & Security,
   Automation**, under Apple Music Bridge.
6. In the menu, tick **Start at login** so it comes back after a restart.

## Connect Companion

By default the bridge answers only on the Mac it runs on. To let Companion on
another computer in, do these two things in the bridge's menu:

1. **Network address…** and choose this Mac's address on your network. macOS asks
   you to confirm, because other computers can then reach the bridge. Choose
   **This Mac only** to go back.
2. **Change Companion address…** and enter the address of the computer that runs
   Companion. Only the addresses in this list, and the Mac itself, can send
   commands.

Then in Companion, add a connection from the **Apple Music** module. Enter the
Mac's address and the port (8765 unless you changed it). **Copy bridge address**
in the menu copies the address and port. The connection's status should turn
green. If Companion runs on the same Mac, use the Mac's address in the module
once you have chosen a network address.

Give the Mac a fixed address in your router. If its address changes, the bridge
falls back to this Mac only and shows a problem in the menu, then tries the saved
address again every 10 seconds.

## The menu

| Item | What it does |
|---|---|
| Top line | The connection state: for example "Listening, nothing connected", "Listening, 1 connected", "Remote control is off" or a problem. |
| Second line | What Music is playing. |
| **Allow remote control** | Untick it and Companion can still see what is playing, but every command is refused. |
| **Copy bridge address** | Copies the address and port for Companion's settings. |
| Listening on | The address the bridge is using now. |
| **Network address…** | Choose the address other computers use, or this Mac only. |
| Companion | The computers allowed to send commands. |
| Last refused | The address of the last computer that was turned away. If Companion cannot connect, check this line. |
| **Change Companion address…** | Change the list of allowed computers. Use commas for more than one. |
| **Start at login** | Opens the bridge when you log in. Only works from the app. |
| **Check setup** | Checks the settings file, that Music answers, and which computers are allowed. |
| **Open log** | Opens the log file. |
| **Allow Companion to install updates** | Off unless you tick it. See [Update](#update). |
| **Check for update…** | Asks GitHub for the latest release when you choose it, and tells you what it found. If the release can be installed, it offers **Install update**; it asks once more before it does anything. It can also open the release page. |
| Version | The version of this app. |
| **Quit** | Stops the bridge. Companion can no longer reach this Mac. |

## Settings file

The menu changes this file for you. You rarely need to open it.

`~/Library/Application Support/apple-music-bridge/config.toml`

    listen = "127.0.0.1:8765"   # one address of this Mac; "127.0.0.1" means this Mac only
    allow = ["192.0.2.10"]      # computers that may send commands; this Mac is always allowed
    allow_control = true        # false: report state, refuse every command
    hosts = []                  # extra DNS names Companion may use for this Mac

Companion can reach the bridge by the Mac's IP address, `localhost`, or its own
`.local` name. To use another DNS name, add it to `hosts` (plain names only). A
running bridge picks up changes at once. A file it cannot read is ignored, the
last good settings stay in force, and the menu says so.

## Troubleshooting

| What you see | Likely cause | What to do |
|---|---|---|
| Companion cannot connect | The bridge is not running, or is on this Mac only | Check the menu bar for the music note. Under **Network address…**, choose the Mac's network address. |
| Companion cannot connect; the menu shows an address in **Last refused** | Companion's address is not on the list | **Change Companion address…** and add that address. |
| Companion cannot connect and the bridge's reply says "unexpected Host header" | Companion reaches the Mac by a name that is not its IP address or `.local` name, for example `host.docker.internal` when Companion runs in Docker | Add that name to `hosts` in the settings file, and enter the same name in the module. |
| The status in Companion says Music is not running | Music is closed | Open Music, or use the module's Open Music action. |
| The status says remote control is switched off | **Allow remote control** is unticked | Tick it in the menu. |
| Buttons fail with a permission message | macOS has not allowed the bridge to control Music | **System Settings, Privacy & Security, Automation**: turn on Music under Apple Music Bridge. |
| The menu shows "Settings file ignored" | The settings file has an error | Fix or delete the file. The bridge keeps the last good settings meanwhile. |
| The menu shows "Problem: …" about the address | The saved address is no longer an address of this Mac | Pick a new one in **Network address…**. |
| Buttons fail with nothing loaded | Music has nothing to play | Play a song or playlist in Music first. |

**Check setup** and the log (**Open log**) say more. The log is
`~/Library/Logs/apple-music-bridge/bridge.log`.

## Security

There are no passwords. The bridge accepts commands only from the Mac itself and
the addresses on the Companion list, and refuses requests from web pages. That
means:

- A device that takes over Companion's address, or any program on a computer on
  that list, can control Music.
- Anyone who can use Companion's web interface can control every Mac it can
  reach. **Set a password on Companion.**
- Traffic is not encrypted. Use it only on a network you trust.

The only things the bridge sends to the internet are the requests behind
**Check for update…** and **Install update**, when you choose them or when
Companion asks and you have allowed it. It sends no information about the Mac.

## Update

Choose **Check for update…**. If a newer version exists, choose **Install
update** and confirm. The bridge downloads the new version, checks that it is
signed by the project, swaps it in and restarts. Companion cannot reach the Mac
for about half a minute and Music keeps playing. If the new version does not
start, the bridge puts the old one back by itself and tells you. Your settings
stay.

The bridge installs an update only if its signature matches the project's
release key, which is built into the bridge. A version too old to have the key,
or a Mac where the app is not in a folder you can write to, shows **Open release
page** instead: download the zip, quit the bridge, and replace the app in
Applications by hand.

### Updating from Companion

Tick **Allow Companion to install updates** in the menu of each Mac you want to
update from Companion. It is off by default, and remote control must be on too.
Companion can then install a newer signed release without anyone at the Mac.
Each Mac needs one update by hand to reach a version with this option.

Know the risk before you tick it: macOS could block the change or drop the
permission to control Music, and the bridge cannot tell that the permission was
lost. An update that stops half way needs someone at the Mac. Update one Mac
first. If you later put a version without this option on a Mac by hand, untick
it first, or that version will not start.

macOS may ask once to let the app update other apps (**Privacy & Security >
App Management**). Allow it.

## Uninstall

1. Untick **Start at login**, then **Quit**.
2. Delete **Apple Music Bridge.app**.
3. Optional: delete `~/Library/Application Support/apple-music-bridge` and
   `~/Library/Logs/apple-music-bridge`, and remove Apple Music Bridge from
   **Privacy & Security, Automation**.

## More

- [CHANGELOG.md](CHANGELOG.md): what changed in each version.
- [docs/API.md](docs/API.md): the HTTP interface the module uses.
- [docs/DEVELOPING.md](docs/DEVELOPING.md): build, test and release.

## License

MIT.
