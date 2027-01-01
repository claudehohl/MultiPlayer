package ui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/db"
)

// browser is the left half of the Search tab: the library in two columns,
// like the iPod's menus. The left column lists the folders of one level with
// one of them chosen; the right one shows what is in the chosen folder. A
// folder tapped on the right moves everything one level down.
//
// Typing a search replaces both columns with results - matching folders on
// the left, matching songs on the right - until the search is cleared.
//
// On a phone held upright only the right column is there (one): a tapped
// folder opens in its place, and the top is the list of the sources. A search
// shows the folders found above the songs.
type browser struct {
	u *UI

	// one says there is a single column, see libraryLayout.
	one bool

	level    int64 // the folder whose folders are on the left; 0 for the top
	selected int64 // the folder chosen on the left, shown on the right; 0, the top, only with one column

	left  []db.Folder
	right []entry

	// The keyboard's place in the columns (keys.go): which column has it,
	// and the row on the right, or on the left while searching (browsing,
	// the left one is the chosen folder). nav is set once an arrow key was
	// used, and only then is the place shown.
	navCol, navRight, navLeft int
	nav                       bool
	// typed is the name being typed to jump to a row (typeAhead).
	typed   string
	typedAt time.Time

	query     string
	words     []string // the query as searched for: what the rows highlight
	searchGen int
	// searchStop cancels the search running, nil when none does.
	searchStop func()
	// searchDue says a search is about to run, once the typing pauses.
	searchDue bool
	// refreshDue says the columns follow a scan shortly (refreshSoon).
	refreshDue bool
	debounce   *time.Timer

	leftList, rightList   *widget.List
	leftFlick, rightFlick *flick
	parent                *button
	where                 *canvas.Text
	search                *touchEntry
	clear                 *button
	root                  fyne.CanvasObject
}

// entry is a row on the right: a folder or a song.
type entry struct {
	folder *db.Folder
	track  *db.Track
}

func (u *UI) buildBrowser() *browser {
	b := &browser{u: u}

	b.leftList = widget.NewList(
		func() int { return len(b.left) },
		func() fyne.CanvasObject { return newFolderRow(b, 0) },
		func(id widget.ListItemID, o fyne.CanvasObject) { o.(*folderRow).show(id) },
	)
	b.rightList = widget.NewList(
		func() int { return len(b.right) },
		func() fyne.CanvasObject {
			return container.NewStack(newFolderRow(b, 1), newTrackRow(b))
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			objs := o.(*fyne.Container).Objects
			fr, tr := objs[0].(*folderRow), objs[1].(*trackRow)
			if id >= len(b.right) {
				return
			}
			if e := b.right[id]; e.folder != nil {
				tr.Hide()
				fr.Show()
				fr.show(id)
			} else {
				fr.Hide()
				tr.Show()
				tr.show(id)
			}
		},
	)
	b.leftFlick = newListFlick(b.leftList, func() int { return len(b.left) })
	b.rightFlick = newListFlick(b.rightList, func() int { return len(b.right) })

	b.search = newTouchEntry("Search", false, func(e *touchEntry) { u.keyboard.show(e) })
	b.search.OnChanged = b.searchChanged
	// Down or Enter in the field goes on to the results, Escape too.
	b.search.onKey = func(k fyne.KeyName) bool {
		switch k {
		case fyne.KeyDown, fyne.KeyReturn, fyne.KeyEnter, fyne.KeyEscape:
			b.leaveSearch()
			return true
		}
		return false
	}
	b.clear = newButton("", theme.ContentClearIcon(), func() {
		b.search.SetText("")
		u.keyboard.hide()
		u.win.Canvas().Unfocus()
	})

	b.parent = newButton("Parent folder", theme.MoveUpIcon(), b.up)
	if zoom < 1 {
		// Upright the library has half a phone's width: beside the words
		// there was no room for the path.
		b.parent.setText("")
		b.parent.minWidth = 44
	}
	b.where = canvas.NewText("", colDim)
	b.where.TextSize = textSmall

	searchBar := container.NewBorder(nil, nil, nil, b.clear, b.search)
	header := container.NewBorder(nil, nil, b.parent, nil, container.NewPadded(b.where))
	// While typing, the keyboard takes half the screen; the way up is not
	// needed then, and its row is better spent on results.
	u.keyboard.onVisible = func(up bool) {
		if up {
			header.Hide()
		} else {
			header.Show()
		}
	}
	columns := container.New(libraryLayout{b: b, upright: zoom < 1, two: fixedRatio{share: 0.45}},
		b.leftFlick, b.rightFlick)
	b.root = container.NewBorder(container.NewVBox(searchBar, header), nil, nil, nil, columns)
	return b
}

