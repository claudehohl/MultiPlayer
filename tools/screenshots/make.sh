# make.sh WORK – take the README screenshots (media/*.png) again.
#
# Starts three test players on virtual X servers – "Kitchen" full screen
# on :71 at the Pi's 800x480, "Living Room" and "Garden" on :72 – with the
# databases of tools/vtest (all three in the virtual player "Party"), taps
# through the interface with xdotool and writes playing.png, search.png,
# virtual.png, party.png, players.png, keyboard.png and radio.png into
# WORK. Copy the ones you want into media/ yourself.
#
# Needs Xvfb, xdotool, ImageMagick's import, ffmpeg, python3, and the
# programs multiplayer and vtest (built from cmd/multiplayer and
# tools/vtest; set MULTIPLAYER and VTEST if they are not in PATH). Uses
# displays :71 and :72, ports 47101–47103 and 8123. With Nix:
#
#   nix-shell -p xorg-server xdotool imagemagick ffmpeg python3 \
#     --run "sh tools/screenshots/make.sh WORK"
#
# The places tapped are fixed pixel positions (lib.sh): when the layout
# changes, look at the pictures and correct them.
set -e
T=$(cd "$(dirname "$0")" && pwd)
W=${1:?usage: make.sh WORK}
MULTIPLAYER=${MULTIPLAYER:-multiplayer}
VTEST=${VTEST:-vtest}
# The library's folder name shows in the Search tab: "Music / …".
MUSIC=/tmp/Music

mkdir -p "$W"; W=$(cd "$W" && pwd); cd "$W"
. "$T/lib.sh"

made_music=
if [ ! -d "$MUSIC" ]; then sh "$T/music.sh" "$MUSIC"; made_music=1; fi
rm -rf db; "$VTEST" db "$MUSIC"

# Stop only what this script started.
: > pids
stop() {
  kill $(cat pids) 2>/dev/null || true
  [ -n "$made_music" ] && rm -rf "$MUSIC"
  true
}
trap stop EXIT INT TERM

Xvfb :71 -screen 0 800x480x24 -nolisten unix -listen tcp -ac >xvfb71.log 2>&1 & echo $! >> pids
Xvfb :72 -screen 0 1024x768x24 -nolisten unix -listen tcp -ac >xvfb72.log 2>&1 & echo $! >> pids
sleep 2
common="-no-audio -multicast=false -self-update=false"
DISPLAY=127.0.0.1:71 "$MULTIPLAYER" -db db/A.db -listen :47101 -name Kitchen -fullscreen $common >A.log 2>&1 & echo $! >> pids
DISPLAY=127.0.0.1:72 "$MULTIPLAYER" -db db/B.db -listen :47102 -name "Living Room" $common >B.log 2>&1 & echo $! >> pids
DISPLAY=127.0.0.1:72 "$MULTIPLAYER" -db db/C.db -listen :47103 -name Garden $common >C.log 2>&1 & echo $! >> pids
sleep 8   # library scan and the players finding each other

# --- On Kitchen: three songs onto the Walze, play, skip, seek.
click $TAB_SEARCH
drag 330 270 650 380; drag 330 336 650 400; drag 330 400 650 410
click $TAB_PLAYING
click $PLAY; click $NEXT
click 330 448                     # into the position bar
sleep 3; shot playing

click $TAB_SEARCH
click 330 270; click 330 204      # the album Harbour Lights
shot search

# --- The virtual player's page: the gear next to Party.
click $TARGET
click 633 310; shot virtual
click 717 447                     # Done

# --- Play on Party: two folders onto its Walze, play, seek.
click $TARGET; click 373 310      # Party
click $TAB_SEARCH
click 90 140; click 90 140        # Parent folder, twice
drag 330 402 650 380; drag 330 336 650 400
click $TAB_PLAYING
click $PLAY; sleep 4
# The bar runs from x=18 to 782. Desert Radio is 3:29 long, and about 4 s
# pass between the tap and the picture: 442 shows 2:00, with the knob in
# the middle of the pause button instead of on its edge.
click 442 448; sleep 3
shot party

# --- "Play on" with Party chosen, so Party is the yellow one.
click $TARGET; shot players
click 373 310                     # Party again closes the list

# --- Back on Kitchen: add a station with the on-screen keyboard.
python3 -I "$T/station.py" "$MUSIC/The Lamplighters/Small Hours/02 Porch Light.mp3" \
  "The Lamplighters - Porch Light" "Radio Lantern 98.4" >station.log 2>&1 & echo $! >> pids
click $TARGET; click 400 95       # Kitchen
click $TAB_SOURCES
click 100 90                      # Add
click 400 263                     # Internet radio
xdotool mousemove 440 89 click 1; sleep 0.5      # Stream field
xdotool type --delay 30 'http://127.0.0.1:8123/stream'; sleep 0.5
xdotool mousemove 567 148 click 1; sleep 5       # Test: fills in the name
shot keyboard

# --- Play the station.
xdotool mousemove 745 148 click 1; sleep 1.5     # Add
click $TAB_SEARCH
xdotool mousemove 448 80 click 1; sleep 0.5      # clear the search
xdotool mousemove 200 80 click 1; sleep 0.5
xdotool type --delay 40 'lantern'; sleep 1.5
xdotool mousemove 340 135 click --repeat 2 --delay 80 1; sleep 1   # double tap: play now
xdotool mousemove 715 452 click 1; sleep 0.5     # Done closes the keyboard
xdotool mousemove 52 27 click 1; sleep 12        # Playing; the title arrives with the stream
shot radio
