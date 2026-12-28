package ui

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/audio"
	"multiplayer/internal/scan"
)

// playingTab shows the song playing in letters that can be read from across
// the kitchen, where in the song it is - or, for a radio station, how much of
// it is buffered - and the three buttons that matter.
type playingTab struct {
	u      *UI
	artist *widget.Label
	title  *widget.Label
	clock  *widget.Label
	// members says who plays the virtual player steered.
	members *widget.Label
	play    *button
	seek    *bar
	length  time.Duration
	// waved is the song whose waveform seek shows or waits for; waveStop ends
	// the waiting (follow).
	waved    waved
	waveStop context.CancelFunc
	// spinSpeed is the speed the next button spins at, 0 when it does not
	// (spin.go); the time shows it.
	spinSpeed float64
	// column holds the lines, the bar and the buttons (playingLayout).
	column *fyne.Container
	root   fyne.CanvasObject
}

// waved names a song: by its id in the library and, as an id goes to
// another song once its own has left the library, its file.
type waved struct {
	id   int64
	file string
}

// follow shows the waveform of the song playing now, id 0 for none. One not
// made yet takes a while (player.Wave); until it comes the bar is plain, and
// a next song ends the wait.
func (p *playingTab) follow(id int64, file string) {
	w := waved{id, file}
	if id == 0 {
		w = waved{}
	}
	if w == p.waved {
		return
	}
	p.waved = w
	p.seek.sought = time.Time{} // a jump in the song before
	if p.waveStop != nil {
		p.waveStop()
		p.waveStop = nil
	}
	if id == 0 {
		p.seek.setWave(nil)
		return
	}
	// The usual case, and at once: the plain bar would flash up between two
	// songs otherwise.
	points := p.u.local.KnownWave(id)
	p.seek.setWave(points)
	if points != nil {
		return
	}
	ctx, stop := context.WithCancel(p.u.ctx)
	p.waveStop = stop
	go func() {
		defer stop()
		points, err := p.u.local.Wave(ctx, id)
		if err != nil {
			return // the plain bar does as well
		}
		do(func() {
			if p.waved == w {
				p.seek.setWave(points)
			}
		})
	}()
}

func (u *UI) buildPlaying() *playingTab {
	p := &playingTab{u: u}
	p.artist = &widget.Label{SizeName: sizeArtist, Truncation: fyne.TextTruncateEllipsis, Alignment: fyne.TextAlignCenter, Importance: widget.LowImportance}
	p.title = &widget.Label{SizeName: sizeTitle, Truncation: fyne.TextTruncateEllipsis, Alignment: fyne.TextAlignCenter, TextStyle: fyne.TextStyle{Bold: true}}
	p.clock = &widget.Label{SizeName: sizeTime, Alignment: fyne.TextAlignCenter, TextStyle: fyne.TextStyle{Monospace: true}}
	p.members = &widget.Label{Alignment: fyne.TextAlignCenter, Truncation: fyne.TextTruncateEllipsis, Importance: widget.LowImportance}
	for _, l := range []*widget.Label{p.artist, p.title, p.clock, p.members} {
		l.ExtendBaseWidget(l)
	}

	// Closures, not u.player.Prev: the player steered changes (steer.go).
	prev := newButton("", theme.MediaSkipPreviousIcon(), func() { u.player.Prev() }).big(64)
	p.play = newButton("", theme.MediaPlayIcon(), func() { u.player.TogglePause() }).big(72)
	p.play.setAccent(true)
	// Held, it spins the song (spin.go).
	next := newSpinButton(u, theme.MediaSkipNextIcon(), func() { u.player.Next() })
	buttons := container.New(&transportLayout{}, prev, p.play, next)

	p.seek = newBar(false, 64, func(f float64) {
		u.player.Seek(time.Duration(f * float64(p.length)))
	}).gliding()

	p.column = container.New(&playingLayout{p: p, buttons: buttons}, p.artist, p.title, p.members, p.clock, p.seek, buttons)
	p.root = p.column
	if !u.grabMouse {
		p.root = container.NewStack(newMouseArea(u), p.column)
	}
	return p
}

