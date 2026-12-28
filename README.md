# MultiPlayer <img src="assets/logo/record.svg" width="96" align="right" alt="MultiPlayer logo">

### Multi-room music in sync – without a server

MultiPlayer is an open-source music player for touch screens, desktops and
phones. It runs on Raspberry Pi, Linux, Windows, macOS and Android.

**Why?** Most multi-room systems need a central server or special hardware.
MultiPlayer needs neither: it is one program per device, and **every player is
a source and a remote** for all the others.

<img src="media/together.svg" alt="The virtual player Party on a laptop, a Raspberry Pi with a touch display and a phone: all three play the same second of the same song, and a tap on one moves all three">

---

## Features

- **No server:** Players on the same network find each other. Each one shares
  its library and can control the others.
- **Virtual players (multi-room):** Group any devices – the Raspberry Pi in the
  kitchen, a laptop, a phone – into one player with one queue. Set volume and
  latency per device.
- **Sample-accurate sync:** Virtual players elect a leader; members measure the
  leader's clock over UDP (similar to NTP) and resample by up to 0.2% to stay
  phase-locked.
- **Gapless & resilient:** A single continuous audio engine handles crossfades
  and silence trimming, reading 30s ahead in 256 KB blocks so brief network share
  stalls don't cause dropouts.
- **Play now, resume later:** Double-tap a track to interrupt the current song;
  when it ends, the interrupted song resumes where it left off.
- **Your music, your formats:** Local folders and network shares with MP3, FLAC,
  M4A, M4B, Ogg, Opus, WAV, AIFF, WMA, APE, MPC, TTA, WebM and MKA.

How it works under the hood, with drawings: [architecture](docs/architecture.md).

---

## Screenshots

**Library and play queue** · **Playing**

<img src="media/search.png" width="49%" alt="The Search tab: library on the left, play queue on the right"> <img src="media/party.png" width="49%" alt="The Playing tab of the virtual player Party">

**Play on: this player, the others or a virtual player** · **Party: volume and latency per member**

<img src="media/players.png" width="49%" alt="Choosing where to play: the virtual player Party is selected"> <img src="media/virtual.png" width="49%" alt="The page of a virtual player: volume and latency per member">

---

## Install

Download the program from the
[latest release](https://github.com/claudehohl/MultiPlayer/releases/latest):

- **Raspberry Pi:** `multiplayer-linux-arm64`. For the quick start and the kiosk
  setup, see [Raspberry Pi](docs/raspberry-pi.md).
- **Linux desktop:** `multiplayer-linux-amd64`
- **Windows:** `MultiPlayer.exe`
- **macOS:** `MultiPlayer-mac.zip`
- **Android:** `MultiPlayer.apk`

---

## Using It

1. Add your music on the **Sources** tab.
2. Find a song on the **Search** tab and drag it onto the play queue.

More: [user guide](docs/usage.md) · [self-update](docs/self-update.md)

---

## Building

MultiPlayer is written in Go and builds into a single binary per platform. FFmpeg
and the other audio libraries are linked statically, so it runs right away, with
almost no dependencies. To build it yourself, see [building](docs/building.md).

---

## License

Licensed under the [GNU General Public License v3.0](LICENSE). Copyright (C)
2026 Claude. Release binaries statically link FFmpeg (LGPL 2.1, built without
GPL parts) and libopus, libogg and opusfile (BSD).

---

## Support

If MultiPlayer plays in your kitchen, you can
[buy me a coffee](https://buymeacoffee.com/claudehohl).