// libraryLayout lays out the library's two columns. With upright set, a room
// taller than wide has the right one only. The two were above each other there
// once: two lists that both scroll, and the lower one changing with a tap on
// the upper one, were confusing.
type libraryLayout struct {
	b       *browser
	upright bool
	two     fixedRatio
}

func (l libraryLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	one := l.upright && size.Height > size.Width
	if one != l.b.one {
		// Not now: it reads the database and refreshes the lists, whose
		// layout this is.
		do(func() { l.b.setOne(one) })
	}
	if !one {
		objs[0].Show()
		l.two.Layout(objs, size)
		return
	}
	objs[0].Hide()
	objs[1].Resize(size)
	objs[1].Move(fyne.NewPos(0, 0))
}

func (l libraryLayout) MinSize(objs []fyne.CanvasObject) fyne.Size { return l.two.MinSize(objs) }

// setOne changes between one column and two, and stays in the same folder.
func (b *browser) setOne(one bool) {
	if b.one != one {
		b.one = one
		b.navCol = 0
		b.load(true)
	}
}

// ---- rows --------------------------------------------------------------------

// libRow is what folder and song rows share: how they look, and that a drag
// on them either scrolls their list or picks them up.
type libRow struct {
	widget.BaseWidget
	// self is the row as the canvas knows it, the folderRow or trackRow
	// this is embedded in: the driver finds that in its tree, not this.
	self fyne.CanvasObject
	b    *browser
	col  int // 0 left, 1 right
	idx  int
	look *rowLook
	icon *iconBox
	g    gesture
	last fyne.Position
	went bool

	// press numbers the presses, for the timer of an earlier one (pickHold).
	// picked says this press picked the row up by holding it, moved that the
	// finger has moved since: without that the driver knows of no drag, and
	// no DragEnd will come.
	press         int
	picked, moved bool
}

// pickHold is how long a finger rests on a row before it picks it up. Only on
// a phone: a push to the right picks it up at once, but a thumb seldom moves
// straight to the side, and a drag up or down scrolls.
const pickHold = 300 * time.Millisecond

func (r *libRow) CreateRenderer() fyne.WidgetRenderer { return &rowRenderer{look: r.look} }

// MouseDown and TouchDown pass a press on to the list, which stops coasting.
func (r *libRow) MouseDown(*desktop.MouseEvent) { r.flick().catch() }
func (r *libRow) MouseUp(*desktop.MouseEvent)   {}

// TouchDown also begins to wait for pickHold - but not for a finger that
// only came down to stop the list.
func (r *libRow) TouchDown(ev *mobile.TouchEvent) {
	r.press++
	r.picked, r.moved = false, false
	coasting := r.flick().coasting
	r.flick().catch()
	if coasting {
		return
	}
	press, at := r.press, ev.Position
	time.AfterFunc(pickHold, func() {
		do(func() {
			if r.press == press {
				r.pickUp(at)
			}
		})
	})
}

func (r *libRow) TouchUp(*mobile.TouchEvent)     { r.lift() }
func (r *libRow) TouchCancel(*mobile.TouchEvent) { r.lift() }

