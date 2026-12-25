# MultiPlayer <img src="assets/logo/record.svg" width="96" align="right" alt="MultiPlayer logo">

### Play music across every device in your home – in sync

MultiPlayer plays your music from local folders and network shares on
Raspberry Pi, Linux, Windows, macOS and Android. Players on the same network find
each other by themselves. **Every player is a source and a remote:** it shares
its music with the others and can steer them. Several players can join into a
**virtual player** that plays one queue in sync on all of them.

<img src="media/together.svg" alt="The virtual player Party on a laptop, a Raspberry Pi with a touch display and a phone: all three play the same second of the same song, and a tap on one moves all three">

---

## Features

- **Players find each other** – no setup: every player shares its library
  and can be steered from any other.
- **Virtual players** – combine several players into one player and play the
  same song in sync.
- **Runs everywhere** – Raspberry Pi, Linux, Windows, macOS and Android.
- **Many sources and formats** – local folders and network shares; MP3, FLAC,
  WAV, Opus, Ogg, M4A, APE, WMA and MPC.
- **Internet radio** – MP3, AAC and Ogg streams, with the titles the station
  sends.
- **Spontaneous songs** – double tap a song and it plays right away. When it
  ends, the song from before goes on where it stopped.
- **Silence trimmed** – silence at the start and end of every song is cut, so
  one song follows the next without a pause.
- **Updates from player to player** – put a new signed program on one
  machine; the others fetch it from each other, without internet.

---

## Screenshots

**Library and play queue** · **Playing**

<img src="media/search.png" width="49%" alt="The Search tab: library on the left, play queue on the right"> <img src="media/party.png" width="49%" alt="The Playing tab of the virtual player Party">

**Play on: this player, the others or a virtual player** · **Party: volume and latency per member**

<img src="media/players.png" width="49%" alt="Choosing where to play: the virtual player Party is selected"> <img src="media/virtual.png" width="49%" alt="The page of a virtual player: volume and latency per member">

**Adding a station** · **Internet radio**

<img src="media/keyboard.png" width="49%" alt="Adding an internet radio station with the on-screen keyboard"> <img src="media/radio.png" width="49%" alt="An internet radio station playing">

---

## Install

Download the program from the
[latest release](https://github.com/claudehohl/MultiPlayer/releases/latest):

- **Raspberry Pi:** `multiplayer-linux-arm64`. For the quick start and the kiosk
  setup, see [Raspberry Pi](docs/raspberry-pi.md).
- **Linux desktop:** `multiplayer-linux-amd64`. It needs libGL, libasound and
  libwayland-client.
- **Windows:** `MultiPlayer.exe`.
- **macOS:** `MultiPlayer-mac.zip`. It contains `MultiPlayer.app` for Intel and
  Apple Silicon Macs, macOS 12 or later. Apple did not notarize the app. Thus
  macOS blocks the first start. To let it run, go to System Settings → Privacy &
  Security and click "Open Anyway". When the app asks for the local network,
  allow it. The Mac app does not update itself.
- **Android:** `MultiPlayer.apk`. The app offers new releases by itself.

Put the `.sig` file of the program next to it. The automatic updates need this
file. The APK and the Mac app have no `.sig` file.

Open **TCP and UDP 47100** in the firewall. The players need these ports to find
each other.

---

## Using It

1. Add your music on the **Sources** tab.
2. Find a song on the **Search** tab.
3. Drag the song onto the play queue.
4. Watch it on the **Playing** tab.

Other players on the network appear by themselves.

The [user guide](docs/usage.md) explains every tab, virtual players and the
options. [Self-update](docs/self-update.md) explains how new versions spread.

---

## Building

MultiPlayer is a Go program that uses cgo. The interface uses Fyne. The build
links FFmpeg and libopusfile statically. With Nix, the scripts in `tools/` build
every target except macOS on Linux. There are also scripts for Windows. The Mac
app is built on a Mac, or by GitHub for each release. See
[building](docs/building.md).

---

## Technical Notes

- **Network:** Each player announces itself with a multicast beacon every 5 s.
  Players use plain HTTP with JSON for the library, the state and commands. They
  read songs with range requests and get the state as server-sent events. A
  player serves only private addresses.
- **Virtual players:** One member leads. It turns every button press into a plan
  in its own clock. The other members measure this clock over UDP, in a way
  similar to NTP. They play the plan exact to the sample. To stay in sync, they
  resample by up to 0.2 %.
- **One endless stream:** The sound card plays only the audio engine, and the
  engine never runs dry. Song changes, crossfades and the gapless change to the
  next song all occur in the engine, within one buffer. Slow work occurs outside
  the engine, which gets only the result.
- **Reading ahead:** The player reads a song about 30 s ahead, in blocks of
  256 KB. If a share stalls for a short time, you do not hear it. If a source is
  too slow, the player notices this in time. It then goes back to the song before.
- **Self-update:** An Ed25519 signature covers the version, the arch and the
  SHA-256 of each program. Every player passes a new program on, to at most two
  players at a time. Thus the program spreads like a rumour.

For more, see [architecture](docs/architecture.md).

---

## License

Licensed under the [GNU General Public License v3.0](LICENSE). Copyright (C)
2026 Claude. Release binaries statically link FFmpeg (LGPL 2.1, built without
GPL parts) and libopus, libogg and opusfile (BSD).

---

## Support

If MultiPlayer plays in your kitchen, you can
[buy me a coffee](https://buymeacoffee.com/claudehohl).
