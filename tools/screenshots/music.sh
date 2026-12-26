# music.sh DIR – make a small made-up library for the screenshots: short
# sine tones as 32 kbit/s MP3s with real tags. The artists and titles are
# invented, so the pictures show nobody's real music. Needs ffmpeg.
#
# Use DIR=/tmp/Music: the Search tab shows the path from the library root's
# own name on, so the pictures read "Music / …".
set -e
M=${1:?usage: music.sh DIR}
rm -rf "$M"; mkdir -p "$M"
while IFS='|' read -r artist album year titles; do
  i=1
  # The inner loop runs in a pipe's subshell: wait inside it, or the songs
  # of one album would still be encoding when the script ends.
  echo "$titles" | tr ';' '\n' | { while read -r t; do
    d="$M/$artist/$album"; mkdir -p "$d"
    # Lengths and pitches only need to differ from song to song.
    dur=$(( 170 + (i * 37 + ${#t} * 11) % 130 ))
    f=$(( 220 + (i * 53 + ${#artist} * 17) % 400 ))
    # An even tone would show as a solid block in the bar of the Playing tab.
    # So the loudness changes like that of a song: slowly from part to part,
    # with a louder or softer beat every half second (the usual sine hash
    # serves as chance, so each run gives the same songs), and quiet ends.
    part="0.62+0.2*sin(t/11+$f)+0.13*sin(t/4.3+$i)"
    beat="0.6+0.4*abs(mod(sin(floor(t*2)*12.9898+$f)*43758.5453,1))"
    ends="min(1,0.2+t/9)*min(1,0.1+($dur-t)/9)"
    ffmpeg -loglevel error -y -f lavfi -i "sine=frequency=$f:duration=$dur" \
      -af "volume='0.3*($part)*($beat)*max(0,$ends)':eval=frame" -ac 1 -ar 22050 -b:a 32k \
      -metadata "artist=$artist" -metadata "album=$album" -metadata "title=$t" -metadata "track=$i" -metadata "date=$year" \
      "$d/$(printf %02d $i) $t.mp3" &
    i=$((i+1))
  done; wait; }
done <<'LIST'
Marla Venn|Harbour Lights|2019|Low Tide;Paper Boats;Lantern Song;Salt and Cedar;The Long Way Home
The Kettle Drums|Sunday Kitchen|2021|Toast Before Noon;Steam;Second Cup;Window Garden;Washing Up
Ostinato Club|Night Shift|2017|Neon Rain;Last Tram;Afterhours;Static Bloom
Juno Akers|Field Recordings|2023|Meadow;Fox at Dawn;Long Grass;Rain on Tin
Sofia Brandt Trio|Live at the Corner|2015|Blue Hour;Walking Bass;Coda
Paloma Reyes|Copper Sky|2020|Desert Radio;Copper Sky;Slow Train West;Dust Devils
The Lamplighters|Small Hours|2018|Moth;Porch Light;Small Hours;Northern Line
LIST
echo "$(find "$M" -name '*.mp3' | wc -l) songs in $M"
