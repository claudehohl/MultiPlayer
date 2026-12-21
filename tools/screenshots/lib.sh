# lib.sh – helpers for make.sh, sourced, not run. Everything happens on the
# virtual display :71, the 800x480 screen of the Pi, where "Kitchen" runs.

export DISPLAY=127.0.0.1:71

# click X Y: one tap, then give Fyne time to redraw.
click() { xdotool mousemove "$1" "$2" click 1; sleep 1.5; }

# shot NAME: the whole screen into NAME.png in the current directory.
shot() { import -window root "$1.png"; echo "$PWD/$1.png"; }

# drag X1 Y1 X2 Y2: drag a song from the library onto the Walze. Done in 12
# small steps with pauses, as a finger moves, so Fyne sees a drag and not
# a jump.
drag() {
  x1=$1; y1=$2; x2=$3; y2=$4
  xdotool mousemove "$x1" "$y1"; sleep 0.2; xdotool mousedown 1; sleep 0.15
  i=1; while [ $i -le 12 ]; do
    xdotool mousemove $(( x1 + (x2-x1)*i/12 )) $(( y1 + (y2-y1)*i/12 )); sleep 0.04; i=$((i+1))
  done
  sleep 0.3; xdotool mouseup 1; sleep 0.8
}

# Places on the 800x480 screen.
TAB_PLAYING="52 27"; TAB_SEARCH="160 27"; TAB_SOURCES="270 27"
TARGET="390 27"          # the button naming the player played on ("Play on")
PLAY="400 335"; NEXT="655 335"
