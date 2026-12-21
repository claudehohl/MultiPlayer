# MultiPlayer on a Raspberry Pi

Part 1 gets the player running fast. Part 2 makes the Pi start directly
into the player. Part 3 explains how it works. Part 4 is for developers
who build and deploy from their own machine.


## Part 1 – Quick start (with desktop)

You need: Raspberry Pi 3 or newer, Raspberry Pi OS 64-bit with desktop.

1. Download two files from the
   [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest)
   into a folder of their own, for example `~/multiplayer/`:

       multiplayer-linux-arm64
       multiplayer-linux-arm64.sig    (needed for automatic updates)

2. Make the program executable:

       chmod +x ~/multiplayer/multiplayer-linux-arm64

3. Install missing libraries (one time):

       sudo apt install libgl1 libegl1 libgles2 libasound2t64 libxkbcommon0

   On an older OS the package is `libasound2`.

4. Start the player from a terminal on the desktop:

       ~/multiplayer/multiplayer-linux-arm64

   Full screen: `... -fullscreen`
   Name on the network: `... -name Workshop`

Good to know:

- Add your music in the app, on the "Sources" tab.
- The database is in `~/.local/share/multiplayer/`.
- The player finds other players on the same network automatically.
  If you use a firewall, open TCP and UDP 47100.
- Updates come automatically from the other players.
  For this, your user must own the folder.
- Show the version: `~/multiplayer/multiplayer-linux-arm64 -version`


## Part 2 – Kiosk: starts at boot, no desktop

Result: The Pi starts directly into the player, full screen. No login,
no desktop. If the player crashes, systemd starts it again.

Use Raspberry Pi OS **Lite** 64-bit. If you have the desktop version,
turn the desktop off first:

    sudo systemctl set-default multi-user.target

In the examples the user is `buddy`. Use your own user name.

1. Install X and the libraries:

       sudo apt install --no-install-recommends \
         xserver-xorg xserver-xorg-legacy xinit x11-xserver-utils \
         libgl1 libegl1 libgles2 libgl1-mesa-dri libegl-mesa0 libglx-mesa0 \
         libxkbcommon0 libasound2t64 alsa-utils avahi-daemon

2. Give the user access to sound, display and touch:

       sudo usermod -aG audio,video,input buddy

3. Put the program in place. Its name must be `multiplayer`: the unit
   stops the player by this name.

       mkdir -p ~/multiplayer
       cp multiplayer-linux-arm64     ~/multiplayer/multiplayer
       cp multiplayer-linux-arm64.sig ~/multiplayer/multiplayer.sig
       chmod +x ~/multiplayer/multiplayer

4. Let the user start X. Write `/etc/X11/Xwrapper.config`:

       allowed_users=anybody
       needs_root_rights=yes

5. Write the X session `~/multiplayer/xinitrc` and make it executable
   (`chmod +x`):

       #!/bin/sh
       D=$HOME/multiplayer

       # Turn off the X screen saver. If it is on, it swallows the first touch.
       xset s off; xset s noblank; xset -dpms

       # Go back after a bad update (see part 3).
       if [ -f "$D/trial" ]; then
         echo start >> "$D/trial"
         if [ "$(wc -l < "$D/trial")" -gt 4 ] && [ -f "$D/multiplayer.old" ]; then
           head -n 1 "$D/trial" >> "$D/rejected"
           mv -f "$D/multiplayer.old" "$D/multiplayer"
           if [ -f "$D/multiplayer.sig.old" ]; then
             mv -f "$D/multiplayer.sig.old" "$D/multiplayer.sig"
           else
             rm -f "$D/multiplayer.sig"
           fi
           rm -f "$D/trial"
         fi
       fi

       exec "$D/multiplayer" -fullscreen -blank-after 2m -update-when-quiet

6. Write the unit `/etc/systemd/system/multiplayer.service`:

       [Unit]
       Description=MultiPlayer
       After=network-online.target sound.target
       Wants=network-online.target

       [Service]
       User=buddy
       PAMName=login
       TTYPath=/dev/tty1
       Environment=HOME=/home/buddy
       ExecStart=/usr/bin/xinit /home/buddy/multiplayer/xinitrc -- :0 vt1 -keeptty -nolisten tcp -nocursor
       ExecStop=/bin/sh -c 'pkill -TERM -x multiplayer; while pgrep -x multiplayer >/dev/null; do sleep 0.1; done'
       TimeoutStopSec=10
       Restart=always
       RestartSec=3

       [Install]
       WantedBy=multi-user.target

7. Give tty1 to the player and start it:

       sudo systemctl disable --now getty@tty1
       sudo systemctl daemon-reload
       sudo systemctl enable --now multiplayer

From now on, manage the Pi over SSH:

    sudo systemctl restart multiplayer     # restart
    sudo systemctl stop multiplayer        # stop


## Part 3 – How it works

### Why xinit and no desktop

The player is the only window. You do not need a window manager.
`xinit` starts a bare X server on vt1, then it runs `xinitrc`.
The service runs as your user. `PAMName=login` gives it a login session.
Only with a session does it get the terminal vt1. For this reason getty on
tty1 must be off: if not, getty and X both try to use the terminal.
`xserver-xorg-legacy` with `Xwrapper.config` lets a normal user start X on
the console. Without the package, X stops with
"Cannot open virtual console".

### Clean stop

