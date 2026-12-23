# Using MultiPlayer

[Playing](#playing) · [Search and the Walze](#search-and-the-walze) ·
[Sources](#sources) · [Other players](#other-players) ·
[Virtual players](#virtual-players) · [Mouse on the Pi](#mouse-on-the-pi) ·
[Android](#android) · [Options](#options)

## Playing

<img src="../media/playing.svg" alt="Tap the bar: the song jumps there. Previous: back to the start. Hold next: the song spins faster. Tap next: the next song. The slider at the top right sets the volume.">

**Internet radio:** the bar shows what is loaded ahead. After a pause you are
back live.

<img src="../media/radio.png" width="60%" alt="An internet radio station playing">

## Search and the Walze

Your music is on the left. On the right is the **Walze**, the play queue.

<img src="../media/search.svg" alt="Tap a folder to open it. Drag a song to the upper half of the Walze: it plays next. To the lower half: it goes to the end. Double tap: it plays at once, and the interrupted song goes on afterwards. Drag the grip to move a song, swipe it right to remove it. The search finds artist, title, album and file name.">

- Double tap a song on the Walze: it plays.
- Scroll the Walze to the top: "Clear … played songs".
- "Stop at the end": tap it to repeat instead.

## Sources

<img src="../media/sources.svg" alt="Add Source offers a folder on this device, a Windows share, internet radio and a player by address.">

| | Plays | Does not play |
|---|---|---|
| **Files** | MP3, FLAC, Opus, Ogg, WAV, M4A, AAC, ALAC, APE, WMA, MPC | AIFF, WavPack, DSD |
| **Radio** | MP3, AAC, Ogg | HLS (`.m3u8`) |

## Other players

Players at home find each other. Each one plays the others' music and can
steer them, without a password.

<img src="../media/steer.svg" alt="On the phone, tap the player's name, choose Kitchen and press play: the music comes from Kitchen, and the volume on the phone sets the volume there.">

| Trouble | What to do |
|---|---|
| Players do not see each other | Open TCP and UDP 47100 in the firewall |
| Still not there (the Wi-Fi filters multicast) | "Add Source…" → "Player by address" |
| On a phone's hotspot, one is missing | Open "Sources" on the player that misses it |
| A player's music is in the way | "Sources" → "Hide" |

## Virtual players

Several players play one Walze in sync.

<img src="../media/together.svg" alt="The virtual player Party on a laptop, a Raspberry Pi and a phone: all three play the same second of the same song, and a tap on one moves all three. The laptop plays a song of its own for a while and then joins again.">

**Make one:** tap the player's name → "New virtual player". **Set it up:** ⚙

<img src="../media/players.png" width="49%" alt="Play on: the players, the virtual player Party with its gear, and New virtual player"> <img src="../media/virtual.png" width="49%" alt="The page of Party: volume and latency per member, add player, test sound">

**A speaker is late**, as over Bluetooth? Set its latency:

<img src="../media/latency.svg" alt="With the test sound every player clicks once a second. The Bluetooth speaker clicks 200 ms late. With its latency set to 200 ms, all click together.">

- A player plays what was chosen on it last: its own song or a virtual player.
- Pause on any of them pauses all. The screen stays on the virtual player, and
  play starts it again everywhere.
- The player that leads goes away: another takes over within about 15 s, and
  the music plays on.
- A guest leaves with the song that is playing: the song before goes on.
- No internet radio on a virtual player.

## Mouse on the Pi

With `-grab-mouse`, without a pointer:

<img src="../media/mouse.svg" alt="Left button: play and pause. Right button: next song. Wheel: volume.">

## Desktop

- `deploy/desktop/install.sh` adds "Open with → MultiPlayer".
- Drop songs or folders onto the window: they go to the end of the Walze.
- On the Playing tab, a right click is "next", and the wheel sets the volume.

## Android

- Install `MultiPlayer.apk` from the
  [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest).
  Play Protect may warn: the app is signed with a test key.
- The app offers updates by itself.
- A phone in a pocket freezes and stops playing.

## Options

| Option | |
|---|---|
| `-fullscreen` | Fill the screen |
| `-blank-after 2m` | Display off after 2 minutes; a tap wakes it |
| `-grab-mouse` | [Mouse on the Pi](#mouse-on-the-pi) |
| `-name Kitchen` | The player's name |
| `-listen :PORT` | Another port; `-listen ""` keeps the player off the network |
| `-db PATH` | Another database |
| `-no-audio` | Play silently |
| `-debug`, `-version` | Log more; print the version |

The database is `~/.local/share/multiplayer/multiplayer.db`, on Windows
`%APPDATA%\multiplayer\multiplayer.db` with the log next to it.
