# How MultiPlayer works

This guide is for contributors. It explains how the parts fit together. The
pictures show what happens. The lists contain the rules that you must keep when
you change something. The reasons are comments in the code. Each section names
its files. **Read the comments in these files before you change that area.**

See also: [building](building.md), [self-update](self-update.md) for users, and
[usage](usage.md) for the interface.

[Overview](#overview) · [Code layout](#code-layout) ·
[Walze](#the-walze-play-queue) · [Playback](#playback-and-the-audio-engine) ·
[Sources](#sources-and-reading-ahead) · [Radio](#internet-radio) ·
[Scanning](#scanning-and-the-database) · [Interface](#the-interface) ·
[Network](#the-network) · [Virtual players](#virtual-players) ·
[Self-update](#self-update-internals) · [Android](#android) ·
[Windows](#windows) · [macOS](#macos) · [cgo](#cgo-ffmpeg-and-opus) ·
[Testing](#testing-tools)

## Overview

MultiPlayer is one Go program with a Fyne interface. It is the same program on a
Raspberry Pi, on Linux, Windows and macOS desktops and on Android.

<img src="../media/overview.svg" alt="A scan in the background reads the sources into SQLite. The interface shows the library from there. The player uses the Walze to decide what plays. A song goes from its source through the stream, 30 seconds ahead, the decoder and the engine to the speaker. Players share music, commands, the plans of virtual players and updates over the home network, by beacon and HTTP on port 47100.">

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
| `deploy/desktop` | Menu entry with icon, also for "Open with", install into `~/.local` |
| `deploy/android` | Manifest template (permission to install updates) |
| `deploy.sh` | Push the sources to a Pi and build there |
| `deps/build.sh` | FFmpeg and libopusfile, static, for every target |
| `tools/` | Build, deploy and release scripts; `sign-update`, `zigcc`, `vtest`, `synccheck` |

## The Walze (play queue)

The Walze (German for "roller") is the play queue. It contains a list of track
ids, the current track and the repeat flag. It can also contain one spontaneous
track.

<img src="../media/walze.svg" alt="Played songs roll up and turn grey. The current song is highlighted in the middle. A double tapped song plays one row above the song that it interrupts. Dragged songs go next or to the end.">

- The Walze is plain data without audio or interface. Thus the tests can check
  its rules alone.
- You cannot remove the song that plays.
- The player saves the Walze in the table `walze`.

Code: `queue/walze.go`

## Playback and the audio engine

### One endless streamer

`audio.Engine` is the only streamer that the sound card plays. It never runs
dry. The engine knows only songs that are open and ready. The Walze knows only
track ids. `internal/player` connects the two.

<img src="../media/fades.svg" alt="A tapped song starts at full volume while the old song fades out under it in 0.5 seconds. After a double tap, the interrupted song waits. Then it fades back in over 4 seconds. When a song ends, the next song begins within the same buffer.">

- **Keep everything slow out of the engine.** Examples are the opening of a
  file, the measurement and the network. Do this work outside, and give only the
  result to the engine.
- **Each load has a number** (`playGen`, `nextGen`). If a load finishes too
  late, it drops its result.
- **The engine sends events** (`Advanced`, `Resumed`, `Ended`, `Starved`). An
  event counts only if it fits the song that plays according to the Walze.

Code: `audio/engine.go`, `player/player.go`, `player/load.go`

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

The bar of the Playing tab shows the waveform of the song. It has 400 points
(`audio.WavePoints`). Each point is the loudness (RMS) of its part of the file.
The bar is directly below the time and above the buttons. The gap between the bar
and the buttons has the same size in every window (`transportGap`). Do not make it
smaller. If it is too small, a finger that misses a button moves the song.

- **Only the owner of a song makes its waveform.** Other players ask the owner
  (`GET /api/wave`). Thus a song does not go over the WLAN one more time.
- The player makes a waveform once. It keeps it in the table `waves`. If the
  size or the time of the file changes, the waveform is not valid any more.
- The player makes the waveform of the next song while it preloads this song.
- A player makes one waveform at a time, and rests as long as it works. A Pi 3
  must decode the song that plays at the same time.
- If a point covers more than 6 s, the player decodes only 3 s of it. This
  applies to a song of more than 40 minutes.
- FFmpeg decodes MP3 for the waveform. It is about 20 times as fast as the
  decoder that plays MP3. The player always reads all of an MP3, because FFmpeg
  only guesses the length of some of them.
- If the position jumps, the bar glides to it in 0.12 s (`bar.moveTo`). It does
  not glide after a time out of sight, for example on a different tab.
- After a tap, a player that you steer tells the old position for a moment.
  `bar.stale` ignores it for 1 s at most. Without this, the bar goes back and
  forth.
- If there is no waveform, the bar is plain. Examples are a radio station, an
  owner that is offline and an owner with an older version.

Code: `audio/wave.go`, `player/wave.go`, `ui/bar.go` (`setWave`)

### Spinning

Hold the next button to play the song 2 to 10 times as fast. The pitch rises,
as on a record.

- `Player.Spin` stops after 1 s if nobody renews it. The button renews it every
  300 ms. Thus a phone that drops off cannot leave a player at 10x.
- On a virtual player, only the member spins on which you hold the button. When
  you release the button, the member tells the leader the position in its song
  (`seekAt`). The other members follow to this position with a crossfade.
- The previous button does not spin. Radio stations do not spin.

Code: `audio/spin.go`, `ui/spin.go`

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

## Sources and reading ahead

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
- **Every source limits its own wait time** (`stallAfter` 10 s for HTTP,
  `smbStall` 15 s). A read that never returns also stops the retries.

Code: `source/source.go`, `source/smb.go`, `source/http.go`

### Reading ahead

<img src="../media/ahead.svg" alt="A song consists of blocks of 256 KB. The memory holds about 30 seconds ahead of the current position, two blocks behind it and the end of the file. The share stops answering, and the music goes on from memory. When the share is back, the player fills the gap.">

- The stream reads at least 1 MB and at most 32 MB ahead.
- If a block fails, the stream opens the file again and tries again after 1 s.
- A reader waits 10 s at most. Then the song ends and the next song plays.
- **When you hear a song, a read waits only 0.5 s** (`stream.AudioPatience`). The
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

## Internet radio

A station is a source with one track. The path of this track is the URL. A scan
of a station does not need the network.

<img src="../media/radio.svg" alt="The network fills a ring of 10 seconds, and the engine reads from it. When the network stalls, the ring runs dry and the engine plays silence. After a pause of more than a second, the player disconnects. When you press play, it connects again and is live.">

- The network never touches the audio goroutine. `Song.fill` only copies from
  the ring.
- Go code fetches the stream (playlists, ICY metadata). FFmpeg decodes it.
- Seek, restart, measurement and preload skip stations.

Code: `audio/live.go`, `audio/icy.go`

## Scanning and the database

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

### Scanning

<img src="../media/scan.svg" alt="This is pass 43. Files that did not change get only the new number. The scan reads the tags of new and changed files. Files that are gone keep 42, and the scan deletes them at the end.">

- If the scan cannot list a folder, the whole scan fails. Thus a share that
  drops out halfway loses nothing.
- **Use 2 tag readers, not more** (`tagReaders`). With 4, the music faltered on a
  Pi 3. `cmd/tagbench` measures this.
- A tag reader sees only the first 4 MB and the last 256 KB of a file. The
  reason is that tag libraries believe the sizes in a file.
- **Never call `Start` or `Stop` on the goroutine of the interface.** They wait
  for files that a reader still reads. A share that did not answer froze the
  screen.

Code: `scan/scan.go`, `scan/tagwindow.go`, `db/scan.go`

### Search

The search uses an index in memory and stops at 200 matches. A search over the
tables took a second for each letter on a Pi 3, and the music stuttered.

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

## The interface

The interface has the tabs Playing, Search and Sources. The volume is beside
them.

### Steering another player

The interface talks to a `ui.Controller`. This is the own `*player.Player` or a
`peer.Remote`. When you steer another player, the interface swaps `u.player`.
`u.local` is always this player.

- **Use closures for button callbacks, not method values.** A method value keeps
  the player that existed when the button was made.
- After three failed reconnects, the interface goes back to the own player.
- The interface follows what you hear on this player (`UI.heard`).
- A virtual player that pauses stays on the screen until you hear something
  else.
- If you choose another single player by hand, it stays on the screen. It does
  not matter what you hear on this player.

Code: `ui/steer.go`, `peer/remote.go`

### Sizes and threads

- **Multiply each new hard-coded size by `zoom`.** It is 0.6 on Android, because
  Fyne ignores `FYNE_SCALE` there. It is 1 on all other systems.
- **`kitchenSize` returns sizes without `zoom`.** The theme multiplies them. A
  size that already contains `zoom` becomes too small on a phone.
- **Use `do`, not `fyne.Do`**, for every widget change from another goroutine. On
  a phone, the app crashed when `fyne.Do` ran before the loop of the app.
- After a crash, `crash.txt` is next to the database. The next start logs it.

Code: `ui/zoom*.go`, `ui/do.go`, `cmd/multiplayer/crash.go`

### Fyne pitfalls met here

- `widget.List` puts the **padding** of the theme between rows, not the separator
  thickness. Use `listPitch()`.
- The distance between two rows of a list must be a whole number. Fyne divides
  the offset by it in `float32`. With 39.6 on a phone, the result was wrong for
  some rows, and the list jumped by one row. `TestListPitchIsExact` checks this.
- A `widget.Label` has a margin on all sides. Use `lines` to put labels close
  below each other.
- `DoubleTappable` delays `Tapped` by 300 ms. Thus folder rows and song rows are
  different types.
- The driver gives a drag to the `Draggable` that is below the pointer when the
  pointer moves. It does not matter where the button went down. Thus a widget must
  remember that the press was on it (`bar.press`). Without this, the song jumped
  when the pointer moved across the bar with the button down.
- The driver gives a drag to the innermost `Draggable`. Thus library rows must
  forward vertical drags to their list. On a row of the Walze, you can drag only
  the grip.
- On a phone, a finger that rests on a library row picks it up (`pickHold`). The
  driver sends `DragEnd` only if the finger moved. Thus `TouchUp` must end a drag
  that never moved.
- Use `newScrollFlick` for every scroll container and `newListFlick` for every
  list, also in pop-ups. On the Pi, a touch arrives as a mouse. A bare
  `container.Scroll` then moves only by its thin bar. On a phone, it takes the
  drag itself and coasts only for a short time. Thus `newScrollFlick` puts a
  `dragPad` into it.
- On a phone, `Canvas().Size()` includes the status bar and the navigation bar.
  Fyne puts pop-ups between these bars. Thus use `Canvas().InteractiveArea()` for
  the size of a page. With `Size()`, the lowest buttons were not visible.
- When you lift the finger, Fyne's touch driver coasts by itself. `flick` must
  stop this before it coasts on its own.
- The window is never smaller than the `MinSize` of its content. The Pi has
  800x480 pixels. If a page asks for more than 427 in height, the window cuts off
  the tab row. `TestPlayingFitsThePi` checks this.
- The player keeps the place of its window in the setting `window`, but not with
  `-fullscreen` and not on a phone. These are the rules:
  - Fyne can set the position of a window, but it cannot tell it. Thus `frame`
    reads the GLFW window from a private field of Fyne. `TestFrameFindsGLFW`
    fails if a new version of Fyne changes this field.
  - The place counts only after the window is at rest. The place directly after
    the start is not a change. Without this rule, the window can move a little at
    each start.
  - If the screen of the window is not there any more, the window opens in the
    middle of the main screen.
- Fyne makes a window only on the main goroutine. A test that calls `NewWindow`
  of the real driver waits for ever. Thus `TestMain` makes this window.
- `Show` does not redraw an object that was hidden since the start, because Fyne
  does not know its window yet. Use `showIn`.
- Fyne makes a pop-up smaller with the window, but not bigger again. Use
  `fullPopUp` for every page.
- Fyne has no drag from one widget to another. Use `dragLayer` for this.

Code: `ui/flick.go`, `ui/dnd.go`, `ui/tabs.go`, `ui/walze.go`, `ui/window.go`,
`ui/window_desktop.go`

### Keyboard

- Desktop: an invisible key catcher holds the focus (space, Tab, arrows).
- Pi: the player has its own on-screen keyboard. Only `-fullscreen` turns it on.
  Show it with `keyboard.show`, not with `root.Show`.
- Phone: the player uses neither of them. A widget in focus opens the keyboard
  of the system.
- Pages over the window: Enter is the main button and Escape is Cancel. Give both
  to `fullPopUp`. Make the fields with `formEntry`. A page keeps the keys away
  from the library behind it.

Code: `ui/keys.go`, `ui/keyboard.go`, `ui/page.go`

### The Pi panel

- **Backlight** (`-blank-after`): Only the light goes off. X continues to run. A
  black sheet over the interface takes the tap that wakes the display.
- **Mouse** (`-grab-mouse`): The player reads the mouse from the kernel and takes
  it away from X. The reason is that Fyne also sees a finger as a left click.
- **Screenshot:** You do not need a tool on the Pi. Use python3 with ctypes on
  libX11 (`XGetImage` of `:0`) over ssh.

Code: `internal/screen`, `ui/blank.go`, `internal/mouse`

## The network

<img src="../media/discovery.svg" alt="Every player sends a beacon every 5 seconds. A player that finds another asks it on its port. Then it can play its songs and steer it. After 7 seconds without a beacon, the player asks the sender directly. After 15 seconds without beacon or answer, the sender is offline.">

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

### Discovery

- **To ask is to tell.** A request to `/api/info` carries the beacon of the player
  that asks. Thus both players know each other.
- If multicast does not get through, a player finds another player in three ways:
  - by its address (setting `peer_addrs`)
  - at its last address (`peer_last`)
  - as the gateway. In the hotspot of a phone, the gateway is the phone.
- No timer asks the gateway, because at home it is a router.
- Some firewalls drop multicast until UDP 47100 is open.
- **Start test instances with `-multicast=false`.** If not, the players of the
  house find them and add them as sources.

Code: `peer/beacon.go`, `peer/network.go`, `peer/registry.go`, `peer/gateway.go`

### Reachability

A beacon gets through a firewall that blocks TCP. If the port of a player does
not answer, the player is `Unreachable`. It is grey, and the others ask it again
every 5 s.

### Copying another player's library

Another player is a source `multiplayer://<id>`. The scan copies its library into
the database. The library contains only the player's own folders and shares.

- A copied path is `<owner's source id>/<path there>`. This pair is also the key
  of the song on the network (`db.Key`).
- **A track id is valid only until someone removes songs.** SQLite then gives the
  id to a new song. If your code keeps ids, watch `db.Removals`.
- **Only own sources may change `db.LibraryVersion`** (the ETag). If not, two
  players fetch from each other for ever.
- If the scan hears of a new version during a copy, use `scan.Again` and not
  `Start`. With `Start`, the copy never ends.

Code: `scan/peer.go`, `db/net.go`

### Reading another player's song

A player reads the song with range requests from `/api/file`
(`source.HTTPFile`). It reads ahead as with any other source. The owner serves
only songs of its library. If the owner is offline, the player skips its songs.

### Steering

- A command carries the `rev` of the Walze that it is for. If the `rev` is old,
  the answer is 409.
- The player sends commands one after the other. When it sent them at the same
  time, they overtook each other on a slow WLAN.
- If a command waits for more than 5 s, the player drops it.

Code: `peer/remote.go`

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

- A plan (`netapi.Virtual`) is a list of stretches (`Seg`). Their times are in the
  clock of the leader.
- The leader starts a plan a little in the future: 250 ms for a pause, 800 ms for a
  song to load, 1 s for the first song. It adds the largest latency of a member.
- `Chosen` counts the presses that choose. These are play from pause, play now,
  jump, next, previous, seek and test sound.
- The event stream ends when the player stops leading. When it stayed open, the
  members played the plan of a stopped leader for ever.

Code: `virtual/leader.go`, `virtual/plan.go`, `virtual/buttons.go`

### Starving and offline owners

A member that starves tells the leader. The leader falls back only if **at least
half of the members that play the song** starve. If only one member starves, the
problem is that member. The leader also falls back if the owner of the song is
offline.

A leader often does not know the length of a song of another player. It then
measures the song. If the owner restarts at that moment, the measuring fails:

- **A failure to measure is not a broken song.** The leader tries again every 5 s
  (`tryAgain`). Before this, the leader ended the song and lost the position.
- A new leader takes the length from the plan of the leader before.
- A press on play takes the mark off the source of the song (`tapped`).
- While the leader does not know the length, the interface uses the length from
  its own library. If this is also not known, the bar is empty and does not react.

### The clock

- The clock sync works like NTP. It uses UDP on the HTTP port. If UDP fails, it
  uses HTTP.
- A line through 2 minutes of bursts gives the offset and the drift.
- The socket of the beacon holds UDP 47100. Thus it also answers clock packets
  (`HandleUDP`).
- `-clock-skew` and `-clock-drift` simulate an offset for tests on one machine.

Code: `virtual/clock.go`

### Members

- A member loads the songs itself. It gives the plan to its engine as an
  `audio.Lane`.
- While a member measures the clock of a new leader, it plays the old plan by the
  old clock (`handover`).
- Two actions share a lock (`pushMu`): to hand over a plan, and to take the
  speakers away. Without this lock, a late plan sounds on.

Code: `virtual/member.go`

### The lane

- The engine knows when you will hear each sample. It includes the 150 ms of the
  output and the latency of the member.
- If a stretch begins more than 50 ms late, it fades in.
- For a short jump forward (up to 3 s), the lane decodes and drops the samples. A
  seek can read megabytes over the network under the lock of the engine.
- The gain is the volume of the virtual player times the volume of the member.
  The own volume of the player does not change it.

Code: `audio/lane.go`

### The arbiter

<img src="../media/arbiter.svg" alt="The arbiter has a list of what you chose last: the own Walze and two virtual players. The speakers play the first entry that sounds. When it stops, the next entry that sounds comes back.">

- The list is the setting `virtual_order`. The own Walze is `-` in this list.
- Only the presses that `Chosen` counts put an entry on top. The volume and
  changes to the Walze do not.
- The own Walze comes back only if it played when the arbiter held it.

Code: `virtual/arbiter.go`

## Self-update internals

The self-update is on by default on Linux and Windows. It is off on macOS (see
[macOS](#macos)). There is no server and no polling. The beacon says which signed program a player has.

<img src="../media/update.svg" alt="You put a new signed build on one Pi by hand. The beacon offers it. The next Pi fetches it, checks the signature and starts it once. It passes the build on before it installs it. After 5 minutes of quiet, it installs the build on trial. If the build crashes three times, the fourth start puts the old one back.">

### Offering

- A player offers the newest signed program **on disk** for its own system
  (`arch@version`). This is not always the program that runs. If you put a build
  into `~/go/bin`, the player offers it without a restart.
- Versions are build stamps. The players compare them as text. `dev` does not
  take part.
- A player serves 2 downloads at once. One more gets 503.

### Fetching

- **Ask every player that offers the program, in random order.** If all are busy,
  wait for a random time. A queue at the first player made the spread linear and
  not exponential.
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
- The private key is **never in the repository**. `sign-update` reads it from
  `-key`, `$MP_UPDATE_KEY` or `multiplayer/update.key` in the user's config
  folder. If you lose the key, you must deploy to every player by hand again.
- The build scripts link the public half into the program. Without it, or without
  a version stamp, the self-update is off.

Code: `update/self.go`, `update/selfupdate.go`, `update/swap_windows.go`,
`deploy/pi/xinitrc`, `tools/sign-update`

## Android

`tools/build-android.sh` builds the app (see [building](building.md)).

- **Updates** come from the latest GitHub release as an APK. The app looks for
  them once an hour at most.
- **Sound** goes to AAudio directly, because it stuttered through oto.
- **Call `ui.App` before you open the database.** Only the app knows its storage.
  The first use makes the app, and only once.
- **To read `/sdcard/Music`**, the app must ask for a permission at run time.
- Go counts Android as `linux`. Thus the app contains `internal/mouse` and
  `internal/screen`, but they stay off.
- The log is in logcat: `adb logcat -s multiplayer`.

Code: `update/update.go`, `audio/output_android.go`, the `*_android.go` in
`cmd/multiplayer`, `deploy/android`

## Windows

- The program has no console. The log is `multiplayer.log` next to the database.
  `/api/debug/log` serves the log over the network. `/api/debug/stacks` serves the
  stacks.
- Windows has no backlight that the player can switch. Thus the display stays on.

Code: `cmd/multiplayer/logout_file.go`

## macOS

`tools/build-mac.sh` builds the app on a Mac. `.github/workflows/macos.yml`
builds it on a Mac of GitHub and adds it to each published release (see
[building](building.md#macos-app)).

The code has no parts only for macOS. It uses the variants for "other"
platforms (`output_other.go`, `mouse_other.go`, `lock_unix.go`).

- **One universal program** is in `MultiPlayer.app`. The script builds FFmpeg,
  opus and the program for arm64 and for amd64 separately, with the clang of
  Apple (`-arch`). FFmpeg has no assembly. Then `lipo` joins the two programs.
  The app needs macOS 12 or later, because Go 1.26 needs it.
- **The database and the log are in `~/Library/Application Support/multiplayer`,
  never in the bundle.** If the program writes into the bundle, the signature of
  the bundle becomes incorrect. Also, `/Applications` is often not writable.
- **The log goes to `multiplayer.log`, as on Windows.** An app that you start
  from the Finder has no terminal. Thus stderr goes nowhere.
- **There is no self-update.** `-self-update` is off on macOS by default, and the
  build links no signing key into the program. If the program in the bundle
  changes, the signature of the bundle becomes incorrect. Apple Silicon does not
  start a program with an incorrect signature. An update for the Mac must
  replace the full bundle and sign it again.
- **The app has only an ad-hoc signature. Apple did not notarize it.** Thus
  Gatekeeper refuses the first start of a downloaded copy.
  [Building](building.md#macos-app) tells how to let it run.
- **`Info.plist` contains `NSLocalNetworkUsageDescription`.** Since macOS 15, a
  program must ask before it connects to the local network. The discovery and
  the HTTP between the players need this connection.

Code: `tools/build-mac.sh`, `cmd/multiplayer/dbpath.go`,
`cmd/multiplayer/logout_file.go`

## cgo: FFmpeg and Opus

| Decoder | Formats |
|---|---|
| beep (Go) | MP3, FLAC, WAV |
| libopusfile | Opus |
| FFmpeg | M4A, MP4, AAC, ALAC, APE, WMA, MPC, Ogg; every radio station |

- Both C libraries read the stream of the song through callbacks (`cio.go`).
- To add a format, add one entry to `decoders` (`audio/decode.go`). For FFmpeg,
  also add the demuxer and the decoder to `FFMPEG_FEATURES` in `deps/build.sh`.
- **Do not use beep's Vorbis decoder for Ogg.** Its seek reads the file from the
  start, over the network and under the lock of the engine.
- The system supplies only glibc, GL, X11, ALSA and Wayland. All other libraries
  must be in the program. Check this with `ldd`. It does not show X11 if the
  program loads X11 at run time.
- Build for the Pi with `-tags gles`.

Code: `audio/ffmpeg.go`, `audio/opus.go`

## Testing tools

[Building: testing several players](building.md#testing-several-players-on-one-machine)
explains how to build and use `vtest` and `synccheck`.

- `vtest DIR MUSIC` makes the databases of three test players. All three are in
  the virtual player "Party".
- `-record FILE.wav` writes the output of the engine to a file and does not play
  it. `synccheck A.wav B.wav …` shows the offset between such recordings.
- To freeze a test player, use `kill -STOP`. To thaw it, use `kill -CONT`.
- `TestPlayingFitsThePi` checks the Playing tab against 800x480.
