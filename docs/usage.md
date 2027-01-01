# Using MultiPlayer

[Playing](#playing) · [Search and the Walze](#search-and-the-walze) ·
[Sources](#sources) · [Other players](#other-players) ·
[Virtual players](#virtual-players) · [Mouse on the Pi](#mouse-on-the-pi) ·
[Desktop](#desktop) · [Keyboard](#keyboard) · [macOS](#macos) ·
[Android](#android) · [Options](#options)

## Playing

<img src="../media/playing.svg" alt="Tap the bar, and the song jumps to that point. Tap previous to go back to the start of the song. Hold next, and the song spins faster. Tap next to play the next song. The slider at the top right sets the volume.">

<img src="../media/radio.png" width="60%" alt="An internet radio station plays.">

**The bar** shows the waveform of the song. When you play a song for the first
time, the player must make the waveform first. Until then, you see a plain bar.

**Internet radio:** The bar shows how much of the stream is loaded ahead. After
a pause, the station plays live again.

## Search and the Walze

Your music is on the left. The **Walze** is on the right. It is the play queue.

<img src="../media/search.svg" alt="Tap a folder to open it. Drag a song to the upper half of the Walze to play it next. Drag it to the lower half to put it at the end. Double tap a song to play it at once. The interrupted song goes on afterwards. Drag the grip to move a song. Swipe a song to the right to remove it. The search finds artist, title, album and file name.">

- If you have music of other players, each song that the search finds shows the
  name of its device. The songs of this player come first in each album, and
  their name is white. Use them if the other device can go to sleep, for example
  a phone.
- To play a song on the Walze, double tap it.
- To remove the played songs, scroll the Walze to the top. Then tap "Clear …
  played songs".
- To repeat the Walze, tap "Stop at the end". The button then shows "Repeat".

## Sources

<img src="../media/sources.svg" alt="Add Source offers a folder on this device, a Windows share, internet radio and a player by address.">

| | Plays | Does not play |
|---|---|---|
| **Files** | MP3, FLAC, M4A and M4B (AAC or ALAC), AAC, Ogg, Opus, WAV, AIFF, WMA, APE, MPC, TTA, the sound of WebM and MKA | WavPack, DSD |
| **Radio** | MP3, AAC, Ogg | HLS (`.m3u8`) |

<img src="../media/keyboard.png" width="60%" alt="Adding an internet radio station with the on-screen keyboard.">

## Other players

Players at home find each other. Each player can play the music of the others.
It can also steer them. A password is not necessary.

<img src="../media/steer.svg" alt="On the phone, tap the player's name, choose Kitchen and press play. The music comes from Kitchen, and the volume on the phone sets the volume there.">

| Trouble | What to do |
|---|---|
| Players do not see each other. | Open TCP and UDP 47100 in the firewall. |
| They still do not see each other, because the Wi-Fi filters multicast. | Tap "Add Source…" → "Player by address". |
| On a phone's hotspot, one player is missing. | Open "Sources" on the player that misses it. |
| You do not want to see the music of a player. | Tap "Sources" → "Hide". |

## Virtual players

A virtual player is a group of players. They play one Walze in sync.

<img src="../media/together.svg" alt="The virtual player Party on a laptop, a Raspberry Pi and a phone: all three play the same second of the same song, and a tap on one moves all three. The laptop plays a song of its own for a while and then joins again.">

- **To make one,** tap the player's name. Then tap "New virtual player".
- **To set it up,** tap ⚙.

<img src="../media/players.png" width="49%" alt="The list Play on shows the players, the virtual player Party with its gear, and New virtual player."> <img src="../media/virtual.png" width="49%" alt="The page of Party shows volume and latency for each member, add player and test sound.">

**If a speaker is late,** for example over Bluetooth, set its latency:

<img src="../media/latency.svg" alt="With the test sound, every player clicks once a second. The Bluetooth speaker clicks 200 ms late. With its latency set to 200 ms, all click together.">

- A player plays what you chose on it last: its own song or a virtual player.
- If you pause one member, all members pause. The screen stays on the virtual
  player. Press play to start it again everywhere.
- If the player that leads goes away, another player takes over within about
  15 s. The music plays on.
- If a guest leaves while a song from the guest plays, the song before goes on.
- A virtual player cannot play internet radio.

## Mouse on the Pi

With `-grab-mouse`, a mouse controls the player. The screen shows no pointer.

<img src="../media/mouse.svg" alt="The left button is play and pause. The right button is the next song. The wheel sets the volume.">

## Desktop

- On Linux, `deploy/desktop/install.sh` adds MultiPlayer to the application menu.
  It also adds "Open with → MultiPlayer". Build the program first (see
  [building](building.md)).
- To add songs or folders to the end of the Walze, drop them onto the window.
- On the Playing tab, use the mouse wheel to set the volume.
- The window opens at the place and in the size that it had when you closed it.
  On Wayland, the player can keep only the size.

## Keyboard

| Where | Key | Effect |
|---|---|---|
| **All tabs** | Space | Play or pause |
| | Ctrl+→ | Next song |
| | Ctrl+← | Start of the song. At the start: the song before. |
| | Media keys | Previous song, play or pause, next song |
| | Tab or Ctrl+Tab | Change between Playing and Search |
| | Ctrl+F | Go to the search field |
| **Playing, Sources** | → / ← | Jump 10 s forward / back |
| **Search** | ↑ / ↓ | Row before / after |
| | → | Go into the folder |
| | ← | Back to the folders. Then one level up. |
| | Enter | Play the song at once, or open the folder |
| | Shift+Enter | Put the song or folder on the Walze, to play next |
| | Ctrl+Enter | Put the song or folder at the end of the Walze |
| | Letters | Jump to the row with this name |
| **Search field** | ↓, Enter or Escape | Go to the results |
| **A page such as "Rename"** | Enter | Main button, for example "Save" |
| | Escape | Cancel |

When you type in a field, the other keys in this table have no effect on the
player.

The media keys work on Linux and Windows, also when you type in a
field or the window is in the background. On Linux, the desktop chooses the player that gets them. This is
usually the player that you used last. On Windows, other programs do not get
them while MultiPlayer runs.

## macOS

- Download `MultiPlayer-mac.zip` from the
  [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest).
  Unzip it. Move `MultiPlayer.app` to the Applications folder.
- Apple did not notarize the app. Thus macOS blocks the first start. Do one of
  these steps:
  - Go to System Settings → Privacy & Security. Click "Open Anyway".
  - In a terminal, run `xattr -dr com.apple.quarantine MultiPlayer.app`.
- When the app asks to find devices on the local network, allow it. Without this
  permission, the app does not find the other players.
- The app does not update itself. To update it, replace `MultiPlayer.app` by
  hand.
- To see the log, start `MultiPlayer.app/Contents/MacOS/multiplayer` in a
  terminal.

## Android

- Install `MultiPlayer.apk` from the
  [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest).
  Play Protect can show a warning, because a test key signs the app.
- The app offers updates by itself.
- If you hold the phone upright, the Search tab shows one list of folders and
  songs beside the Walze. To go back up, tap the arrow.
- To put a song or a folder on the Walze, hold your finger on it until its name
  appears above the finger. Then drag it to the Walze.
- A phone in a pocket freezes and stops playing.

## Options

| Option | Effect |
|---|---|
| `-fullscreen` | Fills the screen and turns on the on-screen keyboard |
| `-blank-after 2m` | Turns the display off after 2 minutes. A tap wakes it. |
| `-grab-mouse` | See [Mouse on the Pi](#mouse-on-the-pi) |
| `-name Kitchen` | Sets the name of the player |
| `-listen :PORT` | Uses another port. `-listen ""` keeps the player off the network. |
| `-db PATH` | Uses another database |
| `-no-audio` | Plays silently |
| `-debug` | Logs more |
| `-version` | Prints the version |

The database is `~/.local/share/multiplayer/multiplayer.db`. On Windows, it is
`%APPDATA%\multiplayer\multiplayer.db`. On macOS, it is
`~/Library/Application Support/multiplayer/multiplayer.db`. On Windows and
macOS, the log is next to it.