// pickUp picks the row up under a resting finger, at a point on the row. From
// here on it is dragged like one pushed to the right, in any direction.
func (r *libRow) pickUp(at fyne.Position) {
	if r.g.mode != undecided {
		return
	}
	p, ok := r.b.payload(r.col, r.idx)
	if !ok {
		return
	}
	r.g.mode, r.went, r.picked = dragging, true, true
	r.last = fyne.CurrentApp().Driver().AbsolutePositionForObject(r.self).Add(at)
	r.b.u.drag.start(p, r.last)
}

// lift ends the wait, and a drag that never moved: the driver sends no
// DragEnd for that one, and its label would stay on the screen.
func (r *libRow) lift() {
	r.press++
	if r.picked && !r.moved {
		r.DragEnd()
	}
}

func (r *libRow) flick() *flick {
	if r.col == 0 {
		return r.b.leftFlick
	}
	return r.b.rightFlick
}

func (r *libRow) Dragged(ev *fyne.DragEvent) {
	r.last = dragAt(r.self, ev)
	r.moved = true
	mode := r.g.feed(ev)
	if mode != undecided {
		r.press++ // known now: no more waiting for pickHold
	}
	switch mode {
	case scrolling:
		if !r.went {
			r.went = true
			r.flick().Dragged(r.g.pending(ev))
			return
		}
		r.flick().Dragged(ev)
	case dragging:
		if !r.went {
			r.went = true
			if p, ok := r.b.payload(r.col, r.idx); ok {
				r.b.u.drag.start(p, r.last)
			}
			return
		}
		r.b.u.drag.move(r.last)
	}
}

func (r *libRow) DragEnd() {
	switch r.g.mode {
	case scrolling:
		r.flick().DragEnd()
	case dragging:
		r.b.u.drag.end(r.last)
	}
	r.g.reset()
	r.went = false
}

// folderRow is a folder: a tap opens it.
type folderRow struct{ libRow }

func newFolderRow(b *browser, col int) *folderRow {
	r := &folderRow{libRow{b: b, col: col}}
	r.self = r
	r.icon = newIconBox(theme.FolderIcon(), 26)
	r.look = newRowLook(r.icon, 40)
	r.ExtendBaseWidget(r)
	return r
}

func (r *folderRow) show(i int) {
	r.idx = i
	var f db.Folder
	sub := ""
	if r.col == 0 {
		if i >= len(r.b.left) {
			return
		}
		f = r.b.left[i]
	} else {
		f = *r.b.right[i].folder
	}
	if r.b.query != "" {
		sub = r.b.u.folderPath(f, false)
	}
	bg, fg := colSurface, colText
	if r.col == 0 && r.b.query == "" && f.ID == r.b.selected {
		bg, fg = colAccent, colOnAccent
		if r.b.nav && r.b.navCol == 1 {
			// The keys are on the right: the folder stays marked, dimmer.
			bg, fg = colAccentDim, colText
		}
	}
	if r.b.navAt(r.col, i) {
		bg, fg = colAccent, colOnAccent
	}
	if r.b.u.offline(f.SourceID) {
		// Another player, not reachable now: there, but nothing to open.
		fg = colDim
		sub = strings.TrimPrefix(sub+" · offline", " · ")
	}
	r.look.set(f.Name, sub, fg, colDim, bg, false)
	r.look.mark(r.b.words)
}

func (r *folderRow) Tapped(*fyne.PointEvent) {
	if r.picked {
		return // held to pick it up, and let go again
	}
	if fl := r.flick(); fl.scrolling() {
		fl.tapped()
		return
	}
	if f, ok := r.b.folderAt(r.col, r.idx); ok && r.b.u.offline(f.SourceID) {
		return
	}
	if r.col == 0 {
		r.b.tapLeft(r.idx)
	} else {
		r.b.tapRight(r.idx)
	}
}

// trackRow is a song: a double tap plays it at once.
type trackRow struct{ libRow }

func newTrackRow(b *browser) *trackRow {
	r := &trackRow{libRow{b: b, col: 1}}
	r.self = r
	r.icon = newIconBox(theme.MediaMusicIcon(), 24)
	r.look = newRowLook(r.icon, 40)
	r.look.addTag()
	r.ExtendBaseWidget(r)
	return r
}

