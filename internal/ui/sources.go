package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

// sourcesTab lists where the music comes from, each by its full URL, with
// what its last scan found.
type sourcesTab struct {
	u     *UI
	list  *fyne.Container
	cards map[int64]*sourceCard
	root  fyne.CanvasObject
}

type sourceCard struct {
	root   fyne.CanvasObject
	status *widget.Label
}

func (u *UI) buildSources() *sourcesTab {
	s := &sourcesTab{u: u, cards: map[int64]*sourceCard{}}
	add := newButton("Add Source…", theme.ContentAddIcon(), s.add)
	add.setAccent(true)
	s.list = container.NewVBox()
	scroll := container.NewVScroll(s.list)
	s.root = container.NewBorder(container.NewPadded(container.NewHBox(add)), nil, nil, nil, newScrollFlick(scroll))
	return s
}

// update rebuilds the list. It is short and changes rarely, so there is no
// point in being clever about it.
func (s *sourcesTab) update() {
	srcs, err := s.u.db.Sources()
	if err != nil {
		s.u.log.Warn("cannot read sources", "error", err)
	}
	s.list.RemoveAll()
	s.cards = map[int64]*sourceCard{}
	if s.u.net != nil {
		s.list.Add(s.nameCard())
	}
	if len(srcs) == 0 {
		t := canvas.NewText("No music yet. Add a folder, a Windows share or a radio station.", colDim)
		t.TextSize = textMain
		s.list.Add(container.NewPadded(t))
	}
	for _, src := range srcs {
		c := s.card(src)
		s.cards[src.ID] = c
		s.list.Add(c.root)
	}
	if s.u.net != nil {
		for _, extra := range []fyne.CanvasObject{s.hiddenCard(), s.addressCard()} {
			if extra != nil {
				s.list.Add(extra)
			}
		}
	}
	if c := s.u.updateCard(); c != nil {
		s.list.Add(c)
	}
	s.list.Refresh()
}

func (s *sourcesTab) card(src db.Source) *sourceCard {
	if source.IsStream(src.URL) {
		return s.stationCard(src)
	}
	if source.IsPeer(src.URL) && s.u.net != nil {
		return s.peerCard(src)
	}
	// The URL is shown whole, as the concept asks, and wraps where it has
	// to: a share path is long, and cutting it would hide the part that
	// tells two sources apart.
	url := widget.NewLabel(src.URL)
	url.TextStyle.Monospace = true
	url.Wrapping = fyne.TextWrapBreak
	status := widget.NewLabel("")
	status.SizeName = theme.SizeNameCaptionText
	status.Wrapping = fyne.TextWrapWord
	c := &sourceCard{status: status}
	s.setStatus(c, src, s.u.progress[src.ID])

	rescan := newButton("Rescan", theme.ViewRefreshIcon(), func() {
		if cur, err := s.u.db.Source(src.ID); err == nil {
			go s.u.scanner.Start(s.u.ctx, cur) // stops a scan that runs first
		}
	})
	remove := newButton("Remove", theme.DeleteIcon(), func() { s.confirmRemove(src) })
	text := container.NewVBox(url, status)
	bg := canvas.NewRectangle(colSurface)
	bg.CornerRadius = 8
	c.root = container.NewPadded(container.NewStack(bg, container.NewPadded(
		container.NewBorder(nil, nil, nil, container.NewVBox(rescan, remove), text))))
	return c
}

// stationCard is a radio station: its name, its stream's URL, and a Test
// instead of a Rescan - there is nothing to scan, only a station to reach.
func (s *sourcesTab) stationCard(src db.Source) *sourceCard {
	name := widget.NewLabel(src.Name)
	name.TextStyle.Bold = true
	name.Truncation = fyne.TextTruncateEllipsis
	url := widget.NewLabel(src.URL)
	url.TextStyle.Monospace = true
	url.Wrapping = fyne.TextWrapBreak
	status := widget.NewLabel(scan.StationAlbum)
	status.SizeName = theme.SizeNameCaptionText
	status.Wrapping = fyne.TextWrapWord
	status.Importance = widget.LowImportance
	c := &sourceCard{status: status}

	test := newButton("Test", theme.MediaPlayIcon(), func() {
		status.Importance = widget.LowImportance
		status.SetText("Connecting …")
		go func() {
			msg, bad := testStation(s.u.ctx, src.URL)
			do(func() {
				status.Importance = widget.LowImportance
				if bad {
					status.Importance = widget.DangerImportance
				}
				status.SetText(msg)
			})
		}()
	})
	remove := newButton("Remove", theme.DeleteIcon(), func() { s.confirmRemove(src) })
	text := container.NewVBox(name, url, status)
	bg := canvas.NewRectangle(colSurface)
	bg.CornerRadius = 8
	c.root = container.NewPadded(container.NewStack(bg, container.NewPadded(
		container.NewBorder(nil, nil, nil, container.NewVBox(test, remove), text))))
	return c
}

