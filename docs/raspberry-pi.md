# MultiPlayer on a Raspberry Pi

Part 1 gets the player running fast. Part 2 makes the Pi start directly
into the player. Part 3 explains how it works. Part 4 is for developers
who build and deploy from their own machine.


## Part 1 – Quick start (with desktop)

You need a Raspberry Pi 3 or newer and Raspberry Pi OS 64-bit with desktop.

1. Make a folder for the player, for example `~/multiplayer/`. Download
   these two files from the
   [latest release](https://github.com/claudehohl/MultiPlayer/releases/latest)
   into this folder:

       multiplayer-linux-arm64
       multiplayer-linux-arm64.sig    (needed for automatic updates)

2. Make the program executable:

       chmod +x ~/multiplayer/multiplayer-linux-arm64

3. Install the missing libraries. Do this only once:

       sudo apt install libgl1 libegl1 libgles2 libasound2t64 libxkbcommon0

   On an older OS, use the package `libasound2` and not `libasound2t64`.

4. Start the player from a terminal on the desktop:

       ~/multiplayer/multiplayer-linux-arm64

   For full screen, add `-fullscreen`. To give the player a name on the
   network, add for example `-name Workshop`.

Good to know:

- Add your music in the app, on the "Sources" tab.
- The database is in `~/.local/share/multiplayer/`.
- The player finds other players on the same network automatically.
  If you use a firewall, open TCP and UDP 47100.
- The player gets updates automatically from the other players.
  For this, your user must own the folder.
- To see the version, use `~/multiplayer/multiplayer-linux-arm64 -version`.


## Part 2 – Kiosk: starts at boot, no desktop

Result: The Pi starts directly into the player in full screen. There is no
login and no desktop. If the player crashes, systemd starts it again.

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

3. Copy the program into its folder. Its name must be `multiplayer`,
   because the unit stops the player by this name.

       mkdir -p ~/multiplayer
       cp multiplayer-linux-arm64     ~/multiplayer/multiplayer
       cp multiplayer-linux-arm64.sig ~/multiplayer/multiplayer.sig
       chmod +x ~/multiplayer/multiplayer

4. Allow the user to start X. Write this text to
   `/etc/X11/Xwrapper.config`:

       allowed_users=anybody
       needs_root_rights=yes

5. Write the X session to `~/multiplayer/xinitrc`. Then make this file
   executable with `chmod +x`.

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

6. Write the unit to `/etc/systemd/system/multiplayer.service`:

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

7. Give tty1 to the player. Then start the player:

       sudo systemctl disable --now getty@tty1
       sudo systemctl daemon-reload
       sudo systemctl enable --now multiplayer

From now on, manage the Pi over SSH:

    sudo systemctl restart multiplayer     # restart
    sudo systemctl stop multiplayer        # stop


## Part 3 – How it works

### Why xinit and no desktop

The player is the only window. You do not need a window manager.
`xinit` starts a bare X server on vt1. Then it runs `xinitrc`.

The service runs as your user. `PAMName=login` gives it a login session.
The service gets the terminal vt1 only with such a session. For this reason,
getty on tty1 must be off. If it is on, getty and X both try to use the
terminal.

`xserver-xorg-legacy` with `Xwrapper.config` lets a normal user start X on
the console. Without the package, X stops with
"Cannot open virtual console".

### Clean stop

`ExecStop` sends SIGTERM only to the player, and waits for it. The player
then does these steps:

1. It saves its queue and the position in the song.
2. It fades the music out.
3. It stops.

Then `xinit` stops the X server. Without `ExecStop`, systemd stops X and the
player at the same time. Then the music stops abruptly.

### Updates

- `-self-update` is on by default on Linux. The player hears about newer
  versions from the other players on the network. It also gets the program
  from them. It does not need the internet for this.
- Each program has an Ed25519 signature. The signature is in
  `multiplayer.sig` next to the program. The player does not accept a
  program without a valid signature.
- With `-update-when-quiet`, the player waits until no music plays for
  5 minutes. Then it replaces its program and stops. systemd starts it again
  (`Restart=always`).
- For updates, the user that starts the player must own `~/multiplayer/`.

With `-update-when-quiet`, a new program is on trial first:

1. The player keeps the old program as `multiplayer.old`. It writes the new
   version to `trial`.
2. `xinitrc` adds a line to `trial` at each start.
3. If the new program runs for 1 minute, the player deletes `trial`. The
   trial is complete.
4. If the player crashes three times before that, `xinitrc` puts the old
   program back at the fourth start. It also writes the new version to
   `rejected`. The player never gets this version again.

To replace the program by hand:

1. Stop the service.
2. Copy `multiplayer` and `multiplayer.sig`.
3. Delete `trial`.
4. Start the service.

### Options

| Option | Effect |
|---|---|
| `-fullscreen` | Full screen |
| `-name NAME` | Name on the network. The player saves it. The default is the host name. |
| `-blank-after 2m` | Turns the display dark after 2 minutes without a touch. The display must have a backlight in `/sys/class/backlight` (for example the official DSI touch display). With HDMI, this option does nothing. |
| `-grab-mouse` | A mouse controls the player: left button play/pause, right button next song, wheel volume. X does not see the mouse. |
| `-db PATH` | Other location for the database |
| `-listen :PORT` | Other HTTP port (default 47100; empty = no network) |
| `-no-audio` | No sound card (for tests) |
| `-debug` | More log output |

### Network

- Players find each other by multicast: 239.255.47.100, UDP 47100.
- Library, control and music go over HTTP on TCP 47100.
- Open both ports. If they are closed, the other players show this player
  in grey.
- The server accepts requests only from private addresses: 10/8, 172.16/12,
  192.168/16, fc00::/7, link-local and loopback.

### Sound

The player uses the ALSA default device. To see the sound cards, use
`aplay -l`. To use a different card, set it in `~/.asoundrc`, for example:

    defaults.pcm.card 1
    defaults.ctl.card 1

### Turn the display

If the display hangs upside down, turn the picture and the touch.

To turn the picture, add this line to `xinitrc` before `exec`:

    xrandr --output DSI-1 --rotate inverted

`xrandr` shows the name of the output (for example `DSI-1`, `HDMI-1`).

To turn the touch, write this text to `/etc/X11/xorg.conf.d/99-touch.conf`:

    Section "InputClass"
        Identifier "touch rotated 180"
        MatchIsTouchscreen "on"
        MatchDriver "libinput"
        Option "CalibrationMatrix" "-1 0 1 0 -1 1 0 0 1"
    EndSection

### Log and troubleshooting

- The player writes its log to stderr. To keep the log in a file, add this
  to the end of the `exec` line in `xinitrc`:

      2>>"$D/player.log"

  The file has no size limit. Use this only to find a problem.
- After a crash, `crash.txt` is next to the database. At the next start
  the player writes it to the log and renames it to `crash.txt.last`.
- Each player shows the stack of all goroutines over HTTP:
  `curl http://PI:47100/api/debug/stacks`


## Part 4 – Deploying from a development machine

The repository contains scripts for two tasks:

- They set up a Pi.
- They put a new program on the Pi over SSH.

The development machine cross-compiles the program. The Pi does not build
it. The Pi gets only the runtime packages (X, Mesa, ALSA).

The scripts use these defaults:

| Item | Default |
|---|---|
| Host | `multiplayer.local` |
| User | `administrator` |
| SSH key | `~/.ssh/id_ed25519` |
| Folder of the program | `/opt/multiplayer` |
| Database | `/var/lib/multiplayer/multiplayer.db` |
| Unit | `multiplayer.service` |

### From Windows (PowerShell)

```powershell
tools\provision-pi.ps1           # once: shows the Imager settings, sets up the Pi, first build
tools\deploy-pi.ps1              # every later update
tools\deploy-pi.ps1 -Install     # set up again; asks for the sudo password
tools\deploy-pi.ps1 -SkipBuild   # send the program in dist\ as it is
tools\deploy-pi.ps1 -PiHost 192.168.1.50   # by address instead of name
```

If the execution policy blocks a script, start the script with
`powershell -ExecutionPolicy Bypass -File "<full path>\tools\deploy-pi.ps1"`.

Raspberry Pi OS 13 does not give passwordless `sudo` to the account from the
Imager. On such a Pi, `provision-pi.ps1` stops before the setup. Then use
`tools\deploy-pi.ps1 -Install`. It asks for the password once.

The setup writes `/etc/sudoers.d/multiplayer`. After this, you can restart,
stop and start the unit without a password. Thus every later deploy runs
unattended.

### From Linux

```sh
tools/deploy-pi.sh HOST               # build, copy, install, restart
SKIP_BUILD=1 tools/deploy-pi.sh HOST  # send the program in dist/ as it is
tools/build-pi.sh                     # only build -> dist/multiplayer-linux-arm64
```

`tools/deploy-pi.sh` does not set up a Pi. The old way sets up the Pi and
also builds on it. For this, it installs Go, swap and the headers on the Pi:

```sh
./deploy.sh --install user@pi.local   # set up, build, restart
./deploy.sh user@pi.local             # every later update
```

### Build time

The first cross build takes several minutes (sysroot, FFmpeg, Fyne). Later
builds are quick. A build on a Pi 3 takes about 20 minutes.

### Display and log

The scripts are for a display that hangs upside down. `deploy/pi/xinitrc`
turns the picture with `xrandr --rotate inverted`. `install.sh` writes the
matching touch matrix to `/etc/X11/xorg.conf.d/99-multiplayer-touch.conf`. If
your display hangs the right way up, remove the `xrandr` line and this file.

To read the log, use `journalctl -u multiplayer -f`.