func (r *trackRow) show(i int) {
	r.idx = i
	t := r.b.right[i].track
	bg, fg, subFg := colSurface, colText, colDim
	if r.b.navAt(1, i) {
		bg, fg, subFg = colAccent, colOnAccent, colOnAccent
	}
	detail := trackDetail(*t)
	if r.b.u.offline(t.SourceID) {
		fg = colDim
		detail = strings.TrimPrefix(detail+" · offline", " · ")
	}
	// Results come from every device at once, and the same song on two of
	// them looks the same: say which is where. While browsing, the path over
	// the columns says it. This player's name is the bright one: its songs are
	// the ones to take, as another device can freeze or leave.
	tag, tagFg := "", colText
	if r.b.query != "" {
		var other bool
		if tag, other = r.b.u.device(t.SourceID); other {
			tagFg = colDim
		}
	}
	r.look.setTag(tag, tagFg)
	r.look.set(t.DisplayTitle(), detail, fg, subFg, bg, false)
	r.look.mark(r.b.words)
}

func (r *trackRow) DoubleTapped(*fyne.PointEvent) {
	if r.picked {
		return
	}
	if fl := r.flick(); fl.scrolling() {
		fl.tapped()
		return
	}
	if r.idx < len(r.b.right) && r.b.right[r.idx].track != nil && !r.b.u.offline(r.b.right[r.idx].track.SourceID) {
		r.b.u.player.PlayNow(r.b.right[r.idx].track.ID)
	}
}

// trackDetail is the small line under a song's title.
func trackDetail(t db.Track) string {
	parts := []string{}
	if t.Artist != "" {
		parts = append(parts, t.Artist)
	}
	if t.Album != "" {
		parts = append(parts, t.Album)
	}
	if t.Bounds != nil {
		parts = append(parts, fmtDuration(t.Bounds.End-t.Bounds.Start))
	}
	return strings.Join(parts, " · ")
}

// ---- navigation --------------------------------------------------------------

// folderAt is the folder in a row, if the row is one.
func (b *browser) folderAt(col, i int) (db.Folder, bool) {
	if col == 0 {
		if i < len(b.left) {
			return b.left[i], true
		}
		return db.Folder{}, false
	}
	if i < len(b.right) && b.right[i].folder != nil {
		return *b.right[i].folder, true
	}
	return db.Folder{}, false
}

// payload is what a row carries when it is dragged. Nothing from a player
// offline: it could not be played.
func (b *browser) payload(col, i int) (payload, bool) {
	if f, ok := b.folderAt(col, i); ok && b.u.offline(f.SourceID) {
		return payload{}, false
	}
	if col == 1 && i < len(b.right) && b.right[i].track != nil && b.u.offline(b.right[i].track.SourceID) {
		return payload{}, false
	}
	if col == 0 {
		if i >= len(b.left) {
			return payload{}, false
		}
		return payload{folder: b.left[i].ID, label: b.left[i].Name}, true
	}
	if i >= len(b.right) {
		return payload{}, false
	}
	if e := b.right[i]; e.folder != nil {
		return payload{folder: e.folder.ID, label: e.folder.Name}, true
	} else {
		return payload{track: e.track.ID, label: e.track.DisplayTitle()}, true
	}
}

func (b *browser) tapLeft(i int) {
	if i >= len(b.left) {
		return
	}
	b.navCol = 0
	f := b.left[i]
	if b.query != "" {
		b.openFound(f)
		return
	}
	b.selected = f.ID
	b.leftList.Refresh()
	b.loadRight()
	b.rightFlick.halt()
	b.rightList.ScrollToTop()
	b.showWhere()
}

// openFound goes to a folder found by searching, and the search is done.
func (b *browser) openFound(f db.Folder) {
	b.search.SetText("")
	b.u.keyboard.hide()
	b.level, b.selected = f.ParentID, f.ID
	b.reload()
	b.rightList.ScrollToTop()
}

