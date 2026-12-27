package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/peer"
	"multiplayer/internal/player"
	"multiplayer/internal/virtual"
)

// Controller is the player the interface shows and steers: the one of its
// own, or another one on the network (peer.Remote). The Playing tab, the
// Walze, the volume and the keys go to it; the library and the Sources tab
// stay this player's own - the library holds every player's music anyway.
type Controller interface {
	View() player.View
	NowPlaying() (db.Track, audio.Status, bool)
	TogglePause()
	Next()
	Prev()
	Seek(time.Duration)
	SeekBy(time.Duration)
	PlayNow(id int64)
	InsertNext(ids []int64)
	Append(ids []int64)
	Move(from, to int)
	Remove(i int) bool
	JumpTo(i int)
	ClearPlayed()
	SetRepeat(on bool)
	SetVolume(float64)
	Volume() float64
	// Spin plays the song faster while the next button is held (spin.go).
	Spin(speed float64)
}

var (
	_ Controller = (*player.Player)(nil)
	_ Controller = (*peer.Remote)(nil)
)

// buildSelector is the button in the tab row that says which player is
// steered, and lets another one be chosen. It is only there once another
// player is on the network, or a virtual player is known: a kitchen panel
// alone shows what it always did.
func (u *UI) buildSelector() fyne.CanvasObject {
	u.selector = newButton("", theme.ComputerIcon(), u.choosePlayer)
	u.updateSelector()
	return u.selector
}

// updateSelector shows which player is steered.
func (u *UI) updateSelector() {
	if u.selector == nil {
		return
	}
	steering := u.remote != nil
	others := false
	if u.net != nil {
		for _, p := range u.net.Peers() {
			if p.Usable() && !u.hiddenPeer(p.ID) {
				others = true
			}
		}
	}
	if u.vs != nil && len(u.virtualsHere()) > 0 {
		others = true
	}
	// The whole tab row turns a dark shade: in a kitchen it must be plain
	// at a glance that the buttons play somewhere else - the accent's for
	// another player, blue-green for a virtual one. (The selector is built
	// before the tab row.)
	if u.tabs != nil {
		switch {
		case u.steerVP != "":
			u.tabs.tint(colVirtualDim)
		case steering:
			u.tabs.tint(colAccentDim)
		default:
			u.tabs.tint(colBackground)
		}
	}
	show := steering || others
	if u.tabs != nil {
		showIn(u.tabs.root, u.selector, show)
	} else if !show { // being built: nothing is drawn yet
		u.selector.Hide()
	}
	if !show {
		return
	}
	switch {
	case u.steerVP != "":
		u.selector.setText(u.remote.Name())
		u.selector.setIcon(theme.MediaMusicIcon())
	case steering:
		// The name alone: the accent says it is elsewhere. (An arrow in
		// front came out with a broken glyph after it in Fyne's font.)
		u.selector.setText(u.remote.Name())
		u.selector.setIcon(theme.ComputerIcon())
	default:
		u.selector.setText(u.net.Name())
		u.selector.setIcon(theme.ComputerIcon())
	}
	u.selector.setAccent(steering)
}

func (u *UI) hiddenPeer(id string) bool {
	for _, h := range u.net.Hidden() {
		if h == id {
			return true
		}
	}
	return false
}

