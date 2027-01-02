package ui

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/netapi"
	"multiplayer/internal/virtual"
)

// A virtual player plays on several players at once (package virtual). It
// is made and changed here - its name, its members, each one's share of
// the volume and its latency - and steered like a player, from "Play on"
// (steer.go).

// newVirtual asks for a name and makes a virtual player with this player in
// it.
func (u *UI) newVirtual() {
	u.askText("Name", "e.g. Party", "", "Create", func(name string) error {
		d, err := u.vs.Save(virtual.Def{Name: name, Members: []virtual.Member{{ID: u.vs.Self(), Gain: 1}}})
		if err != nil {
			return err
		}
		do(func() { u.editVirtual(d.ID) })
		return nil
	})
}

// latencyStep is what the - and + buttons change the latency by, in ms. The
// bar moves in these steps too.
const latencyStep = 10

// vpEditor is the page of one virtual player.
type vpEditor struct {
	u     *UI
	id    string
	pop   *widget.PopUp
	title *canvas.Text
	list  *fyne.Container
	// scroll moves the list; a shut volume or latency bar hands it the
	// drags that land on it.
	scroll *flick
	test   *button
	// testing says the test click was switched on here; switching that the
	// leader has not answered yet; closed that the page is gone.
	testing, switching, closed bool
	// shown are the members the list was built for; status their lines.
	shown  []string
	status map[string]*widget.Label
	// update shows a member's volume and latency as changed elsewhere.
	update map[string]func(virtual.MemberState)
}

// editVirtual shows a virtual player's page.
func (u *UI) editVirtual(id string) {
	if _, ok := u.vs.Def(id); !ok {
		return
	}
	e := &vpEditor{u: u, id: id, status: map[string]*widget.Label{}, update: map[string]func(virtual.MemberState){}}
	e.title = canvas.NewText("", colText)
	e.title.TextSize = 28 * zoom
	e.title.TextStyle.Bold = true
	rename := newButton("Rename", theme.DocumentCreateIcon(), func() {
		d, _ := u.vs.Def(id)
		u.askText("Name", "e.g. Party", d.Name, "Save", func(name string) error {
			d, _ := u.vs.Def(id)
			d.Name = name
			_, err := u.vs.Save(d)
			return err
		})
	})
	e.list = container.NewVBox()
	add := newButton("Add player", theme.ContentAddIcon(), e.addPlayer)
	dup := newButton("Duplicate", theme.ContentCopyIcon(), e.duplicate)
	e.test = newButton("Test sound", theme.VolumeUpIcon(), e.toggleTest)
	del := newButton("Delete", theme.DeleteIcon(), func() {
		d, _ := u.vs.Def(id)
		u.confirm("Delete the virtual player "+d.Name+"? It goes for every player.", "Delete", func() {
			e.close()
			if err := u.vs.Delete(id); err != nil {
				u.notice(err.Error())
			}
		})
	})
	del.setDanger()
	done := newButton("Done", theme.ConfirmIcon(), e.close)
	done.setAccent(true)
	top := container.NewBorder(nil, nil, nil, rename, e.title)
	bottom := container.NewGridWithColumns(5, add, e.test, dup, del, done)
	if zoom < 1 {
		// A phone held upright has no room for five in a row: their
		// texts ran into each other.
		bottom = container.NewVBox(container.NewGridWithColumns(3, add, e.test, dup), container.NewGridWithColumns(2, del, done))
	}
	e.scroll = newScrollFlick(container.NewVScroll(e.list))
	e.pop = u.fullPopUp(container.NewBorder(top, bottom, nil, nil, e.scroll), e.close, e.close)
	u.onVirtualChange = e.refresh
	e.refresh()
	e.pop.Show()
}

func (e *vpEditor) close() {
	e.closed = true
	if e.testing && !e.switching {
		e.testOff()
	}
	e.u.onVirtualChange = nil
	e.pop.Hide()
}

// refresh follows a change: the members' lines, and the whole list when
// members came or went. Rebuilding it every time would take a slider away
// from the finger dragging it.
func (e *vpEditor) refresh() {
	d, ok := e.u.vs.Def(e.id)
	if !ok {
		e.close()
		return
	}
	if e.title.Text != d.Name {
		e.title.Text = d.Name
		e.title.Refresh()
	}
	states := e.u.vs.Members(e.id)
	ids := make([]string, len(states))
	for i, m := range states {
		ids[i] = m.ID
	}
	if !slices.Equal(ids, e.shown) {
		e.shown = ids
		clear(e.status)
		clear(e.update)
		var cards []fyne.CanvasObject
		for _, m := range states {
			cards = append(cards, e.card(m))
		}
		if len(cards) == 0 {
			cards = append(cards, smallLabel("No players yet. Add some."))
		}
		e.list.Objects = cards
		e.list.Refresh()
	}
	for _, m := range states {
		if l := e.status[m.ID]; l != nil {
			l.SetText(memberLine(m, e.id))
		}
		if f := e.update[m.ID]; f != nil {
			f(m)
		}
	}
}

