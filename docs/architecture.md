# How MultiPlayer works

This guide shows how the parts fit together.

See also: [building](building.md), [self-update](self-update.md) for users, and
[usage](usage.md) for the interface.

[Overview](#overview) · [Library](#the-library) · [Playback](#playback) ·
[Network](#the-network) · [Virtual players](#virtual-players) ·
[Interface](#the-interface) · [Process](#the-process) ·
[Self-update](#self-update-internals) · [Platforms](#platforms) ·
[Code layout](#code-layout)

## Overview

MultiPlayer has three parts:

- **Library:** A scan finds the songs in your sources and writes them into a
  database.
- **Playback:** The Walze is the play queue.
- **Network:** The players find each other, share their songs and play in sync.

<img src="../media/overview.svg" alt="A scan in the background reads the sources into SQLite. The interface shows the library from there. The player uses the Walze to decide what plays. A song goes from its source through the stream, 30 seconds ahead, the decoder and the engine to the speaker. Players share music, commands, the plans of virtual players and updates over the home network, by beacon and HTTP on port 47100.">

## The library

### Sources

`source.FS` hides the kind of the source. Paths inside a source use slashes and
are relative to its root.

| Kind | URL | Notes |
|---|---|---|
| Folder | `file:///home/me/Music` | |
| SMB share | `smb://host/share/dir` | go-smb2, no mount |
| Other player | `multiplayer://<instance id>` | Over HTTP, see [the network](#the-network) |
| Station | `http(s)://…` | Not read as files, see [radio](#internet-radio) |

- An SMB connection serves one caller at a time, because go-smb2 does not
  survive parallel requests. There is a small pool of connections.
- Every source limits its own wait time (`stallAfter` 10 s for HTTP,
  `smbStall` 15 s). A read that never returns also stops the retries.

Code: `source/source.go`, `source/smb.go`, `source/http.go`

### Scanning

<img src="../media/scan.svg" alt="This is pass 43. Files that did not change get only the new number. The scan reads the tags of new and changed files. Files that are gone keep 42, and the scan deletes them at the end.">

- If the scan cannot list a folder, the whole scan fails. Thus a share that
  drops out halfway loses nothing.
- Two readers read the tags at the same time (`tagReaders`). More readers are
  faster, but they disturb the music on a Pi 3. `cmd/tagbench` measures this.
- A tag reader sees only the first 4 MB and the last 1 MB of a file. The
  reason is that tag libraries believe the sizes in a file.
- Never call `Start` or `Stop` on the goroutine of the interface. They wait
  for files that a reader still reads. A slow share would freeze the screen.

Code: `scan/scan.go`, `scan/tagwindow.go`, `db/scan.go`

### The database

The database is one SQLite file (modernc, pure Go) in WAL mode. Thus readers
never wait for the scanner.

- The tables are `sources`, `folders`, `tracks`, `waves`, `walze`, `settings`,
  `virtuals` and `virtual_state`.
- On Linux, the file is in `~/.local/share/multiplayer` (`$XDG_DATA_HOME`).
- On Windows, it is in `%APPDATA%\multiplayer`.
- On macOS, it is in `~/Library/Application Support/multiplayer`.
- On Android, it is in the storage of the app.
- `-db` sets another path.

Code: `db/db.go`, `cmd/multiplayer/dbpath.go`

### Search

The search runs in memory and not in the database. Thus it is fast on a Pi 3 and
does not disturb the music. It stops at 200 matches.

The same song can be on this player and on other players. Thus the index sorts
by artist and album, and then puts the songs of this player first. The songs of
each other player stay together.

Each song in the results has a tag with the name of its device (`UI.device`):

- For a folder, this is the name of this player.
- For a share, this is the host of the share.
- For the music of another player, this is the name of that player. This is also
  true for a share of that player, because the song comes through it.
- A radio station has no tag.

If the library has no music of other players, there are no tags.

Code: `db/search.go`, `ui/network.go`, `ui/widgets.go` (`rowLook`)

## Playback

### The Walze (play queue)

The Walze (German for "roller") is the play queue. It contains a list of track
ids, the current track and the repeat flag. It can also contain one spontaneous
track.

<img src="../media/walze.svg" alt="Played songs roll up and turn grey. The current song is highlighted in the middle. A double tapped song plays one row above the song that it interrupts. Dragged songs go next or to the end.">

- The Walze is plain data without audio or interface. Thus the tests can check
  its rules alone.
- You cannot remove the song that plays.
- The player saves the Walze in the table `walze`.

Code: `queue/walze.go`

### One endless streamer

`audio.Engine` is the only streamer that the sound card plays. It never runs
dry. The engine knows only songs that are open and ready. The Walze knows only
track ids. `internal/player` connects the two.

<img src="../media/fades.svg" alt="A tapped song starts at full volume while the old song fades out under it in 0.5 seconds. After a double tap, the interrupted song waits. Then it fades back in over 4 seconds. When a song ends, the next song begins within the same buffer.">

- Keep everything slow out of the engine. Examples are the opening of a
  file, the measurement and the network. Do this work outside, and give only the
  result to the engine.
- Each load has a number (`playGen`, `nextGen`). If a load finishes too
  late, it drops its result.
- The engine sends events (`Advanced`, `Resumed`, `Ended`, `Starved`). An
  event counts only if it fits the song that plays according to the Walze.

Code: `audio/engine.go`, `player/player.go`, `player/load.go`

### Reading ahead

<img src="../media/ahead.svg" alt="A song consists of blocks of 256 KB. The memory holds about 30 seconds ahead of the current position, two blocks behind it and the end of the file. The share stops answering, and the music goes on from memory. When the share is back, the player fills the gap.">

- The stream reads at least 1 MB and at most 32 MB ahead.
- If a block fails, the stream opens the file again and tries again after 1 s.
- A reader waits 10 s at most. Then the song ends and the next song plays.
- When you hear a song, a read waits only 0.5 s (`stream.AudioPatience`). The
  engine reads under its lock. While it waits, everything is silent.
- Fill every buffer (`fillBlock`). beep's `Resampler` takes any short read for
  the end of the song.

Code: `stream/stream.go`

### Starving and falling back

<img src="../media/starving.svg" alt="Kitchen plays a song from a guest's phone. The guest leaves, and the part that is read ahead shrinks. Under 10 seconds, Kitchen goes back to the song before. It skips the songs of the phone for 30 seconds.">

- The player goes back to the song that it interrupted. If there is none, it
  goes back to the song before (`prior`). If there is none, it pauses.
- The player marks the source that failed. It never marks local files.
- The next button skips a marked source. If you tap a song of this source, the
  player tries the song and removes the mark.
- A member of a virtual player ignores the mark, because the leader decides.

Code: `player/starve.go`, `source/unreliable.go`

### Fades

| Constant | Length | Use |
|---|---|---|
| `FadeSwitch` | 500 ms | The old song fades out under the new song. |
| `FadeResume` | 4 s | An interrupted song comes back. |
| `FadePause` | 150 ms | Pause and play. It is just long enough to prevent a click. |
| `FadeSeek` | 100 ms | A jump within a song |
| `volumeGlide` | 30 ms | It prevents crackle when you drag the volume slider. |

### Silence at both ends

<img src="../media/silence.svg" alt="There is silence between two songs. The player measures it in blocks of 10 ms against -50 dBFS, and cuts it. The second song begins where the first song has faded away.">

- The player measures the next song while it preloads this song.
- If you play a song at once, the player measures the start first. It measures
  the end in the background.
- If the size or the time of the file changes, the player clears the bounds.

Code: `audio/silence.go`

### The waveform

The bar of the Playing tab shows how loud the song is at each point. The owner of
the song makes this waveform once and keeps it in the database. Other players ask
the owner for it. Thus the song does not go over the WLAN one more time.

Code: `audio/wave.go`, `player/wave.go`, `ui/bar.go` (`setWave`)

### Spinning

Hold the next button, and the song plays 2 to 10 times as fast. The pitch rises,
as on a record. On a virtual player, only the member with the button spins. When
you release the button, the other members follow to the new position.

Code: `audio/spin.go`, `ui/spin.go`

### Internet radio

A station is a source with one track. The path of this track is the URL. A scan
of a station does not need the network.

<img src="../media/radio.svg" alt="The network fills a ring of 10 seconds, and the engine reads from it. When the network stalls, the ring runs dry and the engine plays silence. After a pause of more than a second, the player disconnects. When you press play, it connects again and is live.">

- The network never touches the audio goroutine. `Song.fill` only copies from
  the ring.
- Go code fetches the stream (playlists, ICY metadata). FFmpeg decodes it.
- Seek, restart, measurement and preload skip stations.

Code: `audio/live.go`, `audio/icy.go`

### Decoders

| Decoder | Formats |
|---|---|
| beep (Go) | MP3, FLAC, WAV |
| libopusfile | Opus |
| FFmpeg | M4A, M4B, MP4, AAC, ALAC, AIFF, APE, WMA, MPC, TTA, Ogg, WebM, MKA; every radio station |

- Both C libraries read the stream of the song through callbacks (`cio.go`).
- To add a format, add one entry to `decoders` (`audio/decode.go`). For FFmpeg,
  also add the demuxer and the decoder to `FFMPEG_FEATURES` in `deps/build.sh`.
- Do not use beep's Vorbis decoder for Ogg. Its seek reads the file from the
  start, over the network and under the lock of the engine.
- The system supplies only glibc, GL, X11, ALSA and Wayland. All other libraries
  must be in the program.

Code: `audio/ffmpeg.go`, `audio/opus.go`

## The network

### Discovery

<img src="../media/discovery.svg" alt="Every player sends a beacon every 5 seconds. A player that finds another asks it on its port. Then it can play its songs and steer it. After 7 seconds without a beacon, the player asks the sender directly. After 15 seconds without beacon or answer, the sender is offline.">

- To ask is to tell. A request to `/api/info` carries the beacon of the player
  that asks. Thus both players know each other.
- If multicast does not get through, a player finds another player in three ways:
  - by its address (setting `peer_addrs`)
  - at its last address (`peer_last`)
  - as the gateway. In the hotspot of a phone, the gateway is the phone.
- No timer asks the gateway, because at home it is a router.
- Some firewalls drop multicast until UDP 47100 is open.

Code: `peer/beacon.go`, `peer/network.go`, `peer/registry.go`, `peer/gateway.go`

### Identity and the HTTP server

Every player has a random instance id and a name. The name is the host name until
you set another one. The HTTP server of the player listens on port 47100. If this
port is not free, the server uses another one, and the beacon names it.

The server is open to the home network on purpose. There is no key and no
pairing. The server refuses these requests:

- requests from addresses outside the private ranges
- requests with an `Origin` header, because only web pages send it

| Endpoint | Purpose |
|---|---|
| `GET /api/info` | Who the player is |
| `GET /api/library` | Its library, with an ETag |
| `GET, HEAD /api/file?s=&p=` | One song, by range requests |
| `GET /api/wave?s=&p=` | The waveform of one song. The answer can take a minute. |
| `GET /api/state` | The whole state, once |
| `GET /api/events` | The whole state after every change, as server-sent events |
| `POST /api/control` | A command |
| `GET /api/virtuals` | Virtual player definitions |
| `GET /api/virtual/clock` | The clock, if UDP fails |
| `GET /api/virtual/{id}/events`, `POST …/control` | A virtual player's state and commands (leader only) |
| `GET /api/virtual/{id}/member` | How this member stands, for debugging |
| `GET /api/update`, `/api/update.sig` | The program offered as an update, and its signature |
| `GET /api/debug/net` | What the discovery sees |
| `GET /api/debug/stacks`, `/api/debug/log` | Every goroutine's stack; the end of the log (Windows and macOS) |

Code: `netapi/server.go`, `netapi/control.go`

### Reachability

A beacon gets through a firewall that blocks TCP. If the port of a player does
not answer, the player is `Unreachable`. It is grey, and the others ask it again
every 5 s.

### Copying another player's library

For the scan, another player is a source like a folder. The scan fetches the list
of its songs and writes it into the database. Thus you can search and browse this
music like your own. The files stay with their owner until you play them.

- A player lists only the music of its own folders and shares. It does not pass on
  what it copied from others.
- If the list did not change, the scan copies nothing (ETag).
- If the owner is offline, its songs stay in the list, but grey.

Code: `scan/peer.go`, `db/net.go`

### Reading another player's song

A player reads the song with range requests from `/api/file`
(`source.HTTPFile`). It reads ahead as with any other source. The owner serves
only songs of its library. If the owner is offline, the player skips its songs.

### Steering another player

The interface talks to a `ui.Controller`. This is the own `*player.Player` or a
`peer.Remote`. When you steer another player, the interface swaps `u.player`.
`u.local` is always this player.

When you press a button, your player sends a command to the player that you steer.
The commands go out one after the other. Thus they arrive in the correct order. If
a command waits for more than 5 s, the player drops it: an old press must not have
an effect later.

Two people can change the same Walze at the same time. Thus a command for a row
also says which version of the Walze it means. The other player refuses an old
version.

The interface follows what you hear on this player. If you choose another single
player by hand, it stays on the screen. After three failed reconnects, the
interface goes back to the own player.

Code: `ui/steer.go`, `peer/remote.go`

## Virtual players

A virtual player has members and its own Walze. All members play its songs at the
same moment.

<img src="../media/sync.svg" alt="The leader turns a press into a plan. The plan says which song plays from when, by the clock of the leader. Every member measures this clock with 8 questions every 2 seconds. Only the quickest answer counts. If a song is a little off, the member plays it up to 0.2 % faster or slower. If it is more than 30 ms off, the member jumps with a crossfade.">

### Definitions

A definition (`virtual.Def`) contains the name and the members. Every player that
hears of a definition keeps it. The definition with the higher `Ver` wins. If
`Ver` is equal, the larger `By` wins. When you delete a virtual player, a
`Deleted` definition stays. Thus the deletion spreads.

Code: `virtual/def.go`, `virtual/defs.go`

### The leader

<img src="../media/leader.svg" alt="Kitchen leads in term 4 and loses the connection. After 15 seconds, Laptop takes over in term 5, and the music never stops. When Kitchen is back, it follows. A phone that led alone in term 6 also gives way, because it is a phone.">

- `pickLeader` compares the members in this order:
  1. A member that leads already wins.
  2. A member that is not a phone wins.
  3. Among members that lead, the highest term wins.
  4. The smallest id wins.
- A player leads only 6 s after its start (`grace`). If a player was frozen for
  more than 5 s, it hands on what it led.
- `GET /api/virtual/{id}/member` shows the state of a member.

Code: `virtual/leading.go`, `virtual/takeover.go`, `virtual/service.go`

### Plans

The leader does not send music. It sends a plan: which song plays from when, by the
clock of the leader. Each press changes the plan. A change starts a little in the
future, so that every member has time to load the song.

Code: `virtual/leader.go`, `virtual/plan.go`, `virtual/buttons.go`

### The clock

- The clock sync works like NTP. It uses UDP on the HTTP port. If UDP fails, it
  uses HTTP.
- A line through 2 minutes of bursts gives the offset and the drift.
- The socket of the beacon holds UDP 47100. Thus it also answers clock packets
  (`HandleUDP`).

Code: `virtual/clock.go`

### Members

Each member loads the songs itself and gives the plan to its engine. If another
player becomes the leader, the member plays the old plan until it knows the clock
of the new leader. Thus the music does not stop.

Code: `virtual/member.go`

### The lane

The lane is the plan inside the engine. The engine knows when you will hear each
sample. This includes the delay of the sound output and the latency that you set
for a speaker. Thus every member can start a song at the same moment and correct
small errors.

The volume of the virtual player and the volume of the member are multiplied. The
own volume of the player does not change.

Code: `audio/lane.go`

### Starving and offline owners

If one member gets a song too slowly, the others play on. If at least half of the
members starve, the leader goes back to the song before, or pauses if there is
none. It does the same if the owner of the song is offline.

Code: `virtual/plan.go`

### The arbiter

<img src="../media/arbiter.svg" alt="The arbiter has a list of what you chose last: the own Walze and two virtual players. The speakers play the first entry that sounds. When it stops, the next entry that sounds comes back.">

- The list is the setting `virtual_order`. The own Walze is `-` in this list.
- Only a press that starts or chooses a song puts an entry on top. The volume and
  changes to the Walze do not.
- The own Walze comes back only if it played when the arbiter held it.

Code: `virtual/arbiter.go`

## The interface

The interface has the tabs Playing, Search and Sources. The volume is beside
them.

### Sizes and threads

- Multiply each new hard-coded size by `zoom`. It is 0.6 on Android, because
  Fyne ignores `FYNE_SCALE` there. It is 1 on all other systems.
- `kitchenSize` returns sizes without `zoom`. The theme multiplies them. A
  size that already contains `zoom` becomes too small on a phone.
- Use `do`, not `fyne.Do`, for every widget change from another goroutine. On
  a phone, `fyne.Do` is not safe before the loop of the app runs.
- After a crash, `crash.txt` is next to the database. The next start logs it.
- Use closures for button callbacks, not method values. A method value keeps
  the player that existed when the button was made.

Code: `ui/zoom*.go`, `ui/do.go`, `cmd/multiplayer/crash.go`

### Keyboard

- Desktop: an invisible key catcher holds the focus (space, Tab, arrows).
- Pi: the player has its own on-screen keyboard. Only `-fullscreen` turns it on.
  Show it with `keyboard.show`, not with `root.Show`.
- Phone: the player uses neither of them. A widget in focus opens the keyboard
  of the system.
- Pages over the window: Enter is the main button and Escape is Cancel. Give both
  to `fullPopUp`. Make the fields with `formEntry`. A page keeps the keys away
  from the library behind it.
- Media keys: Fyne does not know them. On Linux, the player announces itself to
  the desktop over D-Bus (MPRIS), and the desktop hands it the keys. On Windows,
  it takes them as hot keys (`RegisterHotKey`).

Code: `ui/keys.go`, `ui/keyboard.go`, `ui/page.go`, `ui/media.go`,
`internal/mediakeys`

### Fyne pitfalls met here

| To do this | Use | Because |
|---|---|---|
| Calculate the distance between list rows | `listPitch()` | It must be a whole number, or the list jumps |
| Put labels close below each other | `lines` | A label has a margin on all sides |
| Scroll a page or a list | `newScrollFlick`, `newListFlick` | On the Pi, a touch arrives as a mouse |
| Open a page | `fullPopUp` | A pop-up does not grow with the window |
| Show an object that was hidden | `showIn` | `Show` alone does not always redraw it |
| Drag from one widget to another | `dragLayer` | Fyne has no such drag |

- `DoubleTappable` delays `Tapped` by 300 ms.
- A drag goes to the innermost `Draggable` below the pointer, not to the widget
  that you pressed (`bar.press`).
- On the Pi, a page can be 427 high at most. If it is higher, the window cuts off
  the tab row.

Code: `ui/flick.go`, `ui/dnd.go`, `ui/widgets.go`, `ui/ui.go`

## The process

### Files opened from outside

`multiplayer file.mp3` or "Open with" plays a file like a spontaneous song. The
file is in no source. Thus it gets a negative track id, which exists only in
memory. `Save` leaves this file out.

Code: `player/opened.go`

### One player per database

A second start gives its file to the running player and exits. It uses a Unix
socket with a name that comes from the database. A test instance with another
`-db` has its own socket. Thus it never talks to the everyday player.

Code: `remote/remote.go`

### Quitting

The player does these steps when it quits:

1. It saves.
2. It fades out (`audio.Quiet`).
3. It waits until the sound card has played the fade.

On the Pi, systemd must send the signal only to the player, and must wait. If X
stops first, the player stops with it in the middle of a note.

Code: `deploy/pi/multiplayer.service`

### Memory

A Pi 3 has about 900 MB, and X uses a part of it. `main` sets the Go memory
limit to half the RAM, unless `GOMEMLIMIT` is set. Without this limit, the Pi
starts to swap and the music stutters.

## Self-update internals

The self-update is on by default on Linux and Windows. It is off on macOS (see
[macOS](#macos)). There is no server and no polling. The beacon says which signed program a player has.

<img src="../media/update.svg" alt="You put a new signed build on one Pi by hand. The beacon offers it. The next Pi fetches it, checks the signature and starts it once. It passes the build on before it installs it. After 5 minutes of quiet, it installs the build on trial. If the build crashes three times, the fourth start puts the old one back.">

### Offering

- A player offers the newest signed program on disk for its own system
  (`arch@version`). This is not always the program that runs. If you put a build
  into `~/go/bin`, the player offers it without a restart.
- Versions are build stamps. The players compare them as text. `dev` does not
  take part.
- A player serves 2 downloads at once. One more gets 503.

### Fetching

- A player asks every player that offers the program, in random order. If all are
  busy, it waits for a random time. Thus the load spreads over all players.
- If a program does not answer `-version`, the player does not install it.

### Installing

- The player installs under `.deploy.lock`. The deploy scripts take the same
  lock.
- **Desktop:** The player swaps the file at once and uses it from the next start.
- **Windows:** A player cannot overwrite a program that runs. It can only rename
  it, to `.MultiPlayer.exe.old`.
- **Pi** (`-update-when-quiet`): The player waits for 5 minutes without music, here
  or on a virtual player. `deploy/pi/xinitrc` counts the starts of the trial.
- If the user cannot write to the folder, the player takes no updates.

### Signing

- The Ed25519 signature covers version, system and SHA-256. Thus nobody can
  present an old program as a new one.
- The build scripts link the public half into the program. Without it, or without
  a version stamp, the self-update is off.

Code: `update/self.go`, `update/selfupdate.go`, `update/swap_windows.go`,
`deploy/pi/xinitrc`, `tools/sign-update`

## Platforms

### The Pi panel

- **Backlight** (`-blank-after`): Only the light goes off. X continues to run. A
  black sheet over the interface takes the tap that wakes the display.
- **Mouse** (`-grab-mouse`): The player reads the mouse from the kernel and takes
  it away from X. The reason is that Fyne also sees a finger as a left click.

Code: `internal/screen`, `ui/blank.go`, `internal/mouse`

### Android

`tools/build-android.sh` builds the app (see [building](building.md)).

- Updates come from the latest GitHub release as an APK. The app looks for
  them once an hour at most.
- Sound goes to AAudio directly. If AAudio is not available, it goes through oto.
- Call `ui.App` before you open the database. Only the app knows its storage.
  The first use makes the app, and only once.
- To read `/sdcard/Music`, the app must ask for a permission at run time.
- The log is `multiplayer.log` next to the database, as on Windows. It also shows
  when Android froze the app and when the audio output hangs.
- Go counts Android as `linux`. Thus the app contains `internal/mouse` and
  `internal/screen`, but they stay off.

Code: `update/update.go`, `audio/output_android.go`, `audio/outwatch.go`, the `*_android.go` in
`cmd/multiplayer`, `deploy/android`

### Windows

- The program has no console. The log is `multiplayer.log` next to the database.
  `/api/debug/log` serves the log over the network. `/api/debug/stacks` serves the
  stacks.
- Windows has no backlight that the player can switch. Thus the display stays on.

Code: `cmd/multiplayer/logout_file.go`

### macOS

Nothing may change inside `MultiPlayer.app`. A change breaks its signature,
and Apple Silicon then does not start it. Thus the database and the log are in
`~/Library/Application Support/multiplayer`, and there is no self-update.

To build the app, see [building](building.md#macos-app).

Code: `tools/build-mac.sh`, `cmd/multiplayer/dbpath.go`,
`cmd/multiplayer/logout_file.go`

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
| `internal/mediakeys` | The media keys of the keyboard, on Linux and Windows |
| `internal/sysmem` | The machine's RAM, to size the Go memory limit |
| `internal/remote` | One instance per database: a second start hands its file to the running player |
| `internal/netapi` | HTTP for other players: info, library, files, state, commands |
| `internal/peer` | Beacon, list of players, steering another player |
| `internal/virtual` | Virtual players: definitions, leader, clock sync, members, arbiter |
| `internal/update` | Self-update between players; the Android app's update check |
| `deploy/pi` | `install.sh`, `build.sh`, systemd unit, `xinitrc` |
| `deploy/desktop` | Menu entry with icon, also for "Open with", install into `~/.local` |
| `deploy/android` | Manifest template (permission to install updates) |
| `deploy.sh` | Push the sources to a Pi and build there |
| `deps/build.sh` | FFmpeg and libopusfile, static, for every target |
| `tools/` | Build, deploy and release scripts; `sign-update`, `zigcc`, `vtest`, `synccheck` |
