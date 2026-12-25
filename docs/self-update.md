# How the players update themselves

Players get a new program from each other. Each player takes only the
program for its own kind of machine:

- `linux-arm64`: the Pis
- `linux-amd64`: Linux desktops
- `windows-amd64`: Windows PCs

Android does not take part. The app gets its updates from GitHub releases.
Macs do not take part either. You must replace the Mac app by hand.

The players do not need the internet for this, and they do not poll. You put
a new program on **one** machine by hand. The other players hear of it from
the beacon and from the requests that go on anyway.

The update then spreads like a rumour. Each player that has the new program
passes it on at once, to at most 2 players at a time. Thus the number of
players with the new program roughly doubles in the time of one download.

## Rules

- **Offer:** A player offers the signed program **in the file on disk**. This
  is not always the program that runs. If you replace the file, the player
  offers the new program from the next beacon. A restart is not necessary.
- **Version stamp:** The stamp is the time of the build, for example
  `2026-12-12.1430`. `install-dev.sh` and the exe scripts add the seconds. The
  players compare the stamps as text. A program without a stamp never takes
  part. An example is a plain `go build` with the version `dev`.
- **Signature:** Each program has an Ed25519 signature in `<program>.sig`. It
  covers the version, the arch and the SHA-256 of the program. Thus nobody can
  present a genuine old program as a new one. A player never takes a program
  without a valid signature.
- **Public key:** The build links the public key into the program. The public
  key comes from the private key of the builder (see
  [building](building.md#signing-key)). Without a public key, self-update is
  off.
- **Test start:** The player checks the program that it fetched. Then it
  starts this program once with `-version`. The reason is that a program for
  another system (loader, glibc) can also have a valid signature. If the
  program does not answer, the player does not install it.
- **Source:** A player asks **every** player that offers the newest version,
  in random order, until it has the program. If all of them are busy (503), it
  waits about 5 seconds and asks again. If a download from a player fails, it
  does not ask that player for 1 minute. This pause doubles after each failure,
  up to one hour.

## Raspberry Pi

1. Put the program on each Pi by hand once (see
   [Raspberry Pi](raspberry-pi.md)). Only then does the Pi run with
   `-update-when-quiet`.
2. For each later update, put the new program on one Pi only.

The other Pis then do these steps:

1. They hear of the new program, fetch it and check it.
2. They pass it on at once.
3. They wait until **no music plays on them for 5 minutes** and no player
   fetches from them. Then they install the program.

While a virtual player plays, none of its members installs the program.

The folder of the program can contain these files:

| File | Content |
|---|---|
| `.multiplayer.new-…` | The new program, from the download until the installation |
| `multiplayer.old` | The program before the update |
| `trial` | The version that is on trial. `xinitrc` adds a line at each start. The player deletes the file after 1 minute. If the player crashes three times before that, `xinitrc` puts the old program back. |
| `rejected` | The versions that failed in this way. The Pi never fetches them again. |

To try a rejected version again:

1. Delete its line in `rejected`.
2. Restart the player.

An update never changes `xinitrc`. Only a deploy replaces this file.

## Linux desktops

1. Build the program with `tools/install-dev.sh`. The script stamps the program
   (with seconds) and signs it. Then it installs the program and
   `multiplayer.sig` into `~/go/bin`.
2. The player on that machine offers the new program from its next beacon.
3. Another desktop fetches the program and checks the signature. It starts the
   program once with `-version`. Only then does it replace its own file. It
   does this also while music plays.
4. The player that runs does not change. **It uses the new program from the
   next start.** No player restarts by itself.

Put a stamped and signed program on the other desktop by hand once. Without
it, the desktop cannot take part.

To turn the self-update off, use `-self-update=false`.

If the user cannot write to the folder of the program (`/usr/bin`), the player
only offers the program. It never replaces it.

## Windows

Windows PCs update each other in the same way as Linux desktops:

1. Build the program with `tools/build-exe.sh` or `tools\build-exe.ps1`. The
   script makes `dist\MultiPlayer.exe` and its signature `MultiPlayer.exe.sig`.
2. Put both files on one PC.
3. The other PCs fetch the program and check it. They start it once with
   `-version`.
4. Windows does not let a player overwrite a program that runs, but the player
   can rename it. The player renames its own file to `.MultiPlayer.exe.old`.
   Then it puts the new program in its place.
5. **The player uses the new program from the next start.** This start also
   deletes the `.old` file.

Do not put the program into `C:\Program Files`. The player cannot write there,
and thus it fetches nothing.

## Details

- `/api/update.sig` serves the bytes of the signature as the player checked
  them. `/api/update` serves the program only while the file is the same
  (inode, size, mtime).
- A player serves at most two downloads at once. A third player gets 503
  immediately and does not wait in a queue. The reason comes from a simulation.
  With a queue, all players of a house waited for the one player that they
  heard of first. If they ask every player that has the program, it spreads
  exponentially.
- A player installs a program under the lock `.deploy.lock` (`flock`;
  `LockFileEx` on Windows). `deploy-pi` and `install-dev.sh` take the same lock.
  If the file in place is as new by then, the player does not install the
  program.
- The `Upd` field of the beacon is `arch@version`. It names the newest signed
  program that a player has. On a Pi, this can also be a program that waits for
  quiet. Thus each step to the next Pi takes only one download. It does not
  take 5 minutes of quiet and a restart.