// memberLine says how a member stands.
func memberLine(m virtual.MemberState, vp string) string {
	switch {
	case !m.Online:
		return "offline"
	case m.Plays == vp:
		return "plays it"
	case m.Plays == "other":
		return "plays another virtual player"
	}
	return "plays its own songs"
}

// card is a member: its name and state, its volume and its latency.
func (e *vpEditor) card(m virtual.MemberState) fyne.CanvasObject {
	name := widget.NewLabel(m.Name)
	if m.Self {
		name.SetText(m.Name + " (this one)")
	}
	name.TextStyle.Bold = true
	// The name whole, the state right after it: the state gives way (…)
	// when the line is short. A name truncated would ask for no width and
	// vanish beside the state.
	status := smallLabel(memberLine(m, e.id))
	status.Wrapping = fyne.TextWrapOff // beside the name, not under it
	status.Truncation = fyne.TextTruncateEllipsis
	e.status[m.ID] = status

	// Changes are kept where the finger lifts; every one is a new version
	// of the virtual player, sent to all players.
	change := func(f func(*virtual.Member)) {
		d, ok := e.u.vs.Def(e.id)
		if !ok {
			return
		}
		i := slices.IndexFunc(d.Members, func(x virtual.Member) bool { return x.ID == m.ID })
		if i < 0 {
			return
		}
		f(&d.Members[i])
		if _, err := e.u.vs.Save(d); err != nil {
			e.u.notice(err.Error())
		}
	}

	volText := formLabel(percent(m.Gain))
	vol := newBar(false, 44, func(v float64) {
		volText.Text = percent(v)
		volText.Refresh()
		change(func(x *virtual.Member) { x.Gain = v })
	})
	vol.onMove = func(v float64) {
		volText.Text = percent(v)
		volText.Refresh()
	}
	vol.set(m.Gain, true)
	vol.lockable(e.scroll)

	lat := m.LatencyMs
	latText := formLabel("")
	var latBar *bar
	showLat := func() {
		latText.Text = strconv.Itoa(lat) + " ms"
		latText.Refresh()
		latBar.set(float64(lat-virtual.MinLatency)/float64(virtual.MaxLatency-virtual.MinLatency), true)
	}
	setLat := func(v int) {
		lat = max(virtual.MinLatency, min(virtual.MaxLatency, v))
		showLat()
		change(func(x *virtual.Member) { x.LatencyMs = lat })
	}
	// The latency for a place on the bar. The bar itself keeps to the
	// steps; rounding only takes off what float64 adds.
	latAt := func(f float64) int {
		return int(math.Round(virtual.MinLatency + f*float64(virtual.MaxLatency-virtual.MinLatency)))
	}
	latBar = newBar(false, 44, func(f float64) { setLat(latAt(f)) })
	latBar.around(float64(-virtual.MinLatency) / float64(virtual.MaxLatency-virtual.MinLatency))
	latBar.stepped((virtual.MaxLatency - virtual.MinLatency) / latencyStep)
	latBar.lockable(e.scroll)
	latBar.onMove = func(f float64) {
		latText.Text = strconv.Itoa(latAt(f)) + " ms"
		latText.Refresh()
	}
	showLat()
	less := newButton("−10", nil, func() { setLat(lat - latencyStep) })
	more := newButton("+10", nil, func() { setLat(lat + latencyStep) })

	// Someone changed it on another player, or here: shown, unless a
	// finger is on that bar.
	e.update[m.ID] = func(m virtual.MemberState) {
		if !vol.dragging && percent(m.Gain) != volText.Text {
			vol.set(m.Gain, true)
			volText.Text = percent(m.Gain)
			volText.Refresh()
		}
		if !latBar.dragging && m.LatencyMs != lat {
			lat = m.LatencyMs
			showLat()
		}
	}

	// An icon alone, on the name's line: a "Remove" with its text stood as
	// high as name and state together and took a card's worth of the
	// Pi's 480 lines every few members.
	remove := newButton("", theme.DeleteIcon(), func() {
		d, ok := e.u.vs.Def(e.id)
		if !ok {
			return
		}
		d.Members = slices.DeleteFunc(d.Members, func(x virtual.Member) bool { return x.ID == m.ID })
		if _, err := e.u.vs.Save(d); err != nil {
			e.u.notice(err.Error())
		}
	})

	grid := container.New(layout.NewFormLayout(),
		formLabel("Volume"), container.NewBorder(nil, nil, nil, fixedWidth(volText, "100 %"), vol),
		formLabel("Latency"), container.NewBorder(nil, nil, less, container.NewHBox(more, fixedWidth(latText, "-200 ms")), latBar))
	// The spacers put the smaller text on the name's middle, not its top.
	head := container.NewBorder(nil, nil, name, remove, container.NewVBox(layout.NewSpacer(), status, layout.NewSpacer()))
	return card(container.NewVBox(head, grid))
}

