package ui

import (
	"net"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/peer"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

// What the interface shows of the other players on the network: their
// music under their names in the library, grey while they are offline, and
// their cards in the Sources tab. Steering one is in steer.go.

// networkChanged follows a player coming, going or being renamed.
func (u *UI) networkChanged() {
	u.readSources()
	u.sources.update()
	u.browser.refreshSoon()
	u.updateSelector()
}

// readSources notes which sources are other players, the names of the top
// folders, and the devices the sources are on.
func (u *UI) readSources() {
	u.rootNames = map[int64]string{}
	if roots, err := u.db.Roots(); err == nil {
		for _, r := range roots {
			u.rootNames[r.SourceID] = r.Name
		}
	}
	u.peerOf = map[int64]string{}
	u.devices = map[int64]string{}
	if srcs, err := u.db.Sources(); err == nil {
		own := u.db.Name()
		for _, s := range srcs {
			if id, ok := db.PeerOf(s.URL); ok {
				u.peerOf[s.ID] = id
			}
			u.devices[s.ID] = deviceName(s, own)
		}
	}
}

// deviceName is the device a source's songs are on; own is this player's
// name. A share is on the computer that offers it. A share of another player
// still counts as that player: the songs come through it, and stop when it
// does. A radio station is on no device.
func deviceName(s db.Source, own string) string {
	if _, ok := db.PeerOf(s.URL); ok {
		return s.Name
	}
	if source.IsStream(s.URL) {
		return ""
	}
	if loc, err := source.Parse(s.URL); err == nil && loc.Scheme == "smb" {
		if host, _, err := net.SplitHostPort(loc.Host); err == nil {
			return host
		}
		return loc.Host
	}
	return own
}

// device is the name of the device a source is on, for the tag of a song
// found, and whether that is another player. It is empty while the library
// has no other player's music: then there is nothing to tell apart, and the
// tag would only take room from the title.
func (u *UI) device(src int64) (name string, other bool) {
	if len(u.peerOf) == 0 {
		return "", false
	}
	_, other = u.peerOf[src]
	return u.devices[src], other
}

// offline says whether a source is another player that cannot be reached
// now. Its folders and songs stay in the library, grey, and do nothing.
func (u *UI) offline(src int64) bool {
	id, ok := u.peerOf[src]
	return ok && (u.net == nil || !u.net.Online(id))
}

// askText asks for one line of text. Enter is the action, Escape cancels.
func (u *UI) askText(label, placeholder, initial, action string, apply func(string) error) {
	var pop *widget.PopUp
	kb := u.newKeyboard(nil)
	entry := u.formEntry(kb, placeholder, false)
	entry.fill(initial)
	status := canvas.NewText("", colDanger)
	status.TextSize = textSmall
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	save := func() {
		if err := apply(entry.Text); err != nil {
			status.Text = fit(err.Error(), status.TextSize, status.TextStyle, 520*zoom)
			status.Refresh()
			return
		}
		pop.Hide()
	}
	ok := newButton(action, theme.ConfirmIcon(), save)
	ok.setAccent(true)
	form := container.New(layout.NewFormLayout(), formLabel(label), entry)
	buttons := container.NewHBox(layout.NewSpacer(), cancel, ok)
	top := container.NewVBox(form, container.NewBorder(nil, nil, nil, buttons, status))
	kb.show(entry)
	pop = u.fullPopUp(container.NewBorder(top, kb.root, nil, nil), save, nil)
	pop.Show()
	u.win.Canvas().Focus(entry)
}

// ---- the Sources tab -----------------------------------------------------------

// card is a source's frame: text on the left, buttons on the right. The
// buttons stand side by side: one above the other they made every card as
// high as two of them, whatever it had to say.
func card(text fyne.CanvasObject, buttons ...fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(colSurface)
	bg.CornerRadius = 8
	var right fyne.CanvasObject
	if len(buttons) > 0 {
		right = container.NewCenter(container.NewHBox(buttons...))
	}
	return container.NewPadded(container.NewStack(bg, container.NewPadded(
		container.NewBorder(nil, nil, nil, right, text))))
}

// cardButton is a button on a source's card. A phone has no room for its
// text beside the source: there it is the icon alone, wide enough for a thumb.
func cardButton(text string, icon fyne.Resource, onTap func()) *button {
	if zoom < 1 {
		text = ""
	}
	b := newButton(text, icon, onTap)
	b.minWidth = 44
	return b
}

// lines puts labels under each other like the lines of one text.
func lines(labels ...fyne.CanvasObject) fyne.CanvasObject {
	return container.New(tightLines{}, labels...)
}

func smallLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.SizeName = theme.SizeNameCaptionText
	l.Wrapping = fyne.TextWrapWord
	l.Importance = widget.LowImportance
	return l
}