func (b *browser) tapRight(i int) {
	if i >= len(b.right) || b.right[i].folder == nil {
		return
	}
	f := *b.right[i].folder
	b.navCol = 0
	if b.query != "" {
		b.openFound(f) // one column: the folders found are here too
		return
	}
	b.level, b.selected = b.selected, f.ID
	b.reload()
	b.rightList.ScrollToTop()
}

// up goes one level up. The folder that was the level becomes the chosen one,
// so the way back down is right there.
func (b *browser) up() {
	if b.query != "" {
		b.search.SetText("")
		return
	}
	if b.one {
		b.upOne()
		return
	}
	if b.level == 0 {
		return
	}
	f, err := b.u.db.Folder(b.level)
	if err != nil {
		b.level, b.selected = 0, 0
	} else {
		b.level, b.selected = f.ParentID, f.ID
	}
	b.reload()
}

// upOne goes one level up with a single column. The folder it comes from is
// in view again, or a long list would start over at every way back.
func (b *browser) upOne() {
	if b.selected == 0 {
		return
	}
	from := b.selected
	f, _ := b.u.db.Folder(from) // gone meanwhile: to the top
	b.level, b.selected = 0, f.ParentID
	if b.selected != 0 {
		if p, err := b.u.db.Folder(b.selected); err == nil {
			b.level = p.ParentID
		}
	}
	b.reload()
	b.rightList.ScrollToTop()
	for i, e := range b.right {
		if e.folder != nil && e.folder.ID == from {
			b.rightList.ScrollTo(i)
		}
	}
}

// reload reads both columns afresh, keeping the place if it still exists, and
// shows the chosen folder. It is for what the user did: going into a folder,
// back up, a source added.
func (b *browser) reload() { b.load(false) }

// scanRefresh is how often the columns follow a scan in progress at most.
const scanRefresh = time.Second

// refreshSoon brings the columns up to date with a scan in progress, so new
// folders turn up as they are found. A scan reports several times a second;
// the columns follow at most once every scanRefresh, and where they stand: a
// list being flicked keeps coasting, and nothing jumps back to the chosen
// folder.
func (b *browser) refreshSoon() {
	if b.refreshDue {
		return
	}
	b.refreshDue = true
	time.AfterFunc(scanRefresh, func() {
		do(func() {
			b.refreshDue = false
			b.load(true)
		})
	})
}

// load reads both columns. keep leaves them where they are (refreshSoon).
func (b *browser) load(keep bool) {
	if b.query != "" {
		// A scan reports several times a second. The results are refreshed
		// where they stand, unless a search is running or about to run:
		// that one brings the latest results anyway, and a refresh must not
		// cancel what was just typed.
		if !b.searchDue && b.searchStop == nil {
			b.runSearch(b.query, true)
		}
		return
	}
	if b.level != 0 {
		if _, err := b.u.db.Folder(b.level); err != nil {
			b.level, b.selected = 0, 0
		}
	}
	folders, err := b.u.db.SubFolders(b.level)
	if err != nil {
		b.u.log.Warn("cannot read folders", "error", err)
	}
	b.left = folders
	found := -1
	for i, f := range folders {
		if f.ID == b.selected {
			found = i
		}
	}
	if found < 0 {
		b.selected = 0
		if b.one {
			b.level = 0 // the top, or the folder is gone: back to there
		} else if len(folders) > 0 {
			b.selected, found = folders[0].ID, 0
		}
	}
	b.loadRight()
	if !keep {
		b.leftFlick.halt()
		b.rightFlick.halt()
	}
	b.leftList.Refresh()
	b.rightList.Refresh()
	if found >= 0 && !keep {
		b.leftList.ScrollTo(found)
	}
	b.showWhere()
}

func (b *browser) loadRight() {
	b.right = b.right[:0]
	if b.selected == 0 && !b.one {
		b.rightList.Refresh()
		return
	}
	subs, err := b.u.db.SubFolders(b.selected)
	if err != nil {
		b.u.log.Warn("cannot read folders", "error", err)
	}
	tracks, err := b.u.db.FolderTracks(b.selected)
	if err != nil {
		b.u.log.Warn("cannot read songs", "error", err)
	}
	for i := range subs {
		b.right = append(b.right, entry{folder: &subs[i]})
	}
	for i := range tracks {
		b.right = append(b.right, entry{track: &tracks[i]})
	}
	b.rightList.Refresh()
}