// fixedWidth gives a number beside a bar the width of its widest value,
// aligned right: a number growing under a dragging finger would otherwise
// shorten the bar and move it away under the finger.
func fixedWidth(t *canvas.Text, widest string) fyne.CanvasObject {
	w := fyne.MeasureText(widest, t.TextSize, t.TextStyle).Width
	space := canvas.NewRectangle(color.Transparent)
	space.SetMinSize(fyne.NewSize(w, 0))
	t.Alignment = fyne.TextAlignTrailing
	return container.NewStack(space, t)
}

func percent(v float64) string { return strconv.Itoa(int(math.Round(v*100))) + " %" }

// addPlayer lists the players online that are not members yet.
func (e *vpEditor) addPlayer() {
	d, ok := e.u.vs.Def(e.id)
	if !ok {
		return
	}
	var pop *widget.PopUp
	var rows []fyne.CanvasObject
	if _, in := d.Member(e.u.vs.Self()); !in {
		rows = append(rows, newButton(e.u.net.Name()+" (this one)", theme.ComputerIcon(), func() { pop.Hide(); e.addMember(e.u.vs.Self()) }))
	}
	for _, p := range e.u.net.Peers() {
		if _, in := d.Member(p.ID); in || !p.Usable() {
			continue
		}
		rows = append(rows, newButton(p.Name, theme.ComputerIcon(), func() { pop.Hide(); e.addMember(p.ID) }))
	}
	if len(rows) == 0 {
		e.u.notice("Every player online is in it already.")
		return
	}
	title := canvas.NewText("Add a player", colText)
	title.TextSize = 28 * zoom
	title.TextStyle.Bold = true
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	body := container.NewBorder(title, cancel, nil, nil, newScrollFlick(container.NewVScroll(container.NewVBox(rows...))))
	pop = e.u.fullPopUp(container.NewCenter(container.NewGridWrap(fyne.NewSize(460*zoom, 400*zoom), body)), nil, nil)
	pop.Show()
}

func (e *vpEditor) addMember(id string) {
	d, ok := e.u.vs.Def(e.id)
	if !ok {
		return
	}
	if _, in := d.Member(id); in {
		return
	}
	d.Members = append(d.Members, virtual.Member{ID: id, Gain: 1})
	if _, err := e.u.vs.Save(d); err != nil {
		e.u.notice(err.Error())
	}
}

// duplicate makes a new virtual player with the same members, volumes and
// latencies - set up by ear once, used for another party - and shows it.
// Only the definition is copied: the copy has a Walze of its own, empty.
func (e *vpEditor) duplicate() {
	d, ok := e.u.vs.Def(e.id)
	if !ok {
		return
	}
	e.u.askText("Name", "e.g. Party", d.Name+" 2", "Create", func(name string) error {
		c, err := e.u.vs.Save(virtual.Def{Name: name, Members: slices.Clone(d.Members)})
		if err != nil {
			return err
		}
		do(func() {
			e.close()
			e.u.editVirtual(c.ID)
		})
		return nil
	})
}

// toggleTest switches the test click on every member on or off: a click a
// second, by which the latencies are set by ear.
//
// The leader is asked in the background: one that does not answer would hold
// up the whole interface for 5 s.
func (e *vpEditor) toggleTest() {
	if e.switching {
		return
	}
	e.switching = true
	on := !e.testing
	go func() {
		err := e.u.vs.Command(e.id, netapi.Command{Op: netapi.OpTest, On: on})
		do(func() { e.testSwitched(on, err) })
	}()
}

func (e *vpEditor) testOff() {
	go e.u.vs.Command(e.id, netapi.Command{Op: netapi.OpTest, On: false})
}

func (e *vpEditor) testSwitched(on bool, err error) {
	e.switching = false
	if err == nil {
		e.testing = on
	}
	if e.closed {
		if e.testing {
			e.testOff() // the page closed before the click was on
		}
		return
	}
	if err != nil {
		e.u.notice("Cannot reach the virtual player: " + err.Error())
		return
	}
	if e.testing {
		e.test.setText("Stop test")
		e.test.setAccent(true)
	} else {
		e.test.setText("Test sound")
		e.test.setAccent(false)
	}
}

// membersLine is the line under the song in the Playing tab while a
// virtual player is steered: who plays it.
func (u *UI) membersLine() string {
	if u.vs == nil || u.steerVP == "" {
		return ""
	}
	return membersText(u.vs.Members(u.steerVP), u.steerVP)
}

// membersText names the members of the virtual player vp and what each does.
// While none plays it, it is paused: a member on its own Walze then is only
// not playing it, and "elsewhere" would be wrong of all of them. One that
// plays another virtual player is elsewhere all the same.
func membersText(ms []virtual.MemberState, vp string) string {
	sounds := slices.ContainsFunc(ms, func(m virtual.MemberState) bool { return m.Online && m.Plays == vp })
	var parts []string
	for _, m := range ms {
		s := m.Name
		switch {
		case !m.Online:
			s += " (offline)"
		case m.Plays == vp:
			s += " ▶"
		case sounds || m.Plays != "":
			s += " (elsewhere)"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}