// update reads what is playing. It runs a few times a second while the panel
// is lit, and changes nothing that has not changed.
func (p *playingTab) update() {
	if m := p.u.membersLine(); m != p.members.Text {
		had := p.members.Text != ""
		p.members.SetText(m)
		if had != (m != "") {
			p.column.Refresh() // the line comes or goes: lay out anew
		}
	}
	t, st, ok := p.u.player.NowPlaying()
	if !ok {
		setLabel(p.artist, "Nothing playing")
		setLabel(p.title, "MultiPlayer")
		setLabel(p.clock, "")
		p.play.setIcon(theme.MediaPlayIcon())
		p.length = 0
		p.follow(0, "")
		p.seek.set(0, false)
		return
	}
	if st.Paused {
		p.play.setIcon(theme.MediaPlayIcon())
	} else {
		p.play.setIcon(theme.MediaPauseIcon())
	}
	if st.Live {
		p.follow(0, "")
		p.updateLive(t.DisplayTitle(), st)
		return
	}
	artist := t.Artist
	if artist == "" {
		artist = t.Album
	}
	setLabel(p.artist, artist)
	setLabel(p.title, t.DisplayTitle())
	if p.u.steerVP != "" && p.u.local != nil {
		// A virtual player's song spun here is ahead of the leader's
		// plan until the leader has taken its spot (spin.go).
		if pos, _, ok := p.u.local.LaneSpot(); ok {
			st.Position = pos
		}
	}
	clock := fmtDuration(st.Position)
	if st.Length > 0 {
		clock += " / " + fmtDuration(st.Length)
	}
	if p.spinSpeed > 0 {
		clock += " · " + strconv.FormatFloat(p.spinSpeed, 'f', 1, 64) + "×"
	}
	setLabel(p.clock, clock)
	p.length = st.Length
	p.follow(t.ID, t.Filename)
	if st.Length > 0 {
		p.seek.set(float64(st.Position)/float64(st.Length), true)
	} else {
		// Not measured yet. The bar would stay where the song before was, and
		// a tap on it would go to the start: any share of no length is 0.
		p.seek.set(0, false)
	}
}

// updateLive shows a radio station like a song - the artist and title of what
// it plays now, the station where the time is - and, instead of a position
// to jump to, how much of it is buffered. A station that does not say what it
// plays shows its name as the title.
func (p *playingTab) updateLive(station string, st audio.Status) {
	artist, title := splitStreamTitle(st.StreamTitle)
	where := station
	if title == "" {
		artist, title, where = scan.StationAlbum, station, "Live"
	}
	setLabel(p.artist, artist)
	setLabel(p.title, title)
	switch {
	case st.Buffering && st.StreamErr != "":
		setLabel(p.clock, where+" · No connection")
	case st.Buffering && !st.Paused:
		setLabel(p.clock, where+" · Buffering…")
	default:
		setLabel(p.clock, where+" · "+fmtDuration(st.Position))
	}
	p.length = 0
	// A buffer that is full or nearly so shows full: it goes up and down a
	// little all the time, and the panel would redraw for every wobble. In
	// steps of 5 % the bar moves only when something happens.
	f := 0.0
	if full := st.BufferTarget - st.BufferTarget/20; full > 0 {
		f = min(1, float64(st.Buffered)/float64(full))
	}
	p.seek.show(math.Floor(f*20) / 20)
}

// splitStreamTitle reads what a station says it plays, "Artist - Title" by
// the stations' habit, at the first " - ". Without one it is all title.
func splitStreamTitle(s string) (artist, title string) {
	s = strings.TrimSpace(s)
	if a, t, ok := strings.Cut(s, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(a), strings.TrimSpace(t)
	}
	return "", s
}

func setLabel(l *widget.Label, s string) {
	if l.Text != s {
		l.SetText(s)
	}
}

