#!/bin/sh
# Installs MultiPlayer for the current desktop user: the program into
# ~/.local/bin, the menu entry and its icon into ~/.local/share. The entry
# puts it into the application menu and launchers, and the file manager
# offers it under "Open with" for music files.
#
# Build first (docs/building.md), then run it from anywhere:
#   deploy/desktop/install.sh
#   BIN=/some/dir deploy/desktop/install.sh            another folder
#   BIN=~/go/bin deploy/desktop/install.sh -entry      only the entry and icon
#
# -entry is for a program that something else puts into its folder, as
# tools/install-dev.sh does with ~/go/bin. That one installs the program
# together with its signature (multiplayer.sig), under a lock. A copy from
# here would replace the program alone, and a signature that does not match
# keeps the other players from taking it as an update.
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
bin=${BIN:-$HOME/.local/bin}
share=${XDG_DATA_HOME:-$HOME/.local/share}

case ${1:-} in
"")
	install -Dm755 "$root/bin/multiplayer" "$bin/multiplayer"
	echo "installed: $bin/multiplayer"
	;;
-entry)
	[ -x "$bin/multiplayer" ] || { echo "no program at $bin/multiplayer" >&2; exit 1; }
	;;
*)
	echo "usage: [BIN=/some/dir] $0 [-entry]" >&2
	exit 2
	;;
esac
# The entry needs the full path, also when BIN is a relative one.
bin=$(cd "$bin" && pwd)

# The menu entry names the program by its full path: the folder is not on
# every desktop session's PATH. The quotes are for a space in it.
mkdir -p "$share/applications"
sed "s|^Exec=multiplayer|Exec=\"$bin/multiplayer\"|" "$root/deploy/desktop/multiplayer.desktop" >"$share/applications/multiplayer.desktop"
install -Dm644 "$root/assets/logo/record.svg" "$share/icons/hicolor/scalable/apps/multiplayer.svg"
# Only "Open with" needs this cache, and not every desktop has the tool.
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$share/applications" || true
echo "menu entry: $share/applications/multiplayer.desktop"
