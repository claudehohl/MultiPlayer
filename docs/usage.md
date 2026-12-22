# Using MultiPlayer

The interface has three tabs: **Playing**, **Search** and **Sources**. Every
button is a finger high, and the text can be read from two steps away.

## Volume

- The slider top right, next to the tabs, is there on every tab.
- It acts while you drag, not only when you let go.
- It works in software. On a Pi, set the ALSA volume to maximum once with
  `alsamixer`.

## Playing

- Artist, title and time at the top; below them previous, play/pause and
  next; the position bar at the very bottom.
- **Previous** goes back to the start of the song after its first 3 seconds.
- **Position bar:** a tap jumps there. While you drag, the player jumps only
  when you let go.
- **Hold next to spin:** the song plays at 2x, up to 10x as your finger moves
  right, higher in pitch like a record. Let go and it plays on from there.
  A tap is still "next".

### Internet radio on the Playing tab

- Artist and title come from what the station sends ("Artist - Title", split
  at the first dash). Where the time would be, the station's name and how
  long you have been listening ("Radio X · 12:34").
- "Buffering…" means the player is still loading; "No connection" means the
  station cannot be reached, and the player keeps trying.
- The bar shows how much is loaded ahead (up to 10 seconds). It does not
  react to taps: there is nothing to jump to.
- Pause and play go back to live, not to where you paused.

## Search: library and Walze

The library is on the left, the *Walze* (the play queue, German for
"roller") on the right.

- **Library:** works like the old iPod menu. The folders of one level on the
  left, the content of the chosen folder on the right. A folder tapped on the
  right slides to the left; "Parent folder" goes up.
- **Search field:** a tap opens the on-screen keyboard. Hits appear at once:
  folders on the left (by name), songs on the right (by artist, title, album
  and file name). Searching for "radio" finds all stations.
- **Double tap a song:** it plays at once at full volume, and what played
  before fades out underneath it over 500 ms. When the spontaneous song ends,
  the interrupted one fades back in over 4 s, where it went quiet.
- **Drag to the right:** a song or a whole folder goes onto the Walze. Upper
  half: as the next song. Lower half: at the end. Vertical swipes scroll.
- **Walze:**
  - Played songs are greyed out at the top; the current song is highlighted.
  - A double tap plays the song at that row.
  - Reorder with the grip on the left of each row. Dragged out to the left, a
    song leaves the Walze.
  - Scrolled to the very top, "Clear … played songs" removes all played songs
    after asking.
  - "Stop at the end" or "Repeat" decides what happens after the last song.

## Sources

- Add folders on the machine or Windows shares (`smb://`). User name and
  password of a share never leave the player.
- Every source is scanned at once in the background, and again at each start.
- Files the player cannot play are counted and shown here (AIFF, WavPack,
  DSD).
- Playable: MP3, FLAC, Opus, Ogg Vorbis, WAV, M4A (AAC and ALAC, also `.mp4`
  and `.aac`), Monkey's Audio (`.ape`), WMA and Musepack (`.mpc`).

### Internet radio

- "Add Source…" → "Internet radio": a name and a stream URL. A playlist URL
  (`.m3u`, `.pls`) works too; the player takes the first stream in it.
- "Test" plays one second into nothing and says what the station sends
  ("Works: MP3 · 128 kbit/s · now: …"). With the name still empty, it fills
  in the name the station gives itself.
- Every station is a source of its own and appears in the library. Search,
  double tap and dragging onto the Walze work as for a song.
- A station never ends: the Walze moves on only with "next".
- Formats: MP3, AAC/AAC+ and Ogg (Vorbis, Opus, FLAC). HLS (`.m3u8`) is not
  supported.
- A station connects only when it plays, not at start.

## Other players on the network

- Every player has a name: "Sources" → "Rename", or `-name Kitchen` at start.
  Without one it is called like the computer.
- Players find each other. Another player appears on "Sources" as a card of
  its own, and in the library as a folder with its name, holding its music.
  - Only music from folders and shares is shared, not stations and not what a
    player has from others.
  - A song of another player is read over the network as it plays.
  - When the music there changes, the list is fetched again; "Sync" does it
    now.
  - A player that is off stays in the library, grey and "offline". Its songs
    on the Walze are skipped.
  - "Hide" takes a player's music out of the library until "Show again".
- **Steering another player:** once one is online, the tab row has a button
  with a player's name. Tap it and choose. Playing tab, Walze, volume and
  buttons now act on the other player; the tab row turns brown. Library and
  Sources stay your own: a double tap or a drag sends the song there. If the
  other player goes away, the buttons come back here after a few seconds.
- **Who may listen and steer:** every device in the home network, without a
  password. Requests from outside the private ranges (10.x, 172.16–31.x,
  192.168.x, fc00::/7) are refused. `-listen ""` keeps a player off the
  network entirely.