// showWhere writes the path of the chosen folder over the columns.
func (b *browser) showWhere() {
	top := b.level == 0
	if b.one {
		top = b.selected == 0
	}
	b.parent.setDisabled(top && b.query == "")
	text := "Library"
	if b.query != "" {
		songs := len(b.right)
		if b.one {
			songs -= len(b.left) // the folders are there too
		}
		text = count(len(b.left), "folder") + ", " + count(songs, "song")
		if songs >= db.SearchLimit {
			text = count(len(b.left), "folder") + ", first " + count(songs, "song")
		}
	} else if b.selected != 0 {
		if f, err := b.u.db.Folder(b.selected); err == nil {
			text = b.u.folderPath(f, true)
		}
	}
	w := b.where.Size().Width
	if w <= 0 {
		w = 300 * zoom
	}
	b.where.Text = fitLeft(text, b.where.TextSize, b.where.TextStyle, w)
	b.where.Refresh()
}

// ---- search ------------------------------------------------------------------

// searchDelay lets a few letters arrive before the database is asked. On the
// Pi, a query per keystroke would make the keyboard feel sticky.
const searchDelay = 150 * time.Millisecond

func (b *browser) searchChanged(q string) {
	if b.debounce != nil {
		b.debounce.Stop()
	}
	q = strings.TrimSpace(q)
	if q == "" {
		b.searchGen++
		b.stopSearch()
		b.searchDue = false
		b.query = ""
		b.words = nil
		b.reload()
		return
	}
	b.searchDue = true
	b.debounce = time.AfterFunc(searchDelay, func() {
		do(func() {
			b.searchDue = false
			b.runSearch(q, false)
		})
	})
}

// stopSearch stops the search still running, if any: nobody waits for it any
// more, and on a Pi it would take the processor from the music.
func (b *browser) stopSearch() {
	if b.searchStop != nil {
		b.searchStop()
		b.searchStop = nil
	}
}

// runSearch searches and shows the results. A new search starts at the top of
// both columns; a refresh (keep) - new songs found by a scan - leaves them
// where they are, and a list being flicked goes on coasting.
func (b *browser) runSearch(q string, keep bool) {
	b.searchGen++
	gen := b.searchGen
	b.stopSearch()
	ctx, cancel := context.WithCancel(context.Background())
	b.searchStop = cancel
	go func() {
		folders, err1 := b.u.db.SearchFolders(ctx, q)
		tracks, err2 := b.u.db.SearchTracks(ctx, q)
		if ctx.Err() != nil {
			return
		}
		if err1 != nil || err2 != nil {
			b.u.log.Warn("search failed", "folders", err1, "songs", err2)
		}
		do(func() {
			if gen != b.searchGen {
				return
			}
			b.stopSearch() // done: a refresh may run again
			b.query = q
			b.words = []string{db.SearchQuery(q)}
			b.left = folders
			b.right = b.right[:0]
			if b.one {
				for i := range folders {
					b.right = append(b.right, entry{folder: &folders[i]})
				}
			}
			for i := range tracks {
				b.right = append(b.right, entry{track: &tracks[i]})
			}
			if keep {
				b.navLeft = min(b.navLeft, max(0, len(b.left)-1))
				b.navRight = min(b.navRight, max(0, len(b.right)-1))
				b.leftList.Refresh()
				b.rightList.Refresh()
			} else {
				b.navCol, b.navLeft, b.navRight = 0, 0, 0
				b.leftFlick.halt()
				b.rightFlick.halt()
				b.leftList.Refresh()
				b.rightList.Refresh()
				b.leftList.ScrollToTop()
				b.rightList.ScrollToTop()
			}
			b.showWhere()
		})
	}()
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}