// choosePlayer lists this player, the others online and the virtual
// players.
func (u *UI) choosePlayer() {
	var pop *widget.PopUp
	title := canvas.NewText("Play on", colText)
	title.TextSize = 28 * zoom
	title.TextStyle.Bold = true
	var rows []fyne.CanvasObject
	own := newButton(u.net.Name()+" (this one)", theme.ComputerIcon(), func() { pop.Hide(); u.chooseSteer("") })
	own.setAccent(u.remote == nil)
	rows = append(rows, own)
	for _, p := range u.net.Peers() {
		if !p.Usable() || u.hiddenPeer(p.ID) {
			continue
		}
		b := newButton(p.Name, theme.ComputerIcon(), func() { pop.Hide(); u.chooseSteer(p.ID) })
		b.setAccent(u.remote != nil && u.steerVP == "" && u.remote.ID() == p.ID)
		rows = append(rows, b)
	}
	if u.vs != nil {
		head := canvas.NewText("Virtual players", colDim)
		head.TextSize = textSmall
		rows = append(rows, container.NewPadded(head))
		for _, d := range u.virtualsHere() {
			label := d.Name + " · " + count(len(d.Members), "player")
			if u.vs.Sounding(d.ID) {
				label = "▶ " + label
			}
			b := newButton(label, theme.MediaMusicIcon(), func() { pop.Hide(); u.chooseVirtual(d.ID) })
			b.setAccent(u.steerVP == d.ID)
			edit := newButton("", theme.SettingsIcon(), func() { pop.Hide(); u.editVirtual(d.ID) })
			rows = append(rows, container.NewBorder(nil, nil, nil, edit, b))
		}
	}
	list := newScrollFlick(container.NewVScroll(container.NewVBox(rows...)))
	var bottom []fyne.CanvasObject
	if u.vs != nil {
		bottom = append(bottom, newButton("New virtual player", theme.ContentAddIcon(), func() { pop.Hide(); u.newVirtual() }))
	}
	bottom = append(bottom, newButton("Cancel", nil, func() { pop.Hide() }))
	body := container.NewBorder(title, container.NewGridWithColumns(len(bottom), bottom...), nil, nil, list)
	pop = u.fullPopUp(container.NewCenter(container.NewGridWrap(fyne.NewSize(520*zoom, 440*zoom), body)), nil, nil)
	pop.Show()
}

// virtualsHere are the virtual players this one is a member of, with
// another member online, and the one steered even without (so it can be
// left): the rest are not this player's or belong to another place
// (Service.Present).
func (u *UI) virtualsHere() []virtual.Def {
	var out []virtual.Def
	for _, d := range u.vs.Defs() {
		if d.ID == u.steerVP || u.vs.Present(d.ID) {
			out = append(out, d)
		}
	}
	return out
}

// chooseSteer is a player chosen in the list: steered until chosen
// otherwise, even if a virtual player takes the speakers. This one and a
// virtual player give way to whatever else is heard here (follows).
func (u *UI) chooseSteer(id string) { u.choosing = u.steer(id) }

func (u *UI) chooseVirtual(id string) { u.choosing = u.steerVirtual(id) }

// connect opens the connection to a player to steer in the background, and
// steers it (vp: steering) unless another one was chosen meanwhile: a player
// slow to answer took the place of the one chosen after it.
func (u *UI) connect(what, vp string, open func() (*peer.Remote, error)) {
	u.selector.setText("Connecting …")
	gen := u.steerGen
	go func() {
		r, err := open()
		do(func() {
			if gen != u.steerGen {
				if err == nil {
					r.Close()
				}
				return
			}
			u.choosing = false
			if err != nil {
				u.notice("Cannot steer that " + what + ": " + err.Error())
				u.updateSelector()
				return
			}
			u.steering(r, vp)
		})
	}()
}

// steer makes the interface show and steer a player: id "" is this one. It
// says whether that waits for a connection.
func (u *UI) steer(id string) bool {
	u.steerGen++
	u.choosing = false
	if id == "" {
		if u.remote != nil {
			u.remote.Close()
			u.remote = nil
		}
		u.steerVP = ""
		u.player = u.local
		u.steered()
		return false
	}
	if u.remote != nil && u.steerVP == "" && u.remote.ID() == id {
		u.updateSelector() // it may say that it connects to another
		return false
	}
	u.connect("player", "", func() (*peer.Remote, error) { return u.net.Connect(id) })
	return true
}

// steerVirtual makes the interface show and steer a virtual player. It says
// whether that waits for a connection.
func (u *UI) steerVirtual(id string) bool {
	u.steerGen++
	u.choosing = false
	if u.steerVP == id {
		u.updateSelector()
		return false
	}
	u.connect("virtual player", id, func() (*peer.Remote, error) { return u.vs.Connect(id) })
	return true
}

