# How MultiPlayer works

For contributors: how the parts fit together. The pictures show what
happens, the lists hold the rules to keep when you change something. The
reasons, and the bugs behind many of them, stand as comments in the files
named under each section. **Read those before you change that area.**

See also: [building](building.md), [self-update](self-update.md) as a user
sees it, [usage](usage.md) for the interface.

[Overview](#overview) · [Code layout](#code-layout) ·
[Walze](#the-walze-play-queue) · [Playback](#playback-and-the-audio-engine) ·
[Sources](#sources-and-reading-ahead) · [Radio](#internet-radio) ·
[Scanning](#scanning-and-the-database) · [Interface](#the-interface) ·
[Network](#the-network) · [Virtual players](#virtual-players) ·
[Self-update](#self-update-internals) · [Android](#android) ·
[Windows](#windows) · [cgo](#cgo-ffmpeg-and-opus) ·
[Testing](#testing-tools)

## Overview

One Go program with a Fyne interface, the same on a Raspberry Pi, on Linux
and Windows desktops and on Android.

<img src="../media/overview.svg" alt="Sources are scanned in the background into SQLite, and the interface shows the library from there. The player decides what plays, by the Walze. A song goes from its source through the stream, 30 seconds ahead, the decoder and the engine to the speaker. Over the home network, by beacon and HTTP on port 47100, players share music, commands, the plans of virtual players and updates.">

## Code layout

| Path | What it holds |
|---|---|
| `cmd/multiplayer` | Entry point and flags; database path, log output, crash file per platform |
| `cmd/tagbench` | Measures how tag reading scales with parallel readers on a share |
| `internal/db` | SQLite (modernc, pure Go): sources, folders, tracks, Walze, settings, virtual players; the search index |
| `internal/source` | `file://`, `smb://` (go-smb2, no mount), other players, stations: one `FS` interface |
| `internal/stream` | Reads a song ahead from its source, in blocks, with retries |
| `internal/scan` | Background scan per source, mark-and-sweep by generation; copies other players' libraries |
| `internal/audio` | Decoders, silence analysis, the `Engine`, lanes, spinning, internet radio, sound output |
| `internal/queue` | The Walze as plain data, with all its rules, tested |
| `internal/player` | Glue: Walze + engine (`player.go`), loading (`load.go`), saving (`save.go`), sources that cannot keep up (`starve.go`), files from outside the library (`opened.go`) |
| `internal/ui` | Fyne interface |
| `internal/screen` | Backlight and input watching on the Pi panel |
| `internal/mouse` | The grabbed mouse on the Pi |
| `internal/sysmem` | The machine's RAM, to size the Go memory limit |
| `internal/remote` | One instance per database: a second start hands its file to the running player |
| `internal/netapi` | HTTP for other players: info, library, files, state, commands |
| `internal/peer` | Beacon, list of players, steering another player |
| `internal/virtual` | Virtual players: definitions, leader, clock sync, members, arbiter |
| `internal/update` | Self-update between players; the Android app's update check |
| `deploy/pi` | `install.sh`, `build.sh`, systemd unit, `xinitrc` |
| `deploy/desktop` | Menu entry for "Open with", install into `~/.local` |
| `deploy/android` | Manifest template (permission to install updates) |
| `deploy.sh` | Push the sources to a Pi and build there |
| `deps/build.sh` | FFmpeg and libopusfile, static, for every target |
| `tools/` | Build, deploy and release scripts; `sign-update`, `zigcc`, `vtest`, `synccheck` |

## The Walze (play queue)

The Walze (German for "roller") is the play queue: a list of track ids, the
current one, perhaps a spontaneous one, and the repeat flag.

<img src="../media/walze.svg" alt="Played songs roll up and turn grey, the current one is highlighted in the middle. A double tapped song plays one row above the one it interrupts. Dragged songs go next or to the end.">

- It is plain data without audio or interface, so its rules are tested on
  their own.
- What plays cannot be removed.
- The player saves it in the table `walze`.

Code: `queue/walze.go`

## Playback and the audio engine

### One endless streamer

`audio.Engine` is the only streamer the sound card plays, and it never runs
dry. The engine knows only songs that are open and ready, the Walze only
track ids. `internal/player` sits between them.

<img src="../media/fades.svg" alt="A tapped song starts at full volume while the old one fades out under it in 0.5 seconds. After a double tap the interrupted song waits, and fades back in over 4 seconds. When a song ends, the next one begins within the same buffer.">

- **Anything slow stays out of the engine**: opening a file, measuring,
  the network. It happens outside and hands its result in.
- **Loads are numbered** (`playGen`, `nextGen`). One that finishes late drops
  its result.
- **Events of the engine** (`Advanced`, `Resumed`, `Ended`, `Starved`) count
  only if they fit the song the Walze thinks is playing.

Code: `audio/engine.go`, `player/player.go`, `player/load.go`

### Fades

| Constant | Length | Use |
|---|---|---|
| `FadeSwitch` | 500 ms | The old song, under the new one |
| `FadeResume` | 4 s | An interrupted song comes back |
| `FadePause` | 150 ms | Pause and play, just enough not to click |
| `FadeSeek` | 100 ms | A jump within a song |
| `volumeGlide` | 30 ms | A dragged volume slider does not crackle |

### Silence at both ends

<img src="../media/silence.svg" alt="Two songs with silence between them. It is measured in blocks of 10 ms against -50 dBFS, and cut: the second song begins where the first has faded away.">

- The next song is measured while it is preloaded. For a song played at once,
  the start is measured first and the end in the background.
- A changed size or time of the file clears the bounds.

Code: `audio/silence.go`

### Spinning

Hold the next button and the song plays 2x to 10x as fast, higher like a
record.

- `Player.Spin` lapses after 1 s unless renewed; the button renews it every
  300 ms. So a phone that drops off cannot leave a player at 10x.
- On a virtual player only the member pressed spins. When the finger lets go
  it tells the leader where its song is (`seekAt`), and the others follow
  there, crossfaded.
- Previous and radio stations do not spin.

Code: `audio/spin.go`, `ui/spin.go`

### Files opened from outside

`multiplayer file.mp3` or "Open with" plays like a spontaneous song. The file
is in no source: it gets a negative track id that lives only in memory, and
`Save` leaves it out.

Code: `player/opened.go`

### One player per database

A second start hands its file to the running player over a Unix socket named
after the database, and exits. A test instance on another `-db` has a socket
of its own and never talks to the everyday player.

Code: `remote/remote.go`

### Quitting

The player saves, fades out (`audio.Quiet`) and waits until the sound card has
played the fade. On the Pi, systemd must signal the player alone and wait:
if X dies first, it takes the player down mid-note.

Code: `deploy/pi/multiplayer.service`

### Memory

A Pi 3 has about 900 MB, shared with X. `main` sets the Go memory limit to
half the RAM unless `GOMEMLIMIT` is set, or the Pi starts to swap and the
music stutters.

## Sources and reading ahead

### Sources

`source.FS` hides what kind of source it is. Paths inside a source are
slash-separated and relative to its root.

| Kind | URL | Notes |
|---|---|---|
| Folder | `file:///home/me/Music` | |
| SMB share | `smb://host/share/dir` | go-smb2, no mount |
| Other player | `multiplayer://<instance id>` | Over HTTP, see [the network](#the-network) |
| Station | `http(s)://…` | Not read as files, see [radio](#internet-radio) |

- An SMB connection serves one caller at a time: go-smb2 does not survive
  parallel requests. There is a small pool.
- **Every source limits its own waiting** (`stallAfter` 10 s for HTTP,
  `smbStall` 15 s): a read that never returns would stop the retries too.

Code: `source/source.go`, `source/smb.go`, `source/http.go`

### Reading ahead

<img src="../media/ahead.svg" alt="A song in blocks of 256 KB. About 30 seconds ahead of what is heard are in memory, two blocks behind and the end of the file. The share stops answering, the music goes on from memory, and the gap is filled once the share is back.">

- At least 1 MB ahead, at most 32 MB.
- A failed block is tried again after 1 s, with the file opened anew. A
  reader waits 10 s at most; then the song ends, and the next one plays.
- **Once a song is heard, a read waits only 0.5 s** (`stream.AudioPatience`).
  The engine reads under its lock: while it waits, everything is silent.
- beep's `Resampler` takes any short read for the end of the song. Fill every
  buffer (`fillBlock`).

Code: `stream/stream.go`

### Starving and falling back

<img src="../media/starving.svg" alt="Kitchen plays a song from a guest's phone. The guest leaves, and what was read ahead shrinks. Under 10 seconds Kitchen goes back to the song before, and passes over the phone's songs for 30 seconds.">

- It goes back to the song it interrupted, else to the one heard before
  (`prior`), else it pauses.
- The next button passes over a marked source, a tap tries it all the same
  and takes the mark off. Local files are never marked.
- A member of a virtual player ignores the mark: the leader decides.

Code: `player/starve.go`, `source/unreliable.go`

## Internet radio

A station is a source with one track whose path is the URL. A scan needs no
network.

<img src="../media/radio.svg" alt="The network fills a ring of 10 seconds, and the engine reads from it. When the network stalls, the ring runs dry and the engine plays silence. A pause of over a second hangs up; play connects anew and is live.">

- The network never reaches the audio goroutine: `Song.fill` only copies from
  the ring.
- Fetched in Go (playlists, ICY metadata), decoded by FFmpeg.
- Seek, restart, measuring and preloading skip stations.

Code: `audio/live.go`, `audio/icy.go`

## Scanning and the database

### The database

One SQLite file (modernc, pure Go) in WAL mode: readers never wait for the
scanner. Tables: `sources`, `folders`, `tracks`, `walze`, `settings`,
`virtuals`, `virtual_state`. It is in `~/.local/share/multiplayer`
(`$XDG_DATA_HOME`), in `%APPDATA%\multiplayer` on Windows, in the app's
storage on Android; `-db` overrides it.

Code: `db/db.go`

### Scanning

<img src="../media/scan.svg" alt="Pass 43: files found unchanged only get the new number. New and changed ones have their tags read. What is no longer there keeps 42, and is deleted at the end.">

- A folder that cannot be listed fails the scan, so that a share dropping out
  halfway loses nothing.
- **2 tag readers, not more** (`tagReaders`): 4 made the music falter on a
  Pi 3. `cmd/tagbench` measures it.
- A tag reader sees only the first 4 MB and the last 256 KB of a file. Tag
  libraries believe the sizes a file claims.
- **Never call `Start` or `Stop` on the interface's goroutine**: they wait for
  files being read, and a share that does not answer froze the screen.

Code: `scan/scan.go`, `scan/tagwindow.go`, `db/scan.go`

### Search

The search runs over an index in memory and stops at 200 matches. Over the
tables, every letter typed took a Pi 3 a second and made the music stutter.

Code: `db/search.go`

## The interface

Tabs Playing, Search and Sources, with the volume beside them.

### Steering another player

The interface talks to a `ui.Controller`: the own `*player.Player`, or a
`peer.Remote`. Steering another player swaps `u.player`. `u.local` always is
this one.

- **Button callbacks are closures, not method values**, or they keep the
  player they were built with.
- After three failed reconnects the interface falls back to the own player.
- It follows what is heard here (`UI.heard`). A virtual player that pauses
  stays on screen until something else is heard. Another single player chosen
  by hand stays, whatever is heard here.

Code: `ui/steer.go`, `peer/remote.go`

### Sizes and threads

- **A new hard-coded size needs `* zoom`**: 0.6 on Android, where Fyne ignores
  `FYNE_SCALE`, 1 elsewhere.
- **Use `do`, not `fyne.Do`**, for every widget change from another goroutine.
  On a phone, `fyne.Do` before the app's loop runs crashed the app.
- A crash leaves `crash.txt` next to the database; the next start logs it.

Code: `ui/zoom*.go`, `ui/do.go`, `cmd/multiplayer/crash.go`

### Fyne pitfalls met here

- `widget.List` puts the theme's **padding** between rows, not the separator
  thickness. Use `listPitch()`.
- `DoubleTappable` delays `Tapped` by 300 ms. So folder rows and song rows are
  different types.
- The driver hands a drag to the innermost `Draggable`. Library rows forward
  vertical drags to their list by hand; of the Walze rows only the grip is
  draggable.
- Every scroll container goes through `newScrollFlick`, lists through
  `newListFlick`, pop-ups too. On the Pi a touch arrives as a mouse, and a bare
  `container.Scroll` moves only by its thin bar.
- On lift, Fyne's touch driver coasts by itself. `flick` has to end that
  before it coasts on its own.
- The window is never smaller than its content's `MinSize`. On the Pi's
  800x480 a page may ask for 427 in height, or the tab row is cut off.
  `TestPlayingFitsThePi` checks it.
- A drag from one widget to another goes over `dragLayer`; Fyne has none.

Code: `ui/flick.go`, `ui/dnd.go`, `ui/tabs.go`, `ui/walze.go`

### Keyboard

- Desktop: an invisible key catcher holds the focus (space, Tab, arrows).
- Pi: an on-screen keyboard of our own.
- Phone: neither. A widget in focus brings up the system's keyboard.

Code: `ui/keys.go`, `ui/keyboard.go`

### The Pi panel

- **Backlight** (`-blank-after`): only the light goes off, X keeps running. A
  black sheet over the interface takes the tap that wakes it.
- **Mouse** (`-grab-mouse`): read from the kernel and taken away from X, for
  Fyne sees a finger as a left click too.
- A screenshot needs no tool there: python3 with ctypes on libX11 (`XGetImage`
  of `:0`) over ssh.

Code: `internal/screen`, `ui/blank.go`, `internal/mouse`

## The network

<img src="../media/discovery.svg" alt="Every player sends a beacon every 5 seconds. A player found is asked on its port, then its songs can be played and it can be steered. A beacon late by 7 seconds gets its sender asked directly. After 15 seconds without beacon or answer it is offline.">

### Identity and the HTTP server

Every player has a random instance id and a name (the host name until set).
Its HTTP server listens on port 47100, or on a free one, which the beacon
names. It is open to the home network on purpose: no key, no pairing. It
refuses addresses outside the private ranges, and requests with an `Origin`
header, which only web pages send.

| Endpoint | Purpose |
|---|---|
| `GET /api/info` | Who the player is |
| `GET /api/library` | Its library, with an ETag |
| `GET, HEAD /api/file?s=&p=` | One song, by range requests |
| `GET /api/state` | The whole state, once |
| `GET /api/events` | The whole state after every change, as server-sent events |
| `POST /api/control` | A command |
| `GET /api/virtuals` | Virtual player definitions |
| `GET /api/virtual/clock` | The clock, if UDP fails |
| `GET /api/virtual/{id}/events`, `POST …/control` | A virtual player's state and commands (leader only) |
| `GET /api/virtual/{id}/member` | How this member stands, for debugging |
| `GET /api/update`, `/api/update.sig` | The program offered as an update, and its signature |
| `GET /api/debug/net` | What the discovery sees |
| `GET /api/debug/stacks`, `/api/debug/log` | Every goroutine's stack; the end of the log (Windows) |

Code: `netapi/server.go`, `netapi/control.go`

### Discovery

- **Asking is telling:** a request to `/api/info` carries the asking player's
  own beacon, so both know each other.
- Where multicast does not get through, a player is found by its address
  (setting `peer_addrs`), where it was last (`peer_last`), or as the gateway:
  in a phone's hotspot, that is the phone.
- The gateway is never asked on a timer. At home it is a router.
- Some firewalls drop multicast until UDP 47100 is open.
- **Test instances need `-multicast=false`**, or the players of the house find
  them and add them as sources.

Code: `peer/beacon.go`, `peer/network.go`, `peer/registry.go`, `peer/gateway.go`

### Reachability

A beacon gets through a firewall that blocks TCP. So a player whose port does
not answer is `Unreachable`: grey, and asked again every 5 s.

### Copying another player's library

Another player is a source `multiplayer://<id>`. Its library, only its own
folders and shares, is copied into the database.

- A copied path is `<owner's source id>/<path there>`. That pair is also the
  song's key on the network (`db.Key`).
- **A track id is only good until songs are removed**: SQLite gives it to a new
  song. Whoever keeps ids watches `db.Removals`.
- **Only own sources may change `db.LibraryVersion`** (the ETag), or two players
  fetch from each other for ever.
- A new version heard during a copy uses `scan.Again`, not `Start`, or the copy
  never ends.

Code: `scan/peer.go`, `db/net.go`

### Reading another player's song

By range requests from `/api/file` (`source.HTTPFile`), read ahead like any
other. The owner serves only songs of its library. Songs of a player that is
offline are skipped.

### Steering

- A command carries the `rev` of the Walze it was made for. A stale one gets
  409.
- Commands go out one after the other: sent at once, they overtook each other
  on a slow WLAN. One that waited over 5 s is dropped.

Code: `peer/remote.go`

## Virtual players

A virtual player has members and a Walze of its own. Every member plays its
songs at the same moment.

<img src="../media/sync.svg" alt="The leader turns a press into a plan: which song from when, by its clock. Every member measures the leader's clock with 8 questions every 2 seconds; the quickest answer counts. A song a little off is played up to 0.2 % faster or slower, one over 30 ms off jumps, crossfaded.">

### Definitions

Name and members (`virtual.Def`) are kept on every player that hears of them.
The higher `Ver` wins, then the larger `By`. Deleting leaves a `Deleted`
definition behind, so that the deletion spreads.

Code: `virtual/def.go`, `virtual/defs.go`

### The leader

<img src="../media/leader.svg" alt="Kitchen leads in term 4 and is cut off. After 15 seconds Laptop takes over in term 5, and the music never stops. Back again, Kitchen follows. A phone that led alone in term 6 gives way too, because it is a phone.">

- `pickLeader`: not a phone, then the highest term, then the smallest id.
- A player leads only 6 s after its start (`grace`). After having been frozen
  for over 5 s it hands on what it led.
- `GET /api/virtual/{id}/member` shows how a member stands.

Code: `virtual/leading.go`, `virtual/takeover.go`, `virtual/service.go`

### Plans

- A plan (`netapi.Virtual`) is a list of stretches (`Seg`) with their times in
  the leader's clock.
- It takes effect a little ahead, plus the largest latency of a member: 250 ms
  for a pause, 800 ms for a song to load, 1 s for the first song.
- `Chosen` counts the presses that choose: play from pause, play now, jump,
  next, previous, seek, test sound.
- The event stream ends when the leading ends. Kept open, the members played a
  stopped leader's plan for ever.

Code: `virtual/leader.go`, `virtual/plan.go`, `virtual/buttons.go`

### Starving and offline owners

A member that starves tells the leader. The leader falls back only if **at
least half of the members playing the song** say so: one alone is that
member's problem. A song whose owner is offline falls back too.

### The clock

- Like NTP, over UDP on the HTTP port, over HTTP if that fails. A line through
  2 minutes of bursts gives offset and drift.
- The beacon's socket holds UDP 47100, so it answers clock packets as well
  (`HandleUDP`).
- `-clock-skew` and `-clock-drift` fake an offset, to test on one machine.

Code: `virtual/clock.go`

### Members

- A member loads the songs itself and hands the plan to its engine as an
  `audio.Lane`.
- While a new leader's clock is measured, the old plan plays on by the old
  clock (`handover`).
- Handing over a plan and taking the speakers away share a lock (`pushMu`), or
  a late plan sounds on.

Code: `virtual/member.go`

### The lane

- The engine knows when each sample will be heard. The output's 150 ms and the
  member's latency are counted in.
- A stretch that begins over 50 ms late fades in.
- A short jump forward (up to 3 s) decodes and drops instead of seeking: a
  seek may read megabytes over the network, under the engine's lock.
- The gain is the virtual player's volume times the member's, apart from the
  player's own volume.

Code: `audio/lane.go`

### The arbiter

<img src="../media/arbiter.svg" alt="A list of what was chosen last: the own Walze and two virtual players. The speakers play the first entry that sounds. When it stops, the next one that sounds comes back.">

- The list is the setting `virtual_order`, with the own Walze as `-`.
- Only the presses that `Chosen` counts put an entry on top. Volume and changes
  to the Walze do not.
- The own Walze comes back only if it played when it was held.

Code: `virtual/arbiter.go`

## Self-update internals

On by default on Linux and Windows. There is no server and no polling: the
beacon says which signed program a player has.

<img src="../media/update.svg" alt="A new signed build is put on one Pi by hand. The beacon offers it, the next Pi fetches it, checks the signature and starts it once, and passes it on before installing it. After 5 minutes of quiet it is installed on trial. If it crashes three times, the fourth start puts the old one back.">

### Offering

- Offered is the newest signed program **on disk**, not the running one, for
  its own system (`arch@version`). A build put into `~/go/bin` is offered
  without a restart.
- Versions are build stamps and compare as text. `dev` takes no part.
- 2 downloads at once; one more gets 503.

### Fetching

- **Ask every player that offers it, in random order**, and wait a random
  while when all are busy. Queueing at the first one heard of made the spread
  linear instead of doubling.
- A program that does not answer `-version` is not installed.

### Installing

- Under `.deploy.lock`, which the deploy scripts take too.
- **Desktop:** the file is swapped at once and used from the next start.
- **Windows:** a running exe cannot be overwritten, only renamed. It goes aside
  as `.MultiPlayer.exe.old`.
- **Pi** (`-update-when-quiet`): after 5 min without music here or on a virtual
  player. The trial is counted by `deploy/pi/xinitrc`.
- A folder the user may not write to takes no updates.

### Signing

- Ed25519 over version, system and SHA-256: an old program cannot be passed
  off as new.
- The private key is **never in the repository**. `sign-update` reads it from
  `-key`, `$MP_UPDATE_KEY` or `multiplayer/update.key` in the user's config
  folder. A lost key means redeploying every player by hand.
- The build scripts link the public half in. Without it, or without a version
  stamp, self-update is off.

Code: `update/self.go`, `update/selfupdate.go`, `update/swap_windows.go`,
`deploy/pi/xinitrc`, `tools/sign-update`

## Android

Built by `tools/build-android.sh`, see [building](building.md).

- **Updates** come from the latest GitHub release, at most hourly, as an APK.
- **Sound** goes to AAudio directly: through oto it stuttered.
- **`ui.App` before the database**: only the app knows its storage. It is made
  once, on first use.
- **Reading `/sdcard/Music`** needs a permission asked for at run time.
- Go counts Android as `linux`: `internal/mouse` and `internal/screen` are built
  in and stay off.
- The log is in logcat: `adb logcat -s multiplayer`.

Code: `update/update.go`, `audio/output_android.go`, the `*_android.go` in
`cmd/multiplayer`, `deploy/android`

## Windows

- The exe has no console. The log is `multiplayer.log` next to the database;
  `/api/debug/log` and `/api/debug/stacks` serve it over the network.
- There is no backlight to switch, so blanking stays off.

Code: `cmd/multiplayer/logout_windows.go`

## cgo: FFmpeg and Opus

| Decoder | Formats |
|---|---|
| beep (Go) | MP3, FLAC, WAV |
| libopusfile | Opus |
| FFmpeg | M4A, MP4, AAC, ALAC, APE, WMA, MPC, Ogg; every radio station |

- Both C libraries read through callbacks (`cio.go`) from the song's stream.
- A new format is one entry in `decoders` (`audio/decode.go`). For FFmpeg, add
  its demuxer and decoder to `FFMPEG_FEATURES` in `deps/build.sh`.
- **Ogg does not use beep's Vorbis decoder**: its seek reads the file from the
  start, over the network and under the engine's lock.
- Only GL, X11, ALSA and Wayland are linked dynamically; check with `ldd`.
- Build for the Pi with `-tags gles`.

Code: `audio/ffmpeg.go`, `audio/opus.go`

## Testing tools

- `tools/vtest DIR MUSIC` makes the databases of three test players, all in the
  virtual player "Party".
- `-record FILE.wav` writes the engine's output instead of playing it.
  `tools/synccheck A.wav B.wav …` prints how far such recordings are apart.
- Freeze a test player with `kill -STOP`, thaw it with `-CONT`.
- `TestPlayingFitsThePi` checks the Playing tab against 800x480.
- See also
  [building: testing several players](building.md#testing-several-players-on-one-machine).
