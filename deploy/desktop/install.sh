#!/bin/sh
# Installs MultiPlayer for the current desktop user: the binary into
# ~/.local/bin, the menu entry into ~/.local/share/applications, so that
# "Open with" in the file manager offers it for music files.
#
# Build first (see README), then run from the project root:
#   deploy/desktop/install.sh
set -eu
cd "$(dirname "$0")/../.."

bin="$HOME/.local/bin"
apps="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
mkdir -p "$bin" "$apps"
install -m 755 bin/multiplayer "$bin/multiplayer"
# The menu entry names the binary by its full path: ~/.local/bin is not on
# every desktop session's PATH.
sed "s|^Exec=multiplayer|Exec=$bin/multiplayer|" deploy/desktop/multiplayer.desktop >"$apps/multiplayer.desktop"
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$apps" || true
echo "installed: $bin/multiplayer, $apps/multiplayer.desktop"