func (s *sourcesTab) setStatus(c *sourceCard, src db.Source, p *scan.Progress) {
	if source.IsStream(src.URL) {
		return // a station's card says what its Test found, not what a scan did
	}
	c.status.Importance = widget.LowImportance
	if source.IsPeer(src.URL) && s.u.net != nil {
		text, bad := s.peerStatus(src, p)
		if bad {
			c.status.Importance = widget.DangerImportance
		}
		c.status.SetText(text)
		return
	}
	var parts []string
	switch {
	case p != nil && p.Running:
		line := "Scanning… " + strconv.Itoa(p.Tracks) + " songs so far"
		if p.Folder != "" {
			line += " · " + p.Folder
		}
		parts = append(parts, line)
	case src.Error != "":
		parts = append(parts, "Last scan failed: "+src.Error)
		c.status.Importance = widget.DangerImportance
	case src.LastScan.IsZero():
		parts = append(parts, "Not scanned yet")
	default:
		parts = append(parts, strconv.Itoa(src.Tracks)+" songs · scanned "+src.LastScan.Format("02.01.2006 15:04"))
	}
	skipped := src.Skipped
	if p != nil && p.Running {
		skipped = p.Skipped
	}
	if len(skipped) > 0 {
		var exts []string
		for ext, n := range skipped {
			exts = append(exts, strconv.Itoa(n)+" "+strings.TrimPrefix(ext, "."))
		}
		sort.Strings(exts)
		parts = append(parts, "cannot play: "+strings.Join(exts, ", "))
	}
	c.status.SetText(strings.Join(parts, " · "))
}

// progress updates one card while its source is scanned.
func (s *sourcesTab) progress(p scan.Progress) {
	c, ok := s.cards[p.SourceID]
	if !ok {
		return
	}
	if !p.Running {
		s.update() // the database now has the result
		return
	}
	if src, err := s.u.db.Source(p.SourceID); err == nil {
		s.setStatus(c, src, &p)
	}
}

func (s *sourcesTab) confirmRemove(src db.Source) {
	msg := "Remove " + src.URL + "?\nIts songs leave the library and the Walze."
	if source.IsStream(src.URL) {
		msg = "Remove the station " + src.Name + "?\nIt leaves the library and the Walze."
	}
	s.u.confirm(msg, "Remove", func() {
		s.removing(src.ID)
		// A share that does not answer keeps the scan, and so this, waiting.
		go func() {
			s.u.scanner.Stop(src.ID)
			if err := s.u.db.RemoveSource(src.ID); err != nil {
				s.u.log.Warn("cannot remove source", "error", err)
			} else {
				s.u.local.SourceRemoved(src.ID)
			}
			do(s.u.sourcesChanged)
		}()
	})
}

// removing says on a source's card that it is on its way out.
func (s *sourcesTab) removing(id int64) {
	if c := s.cards[id]; c != nil {
		c.status.SetText("Removing …")
	}
}

// add asks what kind of source to add.
func (s *sourcesTab) add() {
	var pop *widget.PopUp
	local := newButton("Folder on this device", theme.FolderIcon(), func() { pop.Hide(); s.pickFolder() })
	share := newButton("Windows share", theme.ComputerIcon(), func() { pop.Hide(); s.shareForm() })
	radio := newButton("Internet radio", theme.MediaMusicIcon(), func() { pop.Hide(); s.stationForm() })
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	title := canvas.NewText("Add Source", colText)
	title.TextSize = 28 * zoom
	title.TextStyle.Bold = true
	kinds := []fyne.CanvasObject{title, layout.NewSpacer(), local, share, radio}
	rows := float32(5)
	if s.u.net != nil {
		// Other players turn up by themselves; this is for a network that
		// keeps their beacons out.
		kinds = append(kinds, newButton("Player by address", theme.ComputerIcon(), func() { pop.Hide(); s.addressForm() }))
		rows++
	}
	body := container.NewVBox(append(kinds, layout.NewSpacer(), cancel)...)
	pop = s.u.fullPopUp(container.NewCenter(container.NewGridWrap(fyne.NewSize(420*zoom, (64*rows+60)*zoom), body)))
	pop.Show()
}

