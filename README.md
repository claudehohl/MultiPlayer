# MultiPlayer <img src="assets/logo/record.svg" width="96" align="right" alt="MultiPlayer logo">

### Play music across every device in your home – in sync

MultiPlayer plays your music from local folders and network shares on a
Raspberry Pi with a small touch display, on Linux and Windows desktops and on
Android phones. Players on the same network find each other by themselves:
each one plays the others' music and steers the others, and several of them
join into a **virtual player** that plays one queue in sync on all of them.

<img src="media/together.svg" alt="The virtual player Party on a laptop, a Raspberry Pi with a touch display and a phone: all three play the same second of the same song, and a tap on one moves all three">

---

## Features

- **Gapless playback** – the next song is loaded ahead and takes over within
  the same audio buffer.
- **Silence trimmed** – silence at the start and end of every song is cut, so
  one song follows the next without a pause.
- **Crossfades and spontaneous songs** – every switch is a crossfade. A
  double tap plays a song at once; the song it interrupted fades back in
  where it stopped.
- **The Walze** – the play queue (German for "roller"): played songs stay
  above the current one; drag songs and folders on, off and around.
- **Spin** – hold "next" and the song plays faster, 2x up to 10x, higher like
  a record.
- **Internet radio** – MP3, AAC and Ogg streams, with the titles the station
  sends.
- **Players find each other** – no setup: every player shares its library
  and can be steered from any other, a phone included.
- **Virtual players** – several players play one Walze in sync, with volume
  and delay set per speaker (for example a Bluetooth box).
- **Updates from player to player** – put a new signed program on one
  machine; the others fetch it from each other, without internet.
- **Many sources and formats** – local folders and SMB shares (no mount);
  MP3, FLAC, WAV, Opus, Ogg, M4A (AAC, ALAC), APE, WMA and MPC.
- **Runs everywhere** – Raspberry Pi (kiosk with display blanking and mouse
  control), Linux, Windows and Android.

---

## Screenshots

**Library and Walze** · **Playing**

<img src="media/search.png" width="49%" alt="The Search tab: library on the left, Walze on the right"> <img src="media/party.png" width="49%" alt="The Playing tab of the virtual player Party">

**Play on: this player, the others or a virtual player** · **Party: volume and latency per member**

<img src="media/players.png" width="49%" alt="Choosing where to play: the virtual player Party is selected"> <img src="media/virtual.png" width="49%" alt="The page of a virtual player: volume and latency per member">

**Adding a station** · **Internet radio**

<img src="media/keyboard.png" width="49%" alt="Adding an internet radio station with the on-screen keyboard"> <img src="media/radio.png" width="49%" alt="An internet radio station playing">

---

## Install

Download from the [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest):

- **Raspberry Pi** – `multiplayer-linux-arm64`. See
  [Raspberry Pi](docs/raspberry-pi.md) for the quick start and the kiosk
  setup.
- **Linux desktop** – `multiplayer-linux-amd64`. Needs libGL, libasound and
  libwayland-client.
- **Windows** – `MultiPlayer.exe`.
- **Android** – `MultiPlayer.apk`. The app offers new builds from the
  releases by itself.

Put each program's `.sig` file next to it: the automatic updates need it.
For players to find each other, open **TCP and UDP 47100** in the firewall.

---

## Using It

Add music on the **Sources** tab, find it on **Search**, drag it onto the
Walze and watch it on **Playing**. Other players on the network show up by
themselves. The [user guide](docs/usage.md) explains every tab, virtual
players and the options; [self-update](docs/self-update.md) explains how new
versions spread.

---

## Building

Go with cgo, Fyne for the interface, FFmpeg and libopusfile linked
statically. The scripts in `tools/` build every target from Linux with Nix;
Windows scripts exist too. See [building](docs/building.md).

---

## Technical Notes

- **One endless stream:** the audio engine is the only thing the sound card
  plays, and it never runs dry. Song changes, crossfades and the gapless
  hand-over to the preloaded next song all happen inside it, within one
  buffer; anything slow happens outside and hands its result in.
- **Reading ahead:** a song is read from its source about 30 s ahead in
  256 KB blocks. A share that stalls goes unheard. A source that cannot keep
  up is noticed before the read-ahead runs out, and the player falls back to
  the song before.
- **Network:** players announce themselves with a multicast beacon every 5 s
  and speak plain HTTP with JSON: library, songs by range request, state as
  server-sent events, commands. Only private addresses are served.
- **Virtual players:** one member leads and turns every button press into a
  plan in its own clock. Members measure that clock NTP-like over UDP and
  play the plan on the sample, resampling by up to 0.2 % to stay in sync.
- **Self-update:** programs are signed with Ed25519 over version, arch and
  SHA-256. Every player passes a new one on, to at most two others at a
  time, so it spreads like a rumour.

More in [architecture](docs/architecture.md).

---

## License

Licensed under the [GNU General Public License v3.0](LICENSE). Copyright (C)
2026 Claude. Release binaries statically link FFmpeg (LGPL 2.1, built without
GPL parts) and libopus, libogg and opusfile (BSD).

---

## Support

If MultiPlayer plays in your kitchen, you can
[buy me a coffee](https://buymeacoffee.com/claudehohl).
