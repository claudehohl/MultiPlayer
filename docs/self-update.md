# How the players update themselves

Players fetch a new program from each other, each only one for its own kind
of machine: `linux-arm64` (the Pis), `linux-amd64` (Linux desktops),
`windows-amd64` (Windows PCs). Android takes no part; the app updates from
GitHub releases instead. Macs take no part either: their app is replaced by
hand.

They need no internet and do not poll. A new program is put on **one**
machine by hand, and the others hear of it the way they hear of everything
else: from the beacon and the requests that go on anyway. The update spreads
like a rumour – whoever has it passes it on at once, to at most 2 at a time,
so the number of players with the new program roughly doubles with every
download.

## Rules

- Offered is the signed program **in the file on disk**, not necessarily the
  running one. A build put into place is offered from the next beacon,
  without a restart.
- A program without a version stamp (a plain `go build`, version `dev`) never
  takes part. Stamps are the build time (`2026-12-12.1430`, with seconds from
  `install-dev.sh` and the exe scripts) and compare as text.
- Every program carries an Ed25519 signature in `<program>.sig` over its
  version, arch and SHA-256, so a genuine old program cannot be passed off as
  new. A program without a valid signature is never taken. The public key is
  linked into the program at build time from the builder's private key (see
  [building](building.md#signing-key)); without one, self-update is off.
- A fetched program is checked, then started once with `-version`: a program
  for another system (loader, glibc) can be signed as well as any. One that
  does not answer is not installed.
- A player asks **every** player that offers the newest version, in random
  order. All busy (503), it waits about 5 seconds and asks again. A player
  whose download failed is left alone for 1 minute, doubling up to an hour.

## Raspberry Pi

1. Put the program on each Pi by hand once (see
   [Raspberry Pi](raspberry-pi.md)). Only then does it run with
   `-update-when-quiet`.
2. After that one Pi is enough. The others hear of the new program, fetch
   and check it, and pass it on at once. They install it only once **nothing
   has played on them for 5 minutes** and nobody is fetching from them. A
   virtual player still playing holds back all its members.

What happens in the program's folder:

- `.multiplayer.new-…` – the program while it is fetched and checked, until
  it is installed.
- `multiplayer.old` – the program before.
- `trial` – the new program is on trial. `xinitrc` adds a line per start; the
  player deletes the file after a minute. If it crashes three times before,
  `xinitrc` puts the old program back.
- `rejected` – versions that failed like this. The Pi never fetches them
  again; delete a line to try once more.
- `xinitrc` itself only ever comes with a deploy, never with an update.

## Linux desktops

1. Build with `tools/install-dev.sh`: stamped (with seconds), signed, into
   `~/go/bin` together with `multiplayer.sig`.
2. The player running on that machine offers it from its next beacon.
3. Another desktop fetches it, checks the signature, starts it once with
   `-version`, and only then replaces its own file – also while music plays.
4. The running player stays as it is. **The new program is used from the
   next start**; nothing restarts by itself.

The other desktop needs a stamped and signed program put there by hand once.
`-self-update=false` turns it off. A program in a folder its user cannot
write (`/usr/bin`) is only offered, never replaced.

## Windows

As on the Linux desktops, among Windows PCs:

1. `tools/build-exe.sh` or `tools\build-exe.ps1` builds and signs
   `dist\MultiPlayer.exe` and `MultiPlayer.exe.sig`. Put both on one PC.
2. The others fetch it, check it and start it once with `-version`.
3. Windows does not let a running program be overwritten, but renamed. The
   player moves itself aside as `.MultiPlayer.exe.old` and puts the new one
   in its place. **It is used from the next start**, which also deletes the
   `.old` file.

Do not put it into `C:\Program Files`: the player cannot write there and
fetches nothing.

## Details

- `/api/update.sig` serves the signature bytes as checked, `/api/update` the
  program only while it is the same file (inode, size, mtime). At most two
  downloads are served at once; a third gets 503 at once instead of a place
  in a queue. Why: a simulation showed that queueing at the one player heard
  of first made a whole house wait in line behind one machine; asking
  everybody who has it spreads the program exponentially.
- Installing happens under `.deploy.lock` (`flock`; `LockFileEx` on Windows),
  also taken by `deploy-pi` and `install-dev.sh`, and is skipped if the file
  in place is as new by then.
- The beacon's `Upd` field is `arch@version` of the newest signed program a
  player has – on a Pi also one fetched and waiting for quiet, so a round
  takes one download, not five minutes of quiet and a restart per hop.