// added stores a new source and scans it at once.
func (s *sourcesTab) added(url, user, password string) error {
	id, err := s.u.db.AddSource(url, user, password)
	if err != nil {
		return err
	}
	src, err := s.u.db.Source(id)
	if err != nil {
		return err
	}
	s.u.scanner.Start(s.u.ctx, src)
	s.u.sourcesChanged()
	return nil
}

// addedStation stores a new radio station. Its "scan" only writes it into the
// library, without going to the network.
func (s *sourcesTab) addedStation(name, url string) error {
	id, err := s.u.db.AddStation(name, url)
	if err != nil {
		return err
	}
	src, err := s.u.db.Source(id)
	if err != nil {
		return err
	}
	s.u.scanner.Start(s.u.ctx, src)
	s.u.sourcesChanged()
	return nil
}

// ---- a folder on this device ---------------------------------------------------

// pickFolder is a folder chooser made for a finger: big rows, a way up that
// is always in the same place, and one button to take the folder on screen.
func (s *sourcesTab) pickFolder() {
	var pop *widget.PopUp
	dir, _ := os.UserHomeDir()
	if dir == "" {
		dir = "/"
	}
	var dirs []string

	where := canvas.NewText("", colText)
	where.TextSize = textMain
	where.TextStyle.Monospace = true
	errText := canvas.NewText("", colDanger)
	errText.TextSize = textSmall

	var list *widget.List
	var fl *flick
	load := func(d string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			errText.Text = err.Error()
			errText.Refresh()
			return
		}
		errText.Text = ""
		errText.Refresh()
		dir = d
		dirs = dirs[:0]
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if st, err := os.Stat(filepath.Join(d, e.Name())); err == nil && st.IsDir() {
				dirs = append(dirs, e.Name())
			}
		}
		sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j]) })
		where.Text = fitLeft(dir, where.TextSize, where.TextStyle, 760*zoom)
		where.Refresh()
		fl.halt()
		list.Refresh()
		list.ScrollToTop()
	}
	list = widget.NewList(
		func() int { return len(dirs) },
		func() fyne.CanvasObject {
			r := newTapRow(theme.FolderIcon(), func(r *tapRow) {
				if fl.scrolling() {
					fl.tapped()
					return
				}
				load(filepath.Join(dir, dirs[r.idx]))
			})
			r.fl = fl
			return r
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			r := o.(*tapRow)
			r.idx = id
			r.look.set(dirs[id], "", colText, colDim, colSurface, false)
		},
	)
	fl = newListFlick(list, func() int { return len(dirs) })

	up := newButton("Parent folder", theme.MoveUpIcon(), func() { load(filepath.Dir(dir)) })
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	use := newButton("Use this folder", theme.ConfirmIcon(), func() {
		if err := s.added("file://"+dir, "", ""); err != nil {
			errText.Text = err.Error()
			errText.Refresh()
			return
		}
		pop.Hide()
	})
	use.setAccent(true)

	top := container.NewVBox(where, errText)
	bottom := container.NewGridWithColumns(3, up, cancel, use)
	pop = s.u.fullPopUp(container.NewBorder(top, bottom, nil, nil, fl))
	load(dir)
	pop.Show()
}

// tapRow is a list row that does one thing on a tap.
type tapRow struct {
	widget.BaseWidget
	look  *rowLook
	idx   int
	onTap func(*tapRow)
	// fl is the list the row is in, told of every press so it stops coasting.
	fl *flick
}

func newTapRow(icon fyne.Resource, onTap func(*tapRow)) *tapRow {
	r := &tapRow{onTap: onTap}
	r.look = newRowLook(newIconBox(icon, 26), 44)
	r.ExtendBaseWidget(r)
	return r
}