// playingLayout stacks the lines, the bar and the buttons. The bar is close
// under the time: both say where in the song it is, and the waveform is a
// picture of the song named above it. The players of a virtual one are above
// the time, so that they do not come between the two. The buttons are lowest,
// where a thumb reaches them on a phone.
//
// The gap between the bar and the buttons is the same in every window: what a
// finger can hit on the Pi's small panel, it can hit anywhere, and a mouse
// even more so. In a big window the bar and the buttons would drift apart
// otherwise. It must not be much smaller, though: a finger that misses a
// button there hits the bar, and the song jumps. The room left over is above
// and below, in equal parts.
//
// Lines that do not fit are left out, the least needed first: the players of a
// virtual one, the artist, the time; the title stays. The Pi's screen is 480
// high, and the window cannot be smaller than what its content asks for: with
// all four lines the page asked 447 and the window 500, and X cut the tab row
// off at the top (14.12.2026). An empty members line takes no room at all.
type playingLayout struct {
	p       *playingTab
	buttons fyne.CanvasObject
}

// transportGap is the room between the bar and the buttons. On the Pi's 800x480
// it leaves as much above the lines and below the buttons. Not smaller: a finger
// that misses a button would hit the bar and move the song.
const transportGap = 21 * zoom

// parts are the lines from top to bottom, and those that may be left out, the
// least needed first.
func (l *playingLayout) parts() (lines, drop []*widget.Label) {
	p := l.p
	return []*widget.Label{p.artist, p.title, p.members, p.clock},
		[]*widget.Label{p.members, p.artist, p.clock}
}

// fixed is the height of what is always shown besides the title, with the
// least room around it: a padding above, between and below.
func (l *playingLayout) fixed() float32 {
	return l.p.seek.MinSize().Height + l.buttons.MinSize().Height + 3*theme.Padding()
}

// kept says which lines are shown in a height h, and their height together.
func (l *playingLayout) kept(h float32) (map[*widget.Label]bool, float32) {
	lines, drop := l.parts()
	keep := map[*widget.Label]bool{}
	for _, x := range lines {
		keep[x] = x != l.p.members || x.Text != ""
	}
	sum := func() float32 {
		var t float32
		for _, x := range lines {
			if keep[x] {
				t += x.MinSize().Height
			}
		}
		return t
	}
	text := sum()
	for _, x := range drop {
		if text+l.fixed() <= h {
			break
		}
		keep[x] = false
		text = sum()
	}
	return keep, text
}

func (l *playingLayout) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	lines, _ := l.parts()
	keep, text := l.kept(size.Height)
	// Where the room is short, all three gaps shrink alike.
	room := fyne.Max(0, size.Height-text-l.fixed()+3*theme.Padding())
	gap := fyne.Min(transportGap, room/3)
	y := (room - gap) / 2
	for _, x := range lines {
		if !keep[x] {
			if x.Visible() {
				x.Hide()
			}
			continue
		}
		if !x.Visible() {
			x.Show()
		}
		h := x.MinSize().Height
		x.Move(fyne.NewPos(0, y))
		x.Resize(fyne.NewSize(size.Width, h))
		y += h
	}
	h := l.p.seek.MinSize().Height
	l.p.seek.Move(fyne.NewPos(0, y))
	l.p.seek.Resize(fyne.NewSize(size.Width, h))
	y += h + gap
	l.buttons.Move(fyne.NewPos(0, y))
	l.buttons.Resize(fyne.NewSize(size.Width, l.buttons.MinSize().Height))
}

// MinSize is the title, the bar and the buttons: everything else gives way.
func (l *playingLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	t := l.p.title.MinSize()
	w := fyne.Max(t.Width, fyne.Max(l.p.seek.MinSize().Width, l.buttons.MinSize().Width))
	return fyne.NewSize(w, t.Height+l.fixed())
}

// transportLayout puts the three buttons in a row, the middle one a little
// wider, and the row as high as a thumb is wide.
type transportLayout struct{}

func (transportLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	gap := float32(16 * zoom)
	side := fyne.Min(200*zoom, (size.Width-4*gap)/3.4)
	mid := side * 1.4
	x := (size.Width - 2*side - mid - 2*gap) / 2
	for i, o := range objs {
		w := side
		if i == 1 {
			w = mid
		}
		o.Resize(fyne.NewSize(w, size.Height))
		o.Move(fyne.NewPos(x, 0))
		x += w + gap
	}
}

func (transportLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(300*zoom, 110*zoom)
}
