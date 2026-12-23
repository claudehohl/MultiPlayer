# How MultiPlayer works

This document is for contributors. It explains how the parts of MultiPlayer
fit together and why they are built the way they are. Many rules here were
learned from real bugs: read the section of the area you change before you
change it. The comments in the code go into more detail; this is the map.

See also: [building](building.md) for the build scripts and the signing key,
[self-update](self-update.md) for the update as a user sees it,
[usage](usage.md) for the interface.

## Contents

- [Overview](#overview)
- [Code layout](#code-layout)
- [The Walze (play queue)](#the-walze-play-queue)
- [Playback and the audio engine](#playback-and-the-audio-engine)
- [Sources and reading ahead](#sources-and-reading-ahead)
- [Internet radio](#internet-radio)
- [Scanning and the database](#scanning-and-the-database)
- [The interface](#the-interface)
- [The network](#the-network)
- [Virtual players](#virtual-players)
- [Self-update internals](#self-update-internals)
- [Android](#android)
- [Windows](#windows)
- [cgo: FFmpeg and Opus](#cgo-ffmpeg-and-opus)
- [Testing tools](#testing-tools)
- [Open points](#open-points)

## Overview

MultiPlayer is one Go program with a Fyne interface. The same code runs on
a Raspberry Pi panel, on Linux and Windows desktops and on Android.

A song travels like this:

```
 source            stream             decoder           engine          speaker
 (file, SMB,  -->  30 s read-ahead -> beep / FFmpeg  -> one endless  -> sound card
  other player)    in 256 KB blocks   / libopusfile     streamer        (beep, AAudio)
                                                        mixes, fades,
                                                        swaps songs
```

Around this path:

- **The library.** A scanner walks every source in the background and
  stores folders and songs in SQLite. The interface reads from there.
- **The Walze.** The play queue is plain data (`internal/queue`). The
  player (`internal/player`) connects it to the engine: it decides what
  plays, opens songs ahead of time and saves the Walze.
- **The network.** Every player announces itself with a multicast beacon and
  serves an HTTP API. Other players copy its library, read its songs over
  HTTP and steer it.
- **Virtual players.** Several players play one Walze together. One member
  leads and sends a plan; every member plays the plan on its own sound card,
  in sync by a measured clock.
- **Self-update.** Players pass new signed programs on to each other.

```
           +----------- ui (Fyne) -----------+
           |   Controller: local or remote   |
           +---------------+-----------------+
                           |
   scan ----> db <----- player ----> audio.Engine ----> speaker
     ^                     |  ^            ^
     |                     v  |            | Lane (plan)
   source <---------- stream  |            |
     ^                        |        virtual (leader, members, clock)
     |                        |            |
   peer (beacon, registry, Remote) <---> netapi (HTTP)  <---> other players
                                           |
                                        update (self-update)
```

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

The Walze (German for "roller") is the play queue. `queue.Walze` is plain
data: a list of track ids, the index of the current song, an optional
spontaneous song and the repeat flag. It has no audio and no interface, so
its rules are tested on their own.

- Played songs stay on the Walze, above the current one. Upcoming songs are
  below it. The interface centres the current song and greys out the played
  ones.
- `Kind` tells how a row relates to what plays: `Played`, `Current`,
  `Interrupted`, `Spont`, `Upcoming`.
- `InsertNext`, `Append`, `Move`, `Remove`, `ClearPlayed`, `JumpTo`,
  `Advance`, `Back` change it. What plays cannot be removed.
- A spontaneous song sits one row above the current song
  (`StartSpont`); `EndSpont` hands back to the interrupted one.
- The player saves the Walze in the table `walze` (`Player.Save`).

## Playback and the audio engine

### One endless streamer

`audio.Engine` is the only streamer the speaker plays, and it never runs
dry. Everything that must be gapless happens inside `Engine.Stream`: a song
that runs out is replaced by the preloaded next song within the same
buffer. Anything slow (opening a file, measuring silence) happens outside
the engine and hands its result in.

The player (`internal/player`) sits between the engine and the Walze. The
engine knows only songs that are open and ready; the Walze knows only track
ids.

- **Load generations.** `player` numbers its loads (`playGen`, `nextGen`).
  A load that finishes late checks the number and drops its result if
  something newer was asked for.
- **Engine events.** `Advanced`, `Resumed`, `Ended` and `Starved` are
  checked against the song the Walze thinks is playing. Stale events are
  ignored.

### Fades

Every switch is a crossfade. The fade lengths are constants in
`internal/audio/engine.go`:

| Constant | Length | Use |
|---|---|---|
| `FadeSwitch` | 500 ms | The old song fades out while the new one already plays |
| `FadeResume` | 4 s | An interrupted song comes back |
| `FadePause` | 150 ms | Pause and play, just enough not to click |
| `FadeSeek` | 100 ms | A jump within a song, crossfaded |

- The new song starts at full volume the moment it is loaded. The replaced
  song keeps playing underneath it while it fades out (`Engine.outgoing`).
  The engine mixes all of them.
- **Spontaneous song** (double tap in the library): the current song fades
  out the same way but is kept as `interrupted`. Once silent, it stops
  reading: that is the position it comes back to. After the spontaneous
  song it fades back in over 4 s.
- **Volume** is applied last in `Stream`, squared, and glides over 30 ms
  (`volumeGlide`) so a dragged slider does not crackle. It is saved as the
  setting `volume`.

### Silence at both ends

Silence at the start and end of every song is cut.

- `audio.Analyze` decodes a song once: RMS in 10 ms blocks, threshold
  -50 dBFS, one block of margin. The bounds are cached in
  `tracks.audio_start_ms` and `tracks.audio_end_ms`. A changed size or
  mtime clears them.
- The next song is measured while it is preloaded.
- A song played at once gets its start measured immediately (`findStart`,
  which stops at the first audible block) and its end in the background,
  handed over with `Engine.UpdateEnd`.

### Spinning

Hold the next button and the song plays faster, higher like a record.

- The speed is 2x, up to 10x as the finger moves right to the window's edge
  (`ui/spin.go`, `spinSpeed`: even steps of pitch). Let go and it plays on
  from there. A tap is still "next".
- `Engine.SetSpin` (`audio/spin.go`) puts the current song through a
  `beep.Resampler` (`spinOn`) whose ratio is the speed, gliding over 150 ms.
- `Player.Spin` lapses after 1 s unless renewed (`spinExpiry`). The button
  renews it every 300 ms. So a steering phone that drops off cannot leave a
  player at 10x.
- Over the network it is the command `{op: "spin", v}`, sent in order
  (`Remote.Spin`).
- On a virtual player only the member pressed spins, and only if its
  speakers play that virtual player. Its lane lets the heard stretch go
  `free`: no correction, no jump, the plan's next stretches wait. When the
  finger lets go, the UI waits for the speed to glide back and sends the
  leader `{op: "seekAt", ms, at}` from `LaneSpot` (song position at plan
  time). The leader plans the new stretch where that member's song will be:
  that member hears no jump, the others crossfade. If no new plan cuts the
  free stretch within 3 s (`freeHold`), the lane goes back to the old plan.
- Previous and radio stations do not spin.

### Files opened from outside

A file opened from outside the library (`multiplayer file.mp3`, "Open with"
on the desktop) plays like a spontaneous song.

- It gets a negative track id that lives only in the player's memory. The
  file is in no source, so it is not in the database, and `Save` leaves it
  out.
- An interrupted song that was paused comes back paused
  (`Engine.resumePaused`).
- With nothing current, the opened song is `lone`, and the Walze stops after
  it, repeat or not.

### One player per database

`internal/remote` listens on a Unix socket in `$XDG_RUNTIME_DIR`, named
after the database (`remote.SocketPath`). A second start hands its file to
the running player there and exits. So two players never play at once or
share a database. A test instance on another `-db` has its own socket and
never talks to the everyday player. Where there is no `XDG_RUNTIME_DIR`
(Android, Windows), the socket lies next to the database.

### Quitting

Closing the window, SIGINT or SIGTERM: the player saves, then fades
everything out like pause (`audio.Quiet`) and waits for the sound card to
play the fade before it exits. On the Pi, the unit's `ExecStop` signals the
player alone and waits for it: if systemd killed X at the same time, Xlib
would take the player down mid-note.

### Memory

On a Pi 3 the player shares about 900 MB with X. Go lets the heap grow to
twice what is live before it collects. So `main` sets the Go memory limit
to half the RAM (`sysmem.Total`) unless `GOMEMLIMIT` is set: the collector
works harder instead of pushing the Pi into swap, where the music
stutters.

## Sources and reading ahead

### Sources

A source is where music lives. `source.FS` hides the kind: paths inside a
source are slash-separated and relative to its root, so the scanner and the
player never need to know which kind they talk to. `source.Parse` reads a
source URL without `net/url`: the URL is shown as people read paths (spaces
and umlauts as they are), and it must parse back exactly as shown.

| Kind | URL | Notes |
|---|---|---|
| Folder | `file:///home/me/Music` | Local directory |
| SMB share | `smb://host/share/dir` | go-smb2, no mount |
| Other player | `multiplayer://<instance id>` | Read over HTTP, see [the network](#the-network) |
| Station | `http(s)://…` | `source.IsStream`; not read as files, see [internet radio](#internet-radio) |

SMB (`source/smb.go`): a share goes away on its own (the PC sleeps, the
router drops idle connections), so every call retries once on a fresh
connection. Each connection serves one caller at a time, from a small pool:
go-smb2 does not survive parallel requests on one connection (the server
answers `STATUS_INVALID_PARAMETER`, and the library can panic on a
truncated reply). A call that takes over 15 s (`smbStall`) gets its connection
closed: go-smb2 has no limit of its own, and the system takes a quarter of an
hour to give up on a PC that went to sleep.

### Reading ahead

A song is read from its source as it plays, about 30 s ahead
(`aheadTime`), in 256 KB blocks, by one goroutine per stream
(`internal/stream`). A share that stalls for a moment (a server spinning
up its disks) goes unheard, and a long mix costs no more memory than a pop
song.

- The stream keeps 2 blocks behind the reader and 4 spare blocks
  elsewhere: decoders look at the end of a file when they open it and jump
  back and forth near where they read.
- At least 1 MB ahead, at most 32 MB (for hi-res files).
- One goroutine reads, so a read that never returns stops the retries too.
  Every source therefore limits its own waiting: `HTTPFile` hangs up after
  10 s without a byte (`stallAfter`; a frozen phone keeps its connections
  open for ever), SMB after `smbStall`.
- A failed block is tried again after 1 s, with the file opened anew. A
  reader that waits for a block gives up after 10 s: the song ends there,
  and the player goes on with the next one.
- **Once the engine has a song, a read waits only `stream.AudioPatience`
  (0.5 s)** instead of 10 s. The engine reads under its lock, on the audio
  goroutine, and a wait there silences the whole output. Such a song ends
  as the event `Starved` (no next song takes over), handled by `fallBack`.
- Pitfall: beep's `Resampler` takes any short read for the end of the song.
  `bounded` fills every buffer (`fillBlock`), because the stream hands the
  WAV decoder its file in 256 KB blocks.

### Starving and falling back

A source that cannot keep up (a guest's phone that leaves the house) is
left before the 30 s run out.

- `Stream.Starving` says the source is too slow: under 10 s ahead and
  shrinking over 5 s, or the reader waiting over 0.5 s. Within 5 s of a
  jump (opening, or a seek to where nothing was read) only a wait over 3 s
  counts: the first block of a song joined mid-way comes over the network.
- `Player.watchStarving` asks the engine every second (`Engine.Starving`).
- `fallBack` goes back to the song it interrupted, else to `prior` (the
  song heard when this one was chosen, where it was, fading in with
  `Engine.Return`), else pauses. `prior` is cleared when a song ends by
  itself.
- The source is marked unreliable for 30 s (`source.MarkUnreliable`,
  `source.UnreliableFor`; key `peer:<id>` for another player, `src:<id>`
  for an SMB share; local files never). Until 14.12.2026 the mark lasted
  2 min, which was too long for a library on one share. While marked,
  `opener` refuses its songs, so the Walze skips them.
- A song tapped on (`PlayNow`, `JumpTo`: `Player.tapped`; the leader's
  `playNow`, `jumpTo`) is tried all the same and takes the mark off. The
  next button still passes over marked songs.
- `LoadSong` (a member of a virtual player) ignores the mark: the leader
  decides.

## Internet radio

A station is a source of its own (`source.IsStream`: an http(s) URL; its
name is in `sources.name`). The scanner turns it into one folder with one
track whose path is the URL. There is no network on a scan.

- The player loads a station with `audio.LoadLive` (`audio/live.go`).
  Nothing connects until it is first read.
- One goroutine per station fetches it in Go (playlists, ICY metadata,
  "ICY 200 OK" servers in `icy.go`), decodes with FFmpeg through a
  non-seekable AVIOContext, and fills a 10 s ring of samples
  (`liveAhead`).
- `Song.fill` only copies from that ring and plays silence when it is dry.
  So a station never ends, and the network never reaches the audio
  goroutine.
- Not read for over 1 s (`liveIdle`: paused, interrupted) means it hangs
  up and drops the buffer: play is live again.
- Seek, restart, measuring and preloading skip stations. The saved
  position is 0.
- `Status.Live`, `Buffered` and `StreamTitle` feed the Playing tab, whose
  position bar becomes a display (`bar.show`).

## Scanning and the database

### The database

One SQLite file (modernc, pure Go) holds the library, the Walze, the
settings and the virtual players: tables `sources`, `folders`, `tracks`,
`walze`, `settings`, `virtuals`, `virtual_state` (`internal/db/db.go`). It
runs in WAL mode: the scanner writes while the interface reads, readers
never wait for a writer, and the scanner commits one folder at a time.

Default location: `~/.local/share/multiplayer/multiplayer.db`
(`$XDG_DATA_HOME`), `%APPDATA%\multiplayer` on Windows, the app's storage
on Android; `-db` overrides it.

### Scanning

`scan.Scanner` runs at most one scan per source, in the background. `Stop`
waits for the files whose tags are being read, so neither it nor `Start` may
run on the interface's goroutine: a share that does not answer froze the
screen.

- **Mark and sweep.** A scan marks everything it finds with its own
  generation number (`BeginFolder`, `Touch`, `Put`). `Sweep` then deletes
  what it did not see. A folder that cannot be listed fails the whole scan:
  a share that dropped out halfway would otherwise have the sweep delete
  everything not reached. Exceptions: a folder below the top whose name the
  source refuses (`source.ErrBadName`) or that this account may not read.
- **Unchanged files** (same size and mtime) are only touched. A changed
  file loses its cached silence bounds.
- **Tags** are read by at most `tagReaders` (2) files at once across all
  scans. Over SMB, tag reading is mostly waiting for round trips: on a
  share of 70 000 songs, 16 readers were nearly 10 times as fast as one,
  but on a Pi 3 they stalled the search, and even 4 made the music falter.
  `cmd/tagbench` measures this.
- **Tag window** (`scan/tagwindow.go`): a tag reader sees only the first
  4 MB and the last 256 KB of a file. Tag libraries believe the sizes a file
  claims; a broken ID3v2 header claimed 256 MB, and 16 readers at once got
  the player killed on a Pi 3.
- A file the source did not deliver (a share dropping out for a moment) is
  stored with the time `unread`, so the next scan reads its tags again.
  Stored with its real time it stayed without a title for good.
- A file without tags is still a song, found by its file name. FFmpeg reads
  the tags of the formats `dhowden/tag` does not know.
- Formats that cannot play yet (`otherAudio`: AIFF, WavPack, DSD, `.alac`)
  are counted per source, so the Sources tab can say what was left out.

### Search

The search runs over an index in memory (`db/search.go`), not over the
tables. With SQLite, every letter typed read all songs and sorted every
match, which took over a second of processor time on a Pi 3 and made the
music stutter. The index holds every song's search text in display order
and stops at `SearchLimit` (200) matches. A change to the library marks it
stale; during a scan it is rebuilt at most every 10 s.

## The interface

`internal/ui` is the Fyne interface: tabs Playing, Search (library and
Walze) and Sources, a volume slider beside the tabs.

### Steering another player

The interface talks to a `ui.Controller`. `*player.Player` implements it,
and so does `peer.Remote`. To steer another player, the UI swaps
`u.player`; `u.local` keeps what always belongs to this player (Reload,
SourceRemoved, the grabbed mouse).

- Button callbacks must be closures, not method values, or they keep the
  player they were built with.
- Three failed reconnects call `OnLost`, and the UI falls back to the
  local player.
- Connecting takes up to 5 s. The choices are numbered (`UI.steerGen`), and
  a connection that comes about after a newer choice is closed again.

### Sizes and threads

- Fyne's mobile driver fixes the scale by screen density and ignores
  `FYNE_SCALE`. So every size the UI sets itself is multiplied by `zoom`
  (`internal/ui/zoom*.go`: 0.6 on Android, 1 elsewhere; the theme's sizes go
  through it in `kitchenTheme.Size`). **A new hard-coded size needs
  `* zoom`.**
- Use `do` (`internal/ui/do.go`), not `fyne.Do`, for every widget change
  from another goroutine. On a phone, `fyne.Do` before the app's loop runs
  calls the function at once on the caller's goroutine; a scan that
  reported while `Run` still built the window crashed the app at start in
  go-text's shaper (index out of range), now and then. `do` holds such calls
  until `OnStarted`.
- A crash leaves `crash.txt` next to the database
  (`debug.SetCrashOutput`, `cmd/multiplayer/crash.go`). The next start logs
  it and keeps it as `crash.txt.last`. On Android, logcat got only the
  panic's first line.

### Fyne pitfalls met here

- `widget.List` puts the theme's **padding** between rows, not the
  separator thickness. Scroll maths use `listPitch()`; getting this wrong
  made the Walze centre the wrong row.
- The driver hands a drag to the innermost `Draggable` under the finger.
  Library rows are draggable (to pick songs up), so they decide by
  direction (`gesture`) and forward vertical drags to their list's `flick`
  by hand. Walze rows are *not* draggable (only their grip is), so drags
  on them reach the flick directly.
- On lift, Fyne's touch driver coasts by itself: it repeats the last step,
  times 0.92 every 16 ms, and sends DragEnd only when the step is down to
  2 px. `flick` knows these steps by their AbsolutePosition (empty in a
  phone's moves; the desktop driver always fills it, so this applies only
  on a phone), zeroes them to end that loop, and coasts from the finger's
  speed over the last 100 ms. Taking them for the finger made every flick
  brake hard on lift.
- There is no cross-widget drag and drop. The dragged row keeps the drag and
  reports positions to `dragLayer`, a plain container over the window (not
  a pop-up, so it takes no input), which asks the drop targets.
- `AppTabs` keeps its tab row to itself, so the tabs are our own
  (`tabs.go`). That makes room for the volume slider beside them.
- Implementing `DoubleTappable` delays `Tapped` by 300 ms. Folder rows and
  song rows are therefore different types.
- Every scroll container goes through `newScrollFlick` (lists through
  `newListFlick`). On the Pi a touch arrives as a mouse, and a bare
  `container.Scroll` moves only by its thin bar. The pop-ups (Play on, a
  virtual player's page, Add player) lacked it until 14.12.2026.
- The window is never smaller than its content's MinSize. On the Pi's
  800x480, a page that asked for more made the window taller than the
  screen, and X cut the tab row off at the top. The tab row takes
  `tabBarHeight`+1, so a page may ask for 427 at most. `playingLayout`
  leaves out lines that do not fit (the players of a virtual one, then
  artist, then time). `TestPlayingFitsThePi` checks it.
- A screenshot of the Pi needs no tool there: python3 with ctypes on libX11
  (`XGetImage` of `:0`) over ssh.

### Keyboard

- On the desktop, an invisible key catcher (`keys.go`) holds the focus
  whenever nothing else does: space plays and pauses, Tab switches between
  Playing and Search, the arrows jump 10 s. Fyne keeps Tab to itself unless
  the widget in focus asks for it, hence the catcher.
- The Pi panel has its own on-screen keyboard (`keyboard.go`).
- On a phone there is no key catcher and no own keyboard: a widget in focus
  brings up the system keyboard, which the catcher's permanent focus kept
  on screen.

### The Pi panel

- **Backlight** (`internal/screen`, `ui/blank.go`, `-blank-after`): the
  backlight goes off through `/sys/class/backlight/*/brightness` (writable
  by the group `video`; `bl_power` belongs to root). Switching the backlight
  off is not switching the display off: X keeps running and touches still
  arrive. Activity is noticed by reading `/dev/input/event*` directly. A
  black sheet lies over the interface while the panel is dark, so the tap
  that brings the light back cannot also press something. X's own blanking
  is off in `xinitrc`: it would also stop input until it wakes.
- **Mouse** (`internal/mouse`, `-grab-mouse`): a mouse at the panel is read
  from the kernel's input device and taken away from X (`EVIOCGRAB`). Left
  plays and pauses, right skips, the wheel sets the volume. Fyne could not
  do this: a finger tap reaches it as a left click.

## The network

### Identity and the HTTP server

- Every player has an instance id (setting `instance_id`, random) and a
  name (setting `name`, the host name until set; `-name`).
- `-listen` (default `:47100`, empty = off) is the HTTP server of
  `internal/netapi`. If the port is taken, it falls back to a free port; the
  beacon says which.
- It refuses requests from outside the private ranges and is otherwise
  open to the home network on purpose: no key, no pairing.
- It also refuses requests with an `Origin` header. A web page open in a
  browser at home sends from a home address, and could press the buttons;
  the browser always sets that header on a POST. No player sends it.

| Endpoint | Purpose |
|---|---|
| `GET /api/info` | Who the player is (`netapi.Info`) |
| `GET /api/library` | Its library (`db.Export`), with an ETag |
| `GET, HEAD /api/file?s=&p=` | One song, by range requests |
| `GET /api/events` | The whole `netapi.State` as server-sent events |
| `POST /api/control` | A `netapi.Command` |
| `GET /api/virtuals` | Virtual player definitions |
| `GET /api/virtual/clock` | Clock over HTTP, if UDP fails |
| `GET /api/virtual/{id}/events`, `POST …/control` | A virtual player's state and commands (leader only) |
| `GET /api/virtual/{id}/member` | How this member stands, for debugging |
| `GET /api/update`, `/api/update.sig` | The program offered as an update, and its signature |
| `GET /api/debug/net` | What the discovery sees: interfaces, groups joined, gateways and how asking them went, when each player's last beacon came |
| `GET /api/debug/stacks`, `/api/debug/log` | Every goroutine's stack; the log's last 2 MB (Windows) |

### Discovery

- **Beacon** (`peer/beacon.go`): a JSON `peer.Announce` prefixed
  `multiplayer1 `, sent to `239.255.47.100:47100` every 5 s
  (`beaconEvery`), on every interface that is up, running and
  multicast-capable (a VPN tunnel is not), and at once when the name or
  library version changes.
- `Hello` on start (three times over the first seconds, and again when an
  interface comes up) makes the others answer at once. `Bye` on quit.
- A beacon late by 7 s (`lateAfter`) gets its sender asked on its port
  (`keepAlive`); the answer counts as a beacon (`Registry.Answered`), so a new
  library is heard of even where no beacon ever comes. Silent *and* not
  answering for 15 s (`offlineAfter`) means offline (`Registry`).
- Players named by address (setting `peer_addrs`) are asked `/api/info`
  every 5 s instead.
- The multicast group is joined again every minute (IGMP snooping forgets
  members nobody asks about) and on interfaces that come back.
- **Asking is telling:** every `/api/info` request from a player carries its
  beacon in the header `X-Multiplayer-Announce`, so the asked player learns
  of the asking one over TCP.
- **The gateway is asked too** (`peer/gateway.go`): in a phone's hotspot the
  phone is every guest's gateway, and multicast may not get through. One
  `/api/info` to its port 47100 makes both know each other. Never on a timer -
  at home the gateway is a router that is no player - but once per reason
  (`Network.Look`, `lookNew`): the start, a gateway that was not there 5 s ago
  (read from the system's routes, no traffic), the app coming to the front on a
  phone, the Sources tab being opened. A refusal holds until the next one; no
  answer at all is retried twice. Not asked: public addresses, VPNs, and on
  Android anything but `wlan*` (the mobile operator).
- The beacon's socket is opened without a network, and joins the group when an
  interface turns up. `net.ListenMulticastUDP` fails without a default route,
  and a player started offline then had no beacon until its next start.
- Android may refuse `net.Interfaces` (it binds a netlink socket and lists the
  links). The interfaces are then read from an address dump without `bind`
  (`gateway_linux.go`). Without them the beacon goes to the default network
  only, which on a phone making a hotspot is the mobile one.
- Where players were found is kept (setting `peer_last`) and asked at the
  next start.
- `Announce.Run` is new per start. The same id with another run is a
  restart (found anew, port asked again), or, with the own id, a copy of
  this database elsewhere, which is logged.
- Some firewalls drop multicast until UDP 47100 is open; unicast to the own
  address still goes through.

### Reachability

A beacon gets through a firewall that blocks TCP. So a player found is
first asked `/api/info` (`peer.probe`, 3 s). No answer makes it
`Unreachable` (`Peer.Usable` false: grey, not steerable, its card says why
and names the port), and it is asked again every 5 s. Its library is copied
only once its port answers (event `Reachable`).

Test instances send beacons into the real home network: the everyday
players find them and add them as sources. `-multicast=false` prevents it.

### Copying another player's library

- Another player is a source `multiplayer://<id>` (`db.AddPeer`), created
  when it is found unless its id is in the setting `hidden_peers`. Sources
  `justplay://` (the program's old name) are dropped at open
  (`dropOldPeers`).
- Its library (`/api/library`, `db.Export`: own folder and share sources
  only; no stations, no copies of others, no credentials) is copied in by
  `scan/peer.go` under a top folder with its name.
- A copied path is `<owner's source id>/<path there>`. The hierarchy
  queries (`SubFolders`, `TracksUnder`) find songs by path range, so this
  keeps them working, and the same pair is the song's network key
  (`db.Key`, `KeyOf`, `Resolve`).
- Unchanged songs are only touched; silence bounds come along.
- **A track id is only good until songs are removed**: SQLite gives the ids
  of removed songs to new ones. Whoever keeps songs by id forgets them then:
  `db.KeyOf` (keeps the keys), `Player.Reload`, and a virtual player's leader
  (`forgetRemoved`, by `db.Removals`), which also takes them off its Walze.
- The ETag is `db.LibraryVersion`: start time + a counter bumped by changes
  to **own** sources only. Copying another's library must not bump it, or
  two players fetch from each other forever. A 304 ends the scan without a
  sweep (`errUnchanged`).
- Peer sources are not scanned on start, only when heard from.
- The version holds still while an own source is scanned (`db.Scanning`)
  and moves once the last scan ends: a scan commits per folder, and a share
  of 17 000 songs bumped it every 2 s.
- A new version heard while a copy runs does not cancel it (`scan.Again`:
  finish, then once more). With `Start`, the copy began anew with every
  beacon and never ended.

### Reading another player's song

- A peer's song is read through `source.HTTPFile` (range requests; one
  response is read on while reading goes straight on) from
  `/api/file?s=&p=`.
- The owner serves only songs of its library (`db.OwnTrack`) through
  `Player.OpenSong`, also from a source it has marked unreliable: the mark
  is for that player's own playing, and a leader that owned the song would
  otherwise refuse it to every member.
- `source.PeerAddr` (set by `peer.Network`) gives the address. Offline is
  `source.ErrOffline`, and the player skips the song.
- The UI greys a peer that is offline (`u.offline`) and refuses taps and
  drags on its songs.

### Steering

- `/api/events` streams the whole `netapi.State` as server-sent events
  after every change (coalesced over 100 ms) and every 5 s.
- `/api/control` takes a `Command`. Rows carry `Player.rev` (bumped by
  every change through `Player.do`); a command with a stale one gets 409.
- `peer.Remote` implements `ui.Controller` over these two (see
  [steering another player](#steering-another-player)).
- `peer.Remote` sends its commands one after the other (`drain`). Each on a
  goroutine of its own, they overtook each other on a slow WLAN. Of the
  volume and the speed (`spin`) only the last one waiting is sent, and a
  command that waited more than 5 s (`staleAfter`) is dropped.

## Virtual players

A virtual player has members (players on the network) and a Walze of its
own. Every member plays its songs at the same moment.

- One member **leads** (`virtual/leader.go`): it keeps the Walze and turns
  every button press (`buttons.go`) into a plan (`plan.go`): which song is
  heard from when, in the leader's clock. `takeover.go` starts a leader
  where the last one was.
- The **members** follow the plan (`member.go`). Each measures its clock
  against the leader's (`clock.go`) and hands the plan to its engine as an
  `audio.Lane`, which plays it on the sample.
- A member in several virtual players plays the one chosen last
  (`arbiter.go`).
- `Service` (`service.go`) ties it together. It decides who leads
  (`leading.go`), keeps the definitions (`defs.go`) and speaks HTTP
  (`http.go`).

### Definitions

- A definition (`virtual.Def`: name, members with `Gain` and `LatencyMs`)
  is kept on every player that hears of it (table `virtuals`). A higher
  `Ver` wins, then the larger `By`. Deleting leaves a `Deleted` definition
  behind, so the deletion spreads.
- "Play on" lists only the virtual players this player is a member of with
  another member online (or none other yet), and the one steered
  (`Service.Present`, `ui.virtualsHere`). A phone or laptop carries the
  definitions of its house to the next one; each place keeps its own, and
  the same names are allowed.
- The beacon (and `/api/info`) carries `VPs` (`"id:ver,…"`), `Plays` (what
  the speakers play) and `Leads`. A newer version is fetched from
  `GET /api/virtuals`.

### The leader

The leader is the member that announces it leads (`Leads`,
`"id:term,…"`). `pickLeader` chooses:

1. A member that is not a phone before a phone. A phone that lost the WLAN
   in a pocket leads alone with a newer term, and must not take the party
   over when it is back.
2. Then the highest term. A new leader takes one above every term heard of.
3. Then the smallest id.

Nobody leading: the smallest id online that is not a phone
(`Announce.Mobile`, set only by Android builds); a phone only if nothing
else is online.

- A player leads only after `grace` (6 s) from its start.
- Phones freeze in pockets. A gap of over 5 s in `Service.loop` (wall or
  monotonic clock) makes a player hand on what it led and wait `grace`
  again (`thawed`). A stale leader that thaws later loses on term.
- `reconcile` runs under `recMu`. Unserialised, the loop and a network
  change both started a leader.

### Plans

- The leader keeps a `queue.Walze` and turns every command into a plan:
  `netapi.Virtual` with `Seg`s (Origin, From, FadeIn, Until, FadeOut, End,
  in its own clock).
- Commands take effect a little ahead, plus the largest member latency:
  `leadPause` (250 ms, nothing to load), `leadLoad` (800 ms, a song to load
  on every member), `leadStart` (1 s, the first song, also a connection to
  open).
- The next song is planned onto the sample the current one ends.
- `Chosen` counts the presses that choose (play from pause, play now, jump,
  next, prev, seek, test).
- State streams from `/api/virtual/{id}/events`; commands go to
  `/api/virtual/{id}/control`. A player that does not lead answers 409.
- The event stream ends when the leading ends. Kept open, it sent a stopped
  leader's last state on, and members played its plan for ever, deaf to the
  next leader.
- A new leader takes over from the last state (`restoreState`, times mapped
  onto its clock), or from the table `virtual_state`.
- `GET /api/virtual/{id}/member` shows how a player stands (leader seen,
  term, its member's plan with positions), for debugging.

### Starving and offline owners

- A member that starves on a stretch (`Engine.LaneStarving`, the same
  measure as a player's) sends the leader `{op: "starving", seg, from}`
  once.
- The leader acts only if that stretch is still `main` and **at least half
  of the members playing it** said so (`leader.starving`). One member alone
  is that member's problem: a PC restarted mid-mix once paused six players.
- It then calls `fallBack`: the held song, else `prior` (noted by jump,
  next, prev; cleared when a song ends by itself) with `FadeResume`, else
  pause. It marks the source (`library.MarkUnreliable`), and
  `nextPlayable`/`advance` pass over songs of marked sources.
- A song whose owner is offline (`library.Reachable`) falls back the same
  way once it starts: no member could read it, and a mix of an hour would be
  an hour of silence. It is not chosen; the arbiter stays.

### The clock

- NTP-like over UDP on the HTTP port (packets tagged `mpclock1`): bursts of
  8 every 2 s, the best round trip per burst, a line through the better half
  of 60 points (offset and drift; drift over 500 ppm is noise). HTTP
  `/api/virtual/clock` if UDP fails.
- The beacon's socket holds UDP 47100 on every address, so with the HTTP
  server on 47100 the clock's own socket cannot bind. The beacon answers
  `mpclock1` packets itself (`Network.HandleUDP`).
- A member measures the clock of the leader its state names (`syncWith`),
  and retries if that leader could not be reached at first.
- `-clock-skew` and `-clock-drift` fake an offset to test on one machine,
  where every instance would otherwise share the clock.

### Members

- A member follows the leader's stream (`peer.Remote` on another path),
  loads the songs itself (`player.LoadSong`, its own or through the owner)
  and hands the plan to the engine as an `audio.Lane`.
- While a new leader's clock is measured, the old plan plays on by the old
  clock (`handover`).
- `peer.eventClient` waits 5 s at most for an answer: a frozen process's
  port still accepts connections and then never answers.
- Putting a plan together and handing it to the engine is one step
  (`member.pushMu`), and so is taking the speakers away. Otherwise a plan
  from before could reach the engine after `deactivate`, and the virtual
  player sounded on.
- A member puts a loaded song where the plan will be (`Song.PrepareLane`,
  0.5 s early) before handing it over, so joining mid-song seeks outside the
  engine's lock.

### The lane

`audio/lane.go` plays a plan on the sample.

- A sample clock (moving average of buffer times) says when `out[0]` is
  heard. Output latency (150 ms with a sound card, `outputBuffer`) and the
  member's latency are added.
- Each stretch runs through a `beep.Resampler` whose ratio corrects up to
  0.2 % (`maxCorrection`, over 5 s). Beyond 30 ms (`jumpOver`) it jumps
  with a crossfade. A stretch more than 50 ms late (`lateJoin`) fades in.
- A jump forward of up to 3 s decodes and drops samples (`skipMax`) instead
  of calling the decoder's Seek. A FLAC seek decodes from the file's last
  seek point (3.5 MB for a 96 kHz song), over the network and under the
  engine's lock, and the lane stuttered in a loop of late, jump, late.
- Gain is the virtual player's volume times the member's gain, separate
  from the player's own volume.

### The arbiter

- The arbiter keeps a "chosen last" list (setting `virtual_order`, the own
  Walze as `-`) and gives the speakers to the first entry that sounds.
- Leaving the own Walze calls `player.Hold` (fades like pause, remembers
  whether it played). Going back calls `Release` (4 s fade in) only if it
  did.
- Coming back to another virtual player fades in over 4 s.

## Self-update internals

Code: `internal/update/self.go`, `selfupdate.go`. `-self-update` is on by
default on Linux and Windows (not Android). The Pis add
`-update-when-quiet` in `deploy/pi/xinitrc`. The program's file is
`os.Executable` with links followed, read at start. A folder the user may
not write to (a package in `/usr/bin`) takes no updates.

### No internet, no polling

A newer program is put on one machine by hand (`tools/deploy-pi.sh` or
`deploy-pi.ps1` for a Pi, `tools/install-dev.sh` into `~/go/bin` on a
development machine). The others hear of it the way they hear of everything
else. `Network.OnPeer` hands on the events `Found`, `Reachable` and
`Offers` (a player's version or `Announce.Upd` changed); `main` also walks
the players found before the handler was set.

### Offering

- `Announce.Upd` is `arch@version` of the newest signed program the player
  has: **in the file on disk**, not the running one. On a Pi it may be the
  one fetched and waiting for quiet: it is passed on before it is
  installed, so a round takes one download, not 5 min of quiet and a
  restart.
- `Self.Offer` (called for every beacon and `/api/info`) stats the program
  and its `.sig` at most once a second and checks them again in the
  background when either changed. So a build put into `~/go/bin` is offered
  without a restart, and a player that just fetched one passes it on.
- `/api/update.sig` serves the signature bytes as checked. `/api/update`
  serves the file only while it is the same one (inode, size, mtime).
- At most `serveMax` (2) downloads at once. One more gets 503 at once,
  not a place in a queue.

### Fetching

- `Self.Heard` starts the fetch loop when the arch is this machine's
  (`linux-arm64`, `linux-amd64`, `windows-amd64`), the version is newer than
  everything known here (running, on disk, put there, staged) and it is
  neither in `rejected` nor failed here. Versions are build stamps
  (`2026-12-12.1430`, with seconds from `install-dev.sh` and the exe
  scripts) and compare as text; `dev` never takes part.
- The loop asks **every** player that offers the newest version
  (`SetSources`: the list of players), in random order. All busy, it waits
  5 s give or take half and asks again, for as long as anyone offers it. A
  player whose download failed is left alone for 1 min, doubling up to an
  hour. An offer heard while the loop runs wakes it.
- Why: a simulation showed that the first design (fetch from the one heard
  of, queue there, give up after three 5-min tries) made every player that
  hears the same beacon queue at the same player: about 57 per 17 min,
  linear, roughly 1 400 years for all the world's households instead of
  about an hour. With 4–5 Pis on one network it made no difference.
- The download goes into `.multiplayer.new-*` next to the program (unique:
  players on one machine share `~/go/bin`), is verified, then started once
  with `-version` (`tryRun`). A program for another system (loader, glibc)
  is signed as well as any. One that does not answer its version is not
  installed and not fetched again in this run.

### Installing

- Installing runs under `.deploy.lock` (flock, also taken by `deploy-pi`
  and `install-dev`) and is skipped if the file in place is as new by then.
- **Desktop:** rename over the program and its `.sig` at once, also while
  playing. The running player goes on; the new one is used from the next
  start.
- **Windows** (`swap_windows.go`) neither overwrites nor deletes a running
  exe, but renames it. The own exe goes aside as `.MultiPlayer.exe.old`
  (put back if the second rename fails), which `clean` deletes at the next
  start. A download there ends in `.exe` (`.MultiPlayer.exe.new-*.exe`), or
  the try with `-version` could not start it; that try runs with
  `CREATE_NO_WINDOW` (`quietly`). The lock is `LockFileEx`, and
  `.deploy.lock` is removed after use and at start (no script shares it
  there).
- **Pi** (`-update-when-quiet`): waits until nothing has been heard here and
  no virtual player sounded on any member for 5 min (checked locally every
  10 s, only while an update waits) and nobody is fetching from it. Then:
  `multiplayer.old` as a hard link, rename, `trial` with the version, and
  quit as on SIGTERM; systemd restarts it.
- `xinitrc` appends a line to `trial` per start. At the fourth start it
  puts `multiplayer.old` back and writes the version into `rejected`. The
  player deletes `trial` after a minute. `deploy-pi` deletes it too: a
  program put on by hand is on no trial.

### Signing

- Ed25519, by `tools/sign-update`, called by `build-linux.sh`,
  `build-linux.ps1`, `build-exe.sh`, `build-exe.ps1` (`-arch
  windows-amd64`) and `install-dev.sh`. The message covers version, arch and
  SHA-256, so a genuine old program cannot be passed off as new.
- The private key is never in the repository. `sign-update` reads it from
  `-key`, else `$MP_UPDATE_KEY`, else `multiplayer/update.key` in
  `os.UserConfigDir()`.
- The build scripts link its public half in with
  `-X multiplayer/internal/update.PubKey=…`. Empty, self-update is off
  (`Self.Start`). So is a build without a version stamp.
- The signature keeps out a guest in the WLAN who hands every player a
  program of their own. A lost key means redeploying every player by hand.
- On a development machine, `tools/install-dev.sh` replaces the plain
  `go build` and copy into `~/go/bin` (a `dev` build there takes no part).

## Android

The same program runs on Android, built by `fyne package`
(`tools/build-android.sh`, see [building](building.md)).

- **Updates** (`internal/update/update.go`, `internal/ui/update.go`): the
  app reads `MultiPlayer.json` of the latest GitHub release (`update.Base`,
  published by `tools/release.sh`) on start and when it comes to the front,
  at most hourly. A newer build shows a button along the bottom of the
  window. It downloads the APK into MediaStore Downloads and starts the
  installer (JNI, Android 10 and later); the next start deletes the APK.
  That needs `REQUEST_INSTALL_PACKAGES`, so the build writes
  `cmd/multiplayer/AndroidManifest.xml` from `deploy/android/` (the fyne
  tool's own manifest plus that permission). Fyne copies a custom manifest
  verbatim, so the script fills in version and build.
- **Database** in the app's storage (`cmd/multiplayer/dbpath_android.go`):
  Go's home directory on Android is `/sdcard`, which the app may not write.
  That needs the Fyne app before the database, hence `ui.App` (made once, on
  first use; on the desktop still only inside `ui.Run`).
- Android counts as `linux` for Go: `internal/mouse` and `internal/screen`
  are built in, but run only with `-grab-mouse`/`-blank-after`, which a
  phone never gets.
- **Sound** goes to AAudio directly (`internal/audio/output_android.go`,
  loaded with `dlopen`: the API-21 NDK has no libaaudio), with blocking
  writes in whole bursts. Not through beep's speaker: oto's Android code
  fetches three device buffers at once and fills what beep's player lacks
  with silence. A test phone's burst was 100 ms, so it stuttered throughout
  while AudioFlinger counted no underruns. Without AAudio (before Android
  8) it falls back to oto.
- **Storage permission:** reading `/sdcard/Music` needs
  `READ_EXTERNAL_STORAGE` granted at run time; fyne only puts it into the
  manifest. `cmd/multiplayer/storage_android.go` asks through JNI on start
  and rescans the folder sources once granted.
- **Sizes and keyboard:** see [sizes and threads](#sizes-and-threads) and
  [keyboard](#keyboard).
- The log goes to logcat (`adb logcat -s multiplayer`); stderr leads
  nowhere.

## Windows

- The exe is built without a console (`-H windowsgui`), so stderr leads
  nowhere. The log goes to `multiplayer.log` next to the database
  (`logout_windows.go`), set aside as `.old` past 5 MB at a start.
  `GET /api/debug/log` serves its last 2 MB and `GET /api/debug/stacks`
  every goroutine's stack: a Windows PC has no ssh to look with.
- The database defaults to `%APPDATA%\multiplayer`. The remote socket
  falls back next to it (Go supports AF_UNIX on Windows 10 1803+).
- `screen` finds no backlight, so blanking stays off.
- Self-update: see [installing](#installing).

## cgo: FFmpeg and Opus

- **Opus** goes through libopusfile (`internal/audio/opus.go`), reading
  through callbacks (`cio.go`) from the song's stream behind a
  `cgo.Handle`. Output is always 48 kHz stereo; the engine resamples.
- **FFmpeg** (`internal/audio/ffmpeg.go`) plays M4A (AAC, ALAC; also `.mp4`,
  `.aac`), APE, WMA, MPC and Ogg (`.ogg`, `.oga`), read through a custom
  AVIOContext with the same callbacks. All per-packet work is in the C
  preamble. A seek goes back to the frame before and drops samples up to
  the exact position (`skip_to`, `swr_drop_output`).
- FFmpeg is configured with only the demuxers and decoders in
  `FFMPEG_FEATURES` (`deps/build.sh`), for radio also mp3, aac (ADTS) and
  ogg, so the static archives stay small. A change there rebuilds FFmpeg.
  There is no network in FFmpeg: radio is fetched in Go.
- **Ogg does not use beep's Vorbis decoder.** Its Seek reads every page
  header from the file's start (3 848 reads over 8.7 MB for 200 s into a
  song), under the engine's lock, over the network. A member joining
  mid-song froze sound and window, starved, and paused the virtual player.
  FFmpeg bisects: 19 reads. FFmpeg also plays Opus or FLAC in an `.ogg`.
- MP3, FLAC and WAV use beep's pure-Go decoders. A new format is one entry
  in `decoders` (`audio/decode.go`); the scanner picks it up from
  `Supported`.
- Nothing but GL, X11 and ALSA (and Wayland on Linux builds) is linked
  dynamically; check with `ldd`.
- Build for the Pi with `-tags gles`.

## Testing tools

- `tools/vtest DIR MUSIC` makes test databases A, B, C (ids `a0…`, `b0…`,
  `c0…`, `peer_addrs` of each other, ports 47101–47103, all in the virtual
  player "Party").
- `-record FILE.wav` writes the engine's output instead of the sound card,
  and `FILE.wav.start`, the time of day of its first sample.
  `tools/synccheck A.wav B.wav …` cross-correlates such recordings and
  prints the offsets in ms.
- Freeze a test player with `kill -STOP`, thaw it with `-CONT`. `-record`
  writes silence for the time stopped instead of rushing the engine.
- Test instances need `-multicast=false` and `peer_addrs`, or they announce
  virtual players to the real house.
- `TestPlayingFitsThePi` checks the Playing tab against 800x480.
- See also [building: testing several players](building.md#testing-several-players-on-one-machine).

## Open points

| Point | Status |
|---|---|
| Kitchen hardware (board, display, audio out) | Designed for 800x480 and the ALSA default device |
| Formats | MP3, FLAC, Opus, Ogg, WAV, M4A, APE, WMA, MPC play; AIFF, WavPack and DSD are counted per source |
| SMB | Written, not yet tested against a real share |
| Internet radio | MP3, AAC and Ogg, tested against local test servers; HLS not supported |
| Network (other players) | Discovery, copying, playing and steering tested with two instances on one machine and between two Linux PCs. Needs TCP and UDP 47100 open on both. Not yet with the Pi |
| Phone hotspot | Players find each other in a real one (tried 22.12.2026), and asking the gateway is covered by tests (`gateway_test.go`). Why multicast alone failed there is not measured: ask the phone's `/api/debug/net`. Guests of one hotspot find each other by multicast only. Without internet in the hotspot, a guest phone may prefer its own mobile network and not reach the host |
| Multicast on Windows | Two players on one Windows machine sharing UDP 47100 not checked |
| Virtual players | Tested with three instances on one machine, no sound card (`-record`): within 0.1 ms, also with a faked 300 ms / 80 ppm clock and through a leader handover. Not yet on real devices, sound cards, WiFi or Bluetooth. Output latency of PulseAudio, PipeWire and Windows unknown; Android counts its AAudio buffer plus one write, not what the device adds |
| Android | Plays smoothly through AAudio on an Android 16 phone. A phone stops playing when it freezes in a pocket (a foreground service would keep it going; not done). Songs owned by a frozen phone cannot be read by the others |
| Self-update on Windows | Tried between two Windows PCs: aside, swapped, `.old` gone after the restart |
| Analysis speed on a Pi 3 | About 0.3 s per 20 s song on a desktop PC; expect roughly 10x on a Pi 3 |