func (r *tapRow) CreateRenderer() fyne.WidgetRenderer { return &rowRenderer{look: r.look} }
func (r *tapRow) Tapped(*fyne.PointEvent)             { r.onTap(r) }

// MouseDown and TouchDown pass a press on to the list, which stops coasting.
func (r *tapRow) MouseDown(*desktop.MouseEvent)  { r.catch() }
func (r *tapRow) MouseUp(*desktop.MouseEvent)    {}
func (r *tapRow) TouchDown(*mobile.TouchEvent)   { r.catch() }
func (r *tapRow) TouchUp(*mobile.TouchEvent)     {}
func (r *tapRow) TouchCancel(*mobile.TouchEvent) {}

func (r *tapRow) catch() {
	if r.fl != nil {
		r.fl.catch()
	}
}

// ---- a Windows share -------------------------------------------------------

// shareForm asks for a share's address and login, with the on-screen
// keyboard at the bottom typing into whichever field was touched last.
func (s *sourcesTab) shareForm() {
	var pop *widget.PopUp
	kb := newKeyboard(nil)
	point := func(e *touchEntry) { kb.show(e) }
	host := newTouchEntry("Server, e.g. nas or 192.168.1.10", false, point)
	share := newTouchEntry("Share, e.g. Music", false, point)
	dir := newTouchEntry("Folder in the share (optional)", false, point)
	user := newTouchEntry("User (optional)", false, point)
	pass := newTouchEntry("Password", true, point)

	status := canvas.NewText("", colDim)
	status.TextSize = textSmall

	url := func() (string, error) {
		h, sh := strings.TrimSpace(host.Text), strings.Trim(strings.TrimSpace(share.Text), `/\`)
		u := "smb://" + h + "/" + sh
		if d := strings.Trim(strings.TrimSpace(dir.Text), `/\`); d != "" {
			u += "/" + strings.ReplaceAll(d, `\`, "/")
		}
		loc, err := source.Parse(u)
		if err != nil {
			return "", err
		}
		return loc.String(), nil
	}
	say := func(msg string, bad bool) {
		status.Text = msg
		status.Color = colDim
		if bad {
			status.Color = colDanger
		}
		status.Refresh()
	}

	test := newButton("Test", nil, nil)
	test.onTap = func() {
		u, err := url()
		if err != nil {
			say(err.Error(), true)
			return
		}
		say("Connecting to "+u+" …", false)
		cred := source.Credentials{User: user.Text, Password: pass.Text}
		go func() {
			msg, bad := testShare(u, cred)
			do(func() { say(msg, bad) })
		}()
	}
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	add := newButton("Add", theme.ConfirmIcon(), func() {
		u, err := url()
		if err != nil {
			say(err.Error(), true)
			return
		}
		if err := s.added(u, user.Text, pass.Text); err != nil {
			say(err.Error(), true)
			return
		}
		pop.Hide()
	})
	add.setAccent(true)

	form := container.New(layout.NewFormLayout(),
		formLabel("Server"), host,
		formLabel("Share"), share,
		formLabel("Folder"), dir,
		formLabel("User"), user,
		formLabel("Password"), pass,
	)
	buttons := container.NewHBox(layout.NewSpacer(), test, cancel, add)
	top := container.NewVBox(form, container.NewBorder(nil, nil, nil, buttons, status))
	kb.root.Show()
	kb.target = host
	pop = s.u.fullPopUp(container.NewBorder(top, kb.root, nil, nil))
	pop.Show()
	s.u.win.Canvas().Focus(host)
}

func formLabel(s string) *canvas.Text {
	t := canvas.NewText(s, colDim)
	t.TextSize = textMain
	return t
}

// testShare connects and lists the folder, which is exactly what a scan will
// need to do first.
func testShare(url string, cred source.Credentials) (string, bool) {
	loc, err := source.Parse(url)
	if err != nil {
		return err.Error(), true
	}
	done := make(chan struct{})
	var msg string
	var bad bool
	go func() {
		defer close(done)
		fs, err := source.Open(loc, cred)
		if err != nil {
			msg, bad = "Cannot connect: "+err.Error(), true
			return
		}
		defer fs.Close()
		entries, err := fs.ReadDir("")
		if err != nil {
			msg, bad = "Connected, but cannot read the folder: "+err.Error(), true
			return
		}
		msg = "Works: " + strconv.Itoa(len(entries)) + " entries in the folder"
	}()
	select {
	case <-done:
		return msg, bad
	case <-time.After(20 * time.Second):
		return "No answer from the server", true
	}
}

// ---- an internet radio station ---------------------------------------------

// stationForm asks for a station's name and the URL of its stream. Test
// plays a second of it into nothing and fills in the name the station gives
// itself, if none was typed yet.
func (s *sourcesTab) stationForm() {
	var pop *widget.PopUp
	kb := newKeyboard(nil)
	point := func(e *touchEntry) { kb.show(e) }
	name := newTouchEntry("Name, e.g. Radio RaBe", false, point)
	url := newTouchEntry("Stream URL, e.g. https://stream.rabe.ch/livestream/rabe-hd.mp3", false, point)

	status := canvas.NewText("", colDim)
	status.TextSize = textSmall
	say := func(msg string, bad bool) {
		status.Text = fit(msg, status.TextSize, status.TextStyle, 520*zoom)
		status.Color = colDim
		if bad {
			status.Color = colDanger
		}
		status.Refresh()
	}
	streamURL := func() (string, bool) {
		u := strings.TrimSpace(url.Text)
		if !source.IsStream(u) {
			say("The URL has to start with http:// or https://", true)
			return "", false
		}
		return u, true
	}

	test := newButton("Test", nil, nil)
	test.onTap = func() {
		u, ok := streamURL()
		if !ok {
			return
		}
		say("Connecting …", false)
		go func() {
			info, err := probe(s.u.ctx, u)
			do(func() {
				if err != nil {
					say("Cannot play it: "+err.Error(), true)
					return
				}
				if strings.TrimSpace(name.Text) == "" && info.Name != "" {
					name.SetText(info.Name)
				}
				say(describeStream(info), false)
			})
		}()
	}
	cancel := newButton("Cancel", nil, func() { pop.Hide() })
	add := newButton("Add", theme.ConfirmIcon(), func() {
		u, ok := streamURL()
		if !ok {
			return
		}
		n := strings.TrimSpace(name.Text)
		if n == "" {
			say("Give the station a name", true)
			return
		}
		if err := s.addedStation(n, u); err != nil {
			say(err.Error(), true)
			return
		}
		pop.Hide()
	})
	add.setAccent(true)

	form := container.New(layout.NewFormLayout(),
		formLabel("Name"), name,
		formLabel("Stream"), url,
	)
	buttons := container.NewHBox(layout.NewSpacer(), test, cancel, add)
	top := container.NewVBox(form, container.NewBorder(nil, nil, nil, buttons, status))
	kb.root.Show()
	kb.target = name
	pop = s.u.fullPopUp(container.NewBorder(top, kb.root, nil, nil))
	pop.Show()
	s.u.win.Canvas().Focus(name)
}

// stationTimeout is how long Test waits for a station to send a second of
// its stream.
const stationTimeout = 20 * time.Second

func probe(ctx context.Context, url string) (audio.StreamInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, stationTimeout)
	defer cancel()
	info, err := audio.ProbeStream(ctx, url)
	if errors.Is(err, context.DeadlineExceeded) || (err != nil && ctx.Err() == context.DeadlineExceeded) {
		return info, errors.New("no answer from the station")
	}
	return info, err
}

// testStation is a station card's Test.
func testStation(ctx context.Context, url string) (string, bool) {
	info, err := probe(ctx, url)
	if err != nil {
		return "Cannot play it: " + err.Error(), true
	}
	return describeStream(info), false
}

// describeStream says what a Test found: "Works: MP3 · 128 kbit/s · now: …".
func describeStream(info audio.StreamInfo) string {
	parts := []string{"Works: " + codecName(info.Codec)}
	if info.Bitrate > 0 {
		parts = append(parts, strconv.Itoa(info.Bitrate)+" kbit/s")
	}
	if info.Title != "" {
		parts = append(parts, "now: "+info.Title)
	}
	return strings.Join(parts, " · ")
}

func codecName(c string) string {
	switch c {
	case "mp3", "mp3float":
		return "MP3"
	case "aac":
		return "AAC"
	case "vorbis":
		return "Ogg Vorbis"
	case "opus":
		return "Ogg Opus"
	case "flac":
		return "FLAC"
	}
	return strings.ToUpper(c)
}