// steering takes r as the player steered. vp is its virtual player's id,
// "" for a player.
func (u *UI) steering(r *peer.Remote, vp string) {
	if u.remote != nil {
		u.remote.Close()
	}
	u.remote, u.steerVP, u.player = r, vp, r
	r.Listen(u.onPlayerChange)
	r.OnRefused(func(why string) { do(func() { u.notice(why) }) })
	r.OnLost(func() {
		do(func() {
			if u.remote == r {
				name := r.Name()
				u.steer("")
				u.notice(name + " cannot be reached. The buttons play here again.")
			}
		})
	})
	u.steered()
}

// steered redraws what shows the player steered.
func (u *UI) steered() {
	u.updateSelector()
	u.playerChanged()
	u.walze.center(true)
}

// speakers is what the mouse at the panel steers: what the speakers there
// played last - the virtual player, if it is the one shown, or the own
// Walze. A paused virtual player counts, or the click after the one that
// paused it would start the panel's own music.
func (u *UI) speakers() Controller {
	if u.steerVP != "" && u.heard == u.steerVP {
		return u.player
	}
	return u.local
}

// speakersChanged is told what has the speakers now: a virtual player, or
// "" for the own Walze. They fall to the own Walze whenever a virtual
// player pauses, whether the Walze plays or not; only what is heard counts.
func (u *UI) speakersChanged(vp string) {
	if vp == "" {
		u.ownHeard()
		return
	}
	u.nowHeard(vp)
}

// ownHeard looks whether the own Walze is heard. It is asked after every
// change of the player as well: the speakers are the own Walze's already
// when a song on it starts after a virtual player paused, so nothing tells
// of a change of hands then.
func (u *UI) ownHeard() {
	if u.vs == nil || u.vs.Speakers() != "" {
		return
	}
	if _, st, _ := u.local.NowPlaying(); st.Current != 0 && !st.Paused {
		u.nowHeard("")
	}
}

// nowHeard follows the speakers to what they play. The interface shows what
// was heard here last: it stays on a virtual player that pauses, so that
// play starts it again, until something else is heard here or someone
// chooses another player.
func (u *UI) nowHeard(what string) {
	follow := u.follows(what)
	u.heard = what
	switch {
	case !follow:
	case what == "":
		u.steer("")
	default:
		u.steerVirtual(what)
	}
}

// follows says whether the interface goes to what is heard here now. It
// does not while it steers another player, which someone chose, or waits
// for the connection to one chosen. Nor does it go to the own Walze if that
// was heard last: the next song on it is no news, and must not undo the
// choice of a virtual player about to be started.
func (u *UI) follows(what string) bool {
	if u.choosing || u.remote != nil && u.steerVP == "" {
		return false
	}
	return what != "" || u.heard != ""
}

// virtualChanged follows a virtual player being made, changed or removed.
// One this player left is not its own to steer any more (virtualsHere).
func (u *UI) virtualChanged() {
	if u.steerVP != "" {
		d, ok := u.vs.Def(u.steerVP)
		if ok {
			_, ok = d.Member(u.vs.Self())
		}
		if !ok {
			u.steer("")
		}
	}
	u.updateSelector()
	u.playing.update()
	if u.onVirtualChange != nil {
		u.onVirtualChange()
	}
}

// notice tells something with one button to close it.
func (u *UI) notice(msg string) {
	var pop *widget.PopUp
	q := widget.NewLabel(msg)
	q.Wrapping = fyne.TextWrapWord
	ok := newButton("OK", nil, func() { pop.Hide() })
	ok.setAccent(true)
	body := container.NewVBox(q, layout.NewSpacer(), ok)
	pop = u.fullPopUp(container.NewCenter(container.NewGridWrap(fyne.NewSize(520*zoom, 220*zoom), body)), func() { pop.Hide() }, nil)
	pop.Show()
}