- **Ports:** TCP and UDP 47100. A beacon goes to the multicast group
  239.255.47.100 every 5 seconds. Open both ports in the firewall (on
  Windows: allow for private networks when asked). If the beacon arrives but
  the TCP port does not, the player is grey and its card names the port.
- **On the road, with a phone's hotspot:** one phone makes the hotspot, the
  others join it, and MultiPlayer runs on all of them. A player asks the phone
  with the hotspot by itself when it joins. If that phone started MultiPlayer
  later and does not show up, open the "Sources" tab, or on a phone leave the
  app and come back: that asks again.
- **Wi-Fi without multicast:** "Add Source…" → "Player by address", for
  example `192.168.1.20` (port 47100 if none is given). It is then asked
  directly every 5 seconds.

## Virtual players: the same music on several players

A virtual player plays one Walze of its own on several players at once, in
sync. For example "Party" with living room, laptop and garden.

- **Create:** the chooser in the tab row → "New virtual player" → a name. The
  player you create it on is a member. Every player on the network sees it
  within a second and may change it.
- **Change:** chooser → ⚙ next to the virtual player.
  - "Add player" adds a player, also this one. The bin on its card removes it.
  - "Duplicate" copies the members with their settings under a new name, with
    an empty Walze.
  - **Volume** is a player's share of the volume: each plays total × share.
  - **Latency** says how late a player's speaker sounds, from −200 to
    +1000 ms. A Bluetooth speaker is often 150–300 ms late; the player then
    sends everything that much earlier. Its own sound card's buffers are
    counted already.
  - The sliders are locked (grey) so you can scroll the page. Tap one to
    unlock it; it locks again 5 seconds after the last touch.
  - "Test sound" plays a click per second on all members. Set the latencies
    until the clicks fall together.
  - "Delete" deletes the virtual player on all players.
- **Steer:** chooser → tap the virtual player. The tab row turns petrol blue;
  the members are listed under the song, ▶ at those playing it.
- **What a player's speakers play:** what was *chosen* last – play from
  pause, a song tapped, next, previous, seeking, the test sound. Editing the
  Walze and the volume do not count.
  - What the player played before fades out like pause, and fades back in
    over 4 s once no virtual player plays any more (only if it played).
  - A player in two virtual players switches to the one chosen last; the
    other plays on elsewhere. When that one pauses, it goes back to the first.
- **Leader:** one member leads, preferably not a phone. If it goes away or
  freezes (a phone in a pocket), another takes over after 15 s, without a
  pause.
- **Limits:** home network only; no radio on a virtual player's Walze.
- **A source that cannot keep up** (a guest leaving with their phone): the
  player goes back before the music stalls – to the song the guest
  interrupted, else to the song before at its place, else it pauses. Songs of
  that source are skipped for 30 seconds. This holds for single players and
  for virtual players (all members together); not for files on the player's
  own disk.

## Mouse on the Pi

With `-grab-mouse`, a USB mouse steers the player on every tab, without a
pointer: left button play/pause, right button next song, wheel volume (5 % a
step). X never sees the mouse, so a click hits nothing on screen; a click also
wakes a dark display.

On the desktop the mouse works as usual. On the Playing tab a right click on
empty space is "next", and the wheel sets the volume.

## Display

With `-blank-after 2m` the display goes dark after two minutes without a
touch. A tap wakes it without triggering anything.

## On the desktop

The player also runs in a window. `deploy/desktop/install.sh` copies the
program to `~/.local/bin` and adds a menu entry, so the file manager offers
"Open with → MultiPlayer" for MP3, FLAC, Opus, Ogg, WAV and M4A.

- An opened file plays at once as a spontaneous song. A song that played
  before comes back afterwards at its place; a paused one comes back paused.
- Songs or folders dragged onto the window go to the end of the Walze
  (folders with their subfolders, sorted by path).
- If the player is already running, it takes the file; no second one starts.
- Opened and dropped files do not enter the library and are gone from the
  Walze after a restart.

Options: `-fullscreen`, `-blank-after 2m` (default 0: stays on), `-name`,
`-db PATH`, `-listen :PORT`, `-no-audio`, `-debug`, `-version`. The database
is `~/.local/share/multiplayer/multiplayer.db` on Linux and
`%APPDATA%\multiplayer\multiplayer.db` on Windows; on Windows the log is
`multiplayer.log` next to it.

## Android

The same program runs on a phone, mostly to steer the other players.

- Install `MultiPlayer.apk` from the
  [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest)
  (open the link in the phone's browser). It is signed with a test key, so
  Play Protect may warn.
- Updates: the app looks for a newer build on start and when it comes to the
  front, at most hourly. A button "Install update (build N)" appears at the
  bottom; a tap downloads and installs it. "Check for update" on "Sources"
  looks at once.
- Everything is drawn smaller than on the kitchen display, so library and
  Walze fit side by side. The search field brings the phone's own keyboard.
- Many phones filter multicast. If the phone does not find the players, add
  them by address.
- A phone stops playing when it freezes in a pocket.