// nameCard is this player: its name, which the others show, and a way to
// change it.
func (s *sourcesTab) nameCard() fyne.CanvasObject {
	name := widget.NewLabel("This player: " + s.u.net.Name())
	name.TextStyle.Bold = true
	n := 0
	for _, p := range s.u.net.Peers() {
		if p.Online {
			n++
		}
	}
	line := "Other players see this name. No other player found on the network."
	if n > 0 {
		line = "Other players see this name. " + count(n, "other player") + " online."
	}
	rename := cardButton("Rename", theme.DocumentCreateIcon(), func() {
		s.u.askText("Name", "e.g. Kitchen", s.u.net.Name(), "Save", func(v string) error {
			if err := s.u.net.SetName(v); err != nil {
				return err
			}
			s.update()
			return nil
		})
	})
	return card(lines(name, smallLabel(line)), rename)
}

// peerCard is another player: its name, whether it is online, how much of
// its music is here, and when it was copied last.
func (s *sourcesTab) peerCard(src db.Source) *sourceCard {
	id, _ := db.PeerOf(src.URL)
	name := widget.NewLabel(src.Name)
	name.TextStyle.Bold = true
	name.Truncation = fyne.TextTruncateEllipsis
	status := smallLabel("")
	c := &sourceCard{status: status}
	s.setStatus(c, src, s.u.progress[src.ID])

	sync := cardButton("Sync", theme.ViewRefreshIcon(), func() { s.u.net.Sync(id) })
	sync.setDisabled(!s.u.net.Online(id))
	hide := cardButton("Hide", theme.VisibilityOffIcon(), func() {
		s.u.confirm("Hide the music of "+src.Name+"?\nIt leaves the library and the Walze, until you show it again.", "Hide", func() {
			s.removing(src.ID)
			go func() { // waits for a copy of its library that runs
				if err := s.u.net.Hide(id); err != nil {
					s.u.log.Warn("cannot hide player", "error", err)
				}
				do(s.u.sourcesChanged)
			}()
		})
	})
	c.root = card(lines(name, status), sync, hide)
	return c
}

// peerAddr is where a player is, as the end of its status line. The port
// only says something when it is not the usual one.
func peerAddr(p peer.Peer) string {
	if p.Addr == "" {
		return ""
	}
	if host, port, err := net.SplitHostPort(p.Addr); err == nil && port == strconv.Itoa(netapi.DefaultPort) {
		return " · " + host
	}
	return " · " + p.Addr
}

// peerStatus is the line under another player's name.
func (s *sourcesTab) peerStatus(src db.Source, p *scan.Progress) (string, bool) {
	id, _ := db.PeerOf(src.URL)
	if p != nil && p.Running {
		return "Copying the library… " + strconv.Itoa(p.Tracks) + " songs so far", false
	}
	other, _ := s.u.net.Peer(id)
	addr := peerAddr(other)
	if other.Online && other.Unreachable != "" {
		// The beacon came through and the port did not: say so, or a
		// blocked firewall looks like a player that is just slow.
		return "Found on the network, but not reachable: " + other.Unreachable +
			" · " + count(src.Tracks, "song") + addr, true
	}
	online := s.u.net != nil && s.u.net.Online(id)
	parts := []string{"Offline"}
	if online {
		parts[0] = "Online"
	}
	parts = append(parts, count(src.Tracks, "song"))
	if !src.LastScan.IsZero() {
		parts = append(parts, "copied "+src.LastScan.Format("02.01.2006 15:04"))
	}
	if online && src.Error != "" {
		parts = append(parts, "last copy failed: "+src.Error)
		return strings.Join(parts, " · ") + addr, true
	}
	return strings.Join(parts, " · ") + addr, false
}

// hiddenCard lists the players whose music was hidden, to show it again.
func (s *sourcesTab) hiddenCard() fyne.CanvasObject {
	ids := s.u.net.Hidden()
	if len(ids) == 0 {
		return nil
	}
	rows := container.NewVBox(smallLabel("Hidden players: their music is not in the library."))
	for _, id := range ids {
		label := "Player " + id[:min(6, len(id))]
		if p, ok := s.u.net.Peer(id); ok {
			label = p.Name
			if !p.Online {
				label += " (offline)"
			}
		}
		show := newButton("Show again", theme.VisibilityIcon(), func() {
			s.u.net.Unhide(id)
			s.u.sourcesChanged()
		})
		rows.Add(container.NewBorder(nil, nil, nil, show, widget.NewLabel(label)))
	}
	return card(rows)
}

// addressCard lists the players named by their address.
func (s *sourcesTab) addressCard() fyne.CanvasObject {
	addrs := s.u.net.Addresses()
	if len(addrs) == 0 {
		return nil
	}
	rows := container.NewVBox(smallLabel("Players asked by address, for a network that hides them."))
	for _, a := range addrs {
		remove := newButton("Remove", theme.DeleteIcon(), func() {
			s.u.net.RemoveAddress(a)
			s.update()
		})
		l := widget.NewLabel(a)
		l.TextStyle.Monospace = true
		rows.Add(container.NewBorder(nil, nil, nil, remove, l))
	}
	return card(rows)
}

// addressForm names a player by its address.
func (s *sourcesTab) addressForm() {
	s.u.askText("Address", "host or host:port, e.g. 192.168.1.20", "", "Add", func(v string) error {
		if _, err := s.u.net.AddAddress(v); err != nil {
			return err
		}
		s.update()
		return nil
	})
}