`ExecStop` sends SIGTERM to the player only, and waits for it.
The player then saves its queue and the position in the song, and fades
the music out. Then `xinit` stops the X server. Without `ExecStop`,
systemd stops X and the player at the same time. Then the music stops
abruptly.

### Updates

- `-self-update` is always on for Linux. The player hears about newer
  versions from the other players on the network. It gets them from
  there. It does not need the internet for this.
- Each program has an Ed25519 signature, in `multiplayer.sig` next to it.
  The player does not accept a program without a valid signature.
- `-update-when-quiet` waits until nothing has played for 5 min. Then the
  player replaces its program and stops. systemd starts it again
  (`Restart=always`).
- The old program stays as `multiplayer.old`. The new version is written
  to `trial`. `xinitrc` adds a line to it at each start. After 1 min of
  run time the player deletes `trial`. If the player crashes three times
  before that, `xinitrc` puts the old program back at the fourth start.
  The version goes into `rejected`. The player never gets it again.
- For this, the user that starts the player must own `~/multiplayer/`.
- To replace the program by hand: stop the service, copy `multiplayer`
  and `multiplayer.sig`, delete `trial`, start the service.

### Options

| Option | Effect |
|---|---|
| `-fullscreen` | Full screen |
| `-name NAME` | Name on the network (saved; default: host name) |
| `-blank-after 2m` | Turns the display dark after 2 min without a touch. Needs a display with a backlight in `/sys/class/backlight` (for example the official DSI touch display). With HDMI this option does nothing. |
| `-grab-mouse` | A mouse controls the player: left button play/pause, right button next song, wheel volume. X does not see the mouse. |
| `-db PATH` | Other location for the database |
| `-listen :PORT` | Other HTTP port (default 47100; empty = no network) |
| `-no-audio` | No sound card (for tests) |
| `-debug` | More log output |

### Network

- Players find each other by multicast: 239.255.47.100, UDP 47100.
- Library, control and music go over HTTP on TCP 47100.
- Open both ports. If not, the player shows grey for the others.
- The server accepts requests only from private networks (10/8,
  172.16/12, 192.168/16).

### Sound

The player uses the ALSA default device. Use `aplay -l` to see the sound
cards. To use a different card, set it in `~/.asoundrc`, for example:

    defaults.pcm.card 1
    defaults.ctl.card 1

### Turn the display

If the display hangs upside down, turn the picture and the touch.

Picture: in `xinitrc`, before `exec`:

    xrandr --output DSI-1 --rotate inverted

`xrandr` shows the name of the output (for example `DSI-1`, `HDMI-1`).

Touch: write `/etc/X11/xorg.conf.d/99-touch.conf`:

    Section "InputClass"
        Identifier "touch rotated 180"
        MatchIsTouchscreen "on"
        MatchDriver "libinput"
        Option "CalibrationMatrix" "-1 0 1 0 -1 1 0 0 1"
    EndSection

### Log and troubleshooting

- The player writes its log to stderr. To keep it, add this to the end of
  the `exec` line in `xinitrc`:

      2>>"$D/player.log"

  The file has no size limit. Use this only to find a problem.
- After a crash, `crash.txt` is next to the database. At the next start
  the player writes it to the log and renames it to `crash.txt.last`.
- Each player shows the stack of all goroutines over HTTP:
  `curl http://PI:47100/api/debug/stacks`


## Part 4 – Deploying from a development machine

The repository has scripts that set up a Pi and put a new program on it
over SSH. The program is cross-compiled on the development machine; the Pi
builds nothing and only gets the runtime packages (X, Mesa, ALSA). Defaults:
host `multiplayer.local`, user `administrator`, key `~/.ssh/id_ed25519`.
The program goes to `/opt/multiplayer`, the database to
`/var/lib/multiplayer/multiplayer.db`, the unit is `multiplayer.service`.

From Windows (PowerShell):

```powershell
tools\provision-pi.ps1           # once: shows the Imager settings, sets up the Pi, first build
tools\deploy-pi.ps1              # every later update
tools\deploy-pi.ps1 -Install     # set up again; asks for the sudo password
tools\deploy-pi.ps1 -SkipBuild   # send the program in dist\ as it is
tools\deploy-pi.ps1 -PiHost 192.168.1.50   # by address instead of name
```

With a locked execution policy, start a script with
`powershell -ExecutionPolicy Bypass -File "<full path>\tools\deploy-pi.ps1"`.

From Linux:

```sh
tools/build-pi.sh                # -> dist/multiplayer-linux-arm64
tools/deploy-pi.sh HOST          # copy, install, restart
./deploy.sh --install user@pi.local   # the old way: build on the Pi (Go, swap, headers)
./deploy.sh user@pi.local
```

Raspberry Pi OS 13 gives the Imager's account no passwordless `sudo`, so
`-Install` asks for the password once. It writes
`/etc/sudoers.d/multiplayer`, after which restarting, stopping and starting
the unit need none, and every later deploy runs unattended.

The first cross build takes several minutes (sysroot, FFmpeg, Fyne); later
ones are quick. Building on a Pi 3 itself takes about 20 minutes.

`deploy/pi/xinitrc` turns the picture with `xrandr --rotate inverted`, and
`install.sh` writes the matching touch matrix to
`/etc/X11/xorg.conf.d/99-multiplayer-touch.conf`. For a display that hangs
the right way up, remove both. Logs: `journalctl -u multiplayer -f`.
