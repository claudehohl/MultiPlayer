package ui

import (
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/player"
	"multiplayer/internal/queue"
)

// walzePanel is the Abspielwalze on the right of the Search tab: played songs
// greyed out above, the current one highlighted in the middle, what is to
// come below.
//
// Songs arrive by being dragged over from the library. While one is carried
// over it, the Walze splits in two: let go on the upper half and the song
// plays next, on the lower half and it goes to the end. The grip at the left
// of each row moves it; a row swiped to the right is taken off the Walze.
//
// Once songs have been played, the list begins with a row that clears them.
// It sits above everything and is scrolled out of view whenever the list is
// long enough, so it takes no room and is hard to hit by accident - it is
// there for whoever scrolls all the way up looking for it.
type walzePanel struct {
	u    *UI
	view player.View
	// head is 1 while the clearing row leads the list, else 0. List ids are
	// Walze indexes shifted by it.
	head   int
	played int

	list *widget.List
	fl   *flick
	area *fyne.Container // the list with its overlays: what a drop lands on

	hint             *fyne.Container
	topHalf, botHalf *canvas.Rectangle
	line             *canvas.Rectangle
	marks            *fyne.Container
	empty            *canvas.Text
	repeat           *button

	// handled is when the Walze was last worked on by hand other than by its
	// flick, which keeps its own time. seen is where the list stood when last
	// looked at (noticeScroll).
	handled time.Time
	seen    float32

	lastPlaying int
	reorder     struct {
		active bool
		from   int
		slot   int
	}
}

func (u *UI) buildWalze() *walzePanel {
	w := &walzePanel{u: u, lastPlaying: -2}
	w.list = widget.NewList(
		w.count,
		func() fyne.CanvasObject {
			wipe := newButton("", theme.DeleteIcon(), w.askClear)
			return container.NewStack(wipe, newWalzeRow(w))
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			objs := o.(*fyne.Container).Objects
			wipe, row := objs[0].(*button), objs[1].(*walzeRow)
			if id < w.head {
				row.Hide()
				wipe.setText("Clear " + count(w.played, "played song"))
				wipe.Show()
				return
			}
			wipe.Hide()
			row.Show()
			row.show(id - w.head)
		},
	)
	w.fl = newListFlick(w.list, w.count)

	w.topHalf = canvas.NewRectangle(colDropHint)
	w.botHalf = canvas.NewRectangle(colDropHint)
	w.hint = container.NewGridWithRows(2,
		container.NewStack(w.topHalf, container.NewCenter(hintText("Play next"))),
		container.NewStack(w.botHalf, container.NewCenter(hintText("Add to end"))),
	)
	w.hint.Hide()

	w.line = canvas.NewRectangle(colAccent)
	w.line.Hide()
	w.marks = container.NewWithoutLayout(w.line)

	w.empty = canvas.NewText("Drag songs or folders here", colDim)
	w.empty.TextSize = textSmall
	w.empty.Alignment = fyne.TextAlignCenter

	w.area = container.NewStack(container.NewCenter(w.empty), w.fl, w.marks, w.hint)

	w.repeat = newButton("", theme.MediaStopIcon(), func() { u.player.SetRepeat(!w.view.Repeat) })
	u.drag.targets = append(u.drag.targets, w)
	return w
}

// count is the number of list rows: the songs and the clearing row.
func (w *walzePanel) count() int { return w.head + len(w.view.Rows) }

// askClear is the clearing row's tap. It asks first: clearing cannot be
// undone, and with Repeat on it also shortens what repeats.
func (w *walzePanel) askClear() {
	if w.fl.scrolling() {
		w.fl.tapped()
		return
	}
	n := w.played
	w.u.confirm("Take the "+count(n, "played song")+" off the Walze?", "Clear", w.u.player.ClearPlayed)
}

func hintText(s string) *canvas.Text {
	t := canvas.NewText(s, colText)
	t.TextSize = 24 * zoom
	t.TextStyle.Bold = true
	return t
}

func (w *walzePanel) root() fyne.CanvasObject {
	return container.NewBorder(nil, w.repeat, nil, nil, w.area)
}

// update takes a new view of the Walze from the player.
func (w *walzePanel) update() {
	w.noticeScroll()
	w.view = w.u.player.View()
	w.played = 0
	for _, r := range w.view.Rows {
		if r.Kind == queue.Played {
			w.played++
		}
	}
	w.head = 0
	if w.played > 0 {
		w.head = 1
	}
	w.list.Refresh()
	w.seen = w.list.GetScrollOffset() // a shorter list may have moved by itself
	if len(w.view.Rows) == 0 {
		w.empty.Show()
	} else {
		w.empty.Hide()
	}
	if w.view.Repeat {
		w.repeat.setText("Repeat")
		w.repeat.setIcon(theme.MediaReplayIcon())
	} else {
		w.repeat.setText("Stop at the end")
		w.repeat.setIcon(theme.MediaStopIcon())
	}
	if w.view.Playing != w.lastPlaying {
		w.lastPlaying = w.view.Playing
		w.center(false)
	}
}

// centerAfter is how long the Walze is left alone after a hand let go of it,
// before the song playing is brought back to the middle.
const centerAfter = 10 * time.Second

// touch notes that a hand is at work on the Walze. Not in flick.touched: a tap
// shortly after that one counts as the end of a scroll and is swallowed.
func (w *walzePanel) touch() { w.handled = time.Now() }

// noticeScroll counts it as a touch when the list is not where it was left.
//
// Not every scroll goes through the flick. On a phone a finger that starts in
// the gap between two rows, or on the clearing row, drags the scroller inside
// Fyne's list, and so do the mouse wheel and the scroll bar on a desktop. The
// list does not tell of it, and the song playing jumped back to the middle
// within two seconds, under the finger.
func (w *walzePanel) noticeScroll() {
	at := w.list.GetScrollOffset()
	if math.Abs(float64(at-w.seen)) > 1 {
		w.touch()
	}
	w.seen = at
}

// busy says whether a hand is on the Walze, or was until a moment ago.
func (w *walzePanel) busy() bool {
	return w.fl.held || w.fl.idleFor() < centerAfter || time.Since(w.handled) < centerAfter
}

// center scrolls the song playing into the middle - unless somebody has just
// scrolled or sorted, and is looking at something else. Played songs above the
// current one only go out of view once there are enough of them; the clearing
// row goes first, whenever the list is long enough to lose it.
func (w *walzePanel) center(force bool) {
	w.noticeScroll()
	i := w.view.Playing
	if i < 0 || w.reorder.active || (!force && w.busy()) {
		return
	}
	h := w.list.Size().Height
	if h <= 0 {
		return
	}
	limit := listLimit(w.list, w.count())
	target := float32(i+w.head)*listPitch() - (h-rowHeight)/2
	target = fyne.Max(target, fyne.Min(float32(w.head)*listPitch(), limit))
	target = fyne.Max(0, fyne.Min(target, limit))
	if math.Abs(float64(target-w.list.GetScrollOffset())) > 1 {
		w.fl.halt()
		w.list.ScrollToOffset(target)
		w.seen = w.list.GetScrollOffset()
	}
}

// showEnd scrolls to the last songs - the ones just dropped on the window -
// and counts as a touch, so they stay in view for a while before the song
// playing is brought back to the middle.
func (w *walzePanel) showEnd() {
	w.update() // the new rows may not be in the list yet
	w.fl.halt()
	w.touch()
	w.list.ScrollToBottom()
}

// ---- dropping from the library ------------------------------------------------

func (w *walzePanel) over(abs fyne.Position, _ payload) bool {
	rel, ok := inside(w.area, abs)
	if !ok {
		return false
	}
	if !w.hint.Visible() {
		w.empty.Hide()
		w.hint.Show()
	}
	upper := rel.Y < w.area.Size().Height/2
	w.setHalf(w.topHalf, upper)
	w.setHalf(w.botHalf, !upper)
	return true
}

func (w *walzePanel) setHalf(r *canvas.Rectangle, on bool) {
	c := colDropHint
	if on {
		c = colDropActive
	}
	if r.FillColor != c {
		r.FillColor = c
		r.Refresh()
	}
}

func (w *walzePanel) leave() {
	w.hint.Hide()
	if len(w.view.Rows) == 0 {
		w.empty.Show()
	}
}

func (w *walzePanel) drop(abs fyne.Position, p payload) {
	rel, _ := inside(w.area, abs)
	w.u.enqueue(p, rel.Y < w.area.Size().Height/2)
}

// enqueue puts a song, or every song under a folder, on the Walze: right
// after the current one when next, else at the end.
func (u *UI) enqueue(p payload, next bool) {
	ids := []int64{p.track}
	if p.folder != 0 {
		tracks, err := u.db.TracksUnder(p.folder)
		if err != nil {
			u.log.Warn("cannot read folder", "error", err)
			return
		}
		ids = ids[:0]
		for _, t := range tracks {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if next {
		u.player.InsertNext(ids)
	} else {
		u.player.Append(ids)
	}
}

// ---- moving rows by their grip ---------------------------------------------------

func (w *walzePanel) reorderMove(from int, abs fyne.Position) {
	if from >= len(w.view.Rows) {
		return
	}
	w.touch()
	r := &w.reorder
	if !r.active {
		r.active, r.from = true, from
		w.u.drag.showGhost(w.view.Rows[from].Track.DisplayTitle(), abs)
	}
	w.u.drag.moveGhost(abs)

	listAt := fyne.CurrentApp().Driver().AbsolutePositionForObject(w.list)
	y := abs.Y - listAt.Y
	h := w.list.Size().Height

	// Near the top or bottom edge the list scrolls along.
	const edge = 48 * zoom
	if y < edge {
		w.fl.by(-10)
	} else if y > h-edge {
		w.fl.by(10)
	}

	off := w.list.GetScrollOffset()
	slot := int(math.Round(float64((y+off)/listPitch()))) - w.head
	slot = max(0, min(slot, len(w.view.Rows)))
	r.slot = slot
	ly := float32(slot+w.head)*listPitch() - off - 2
	w.line.Resize(fyne.NewSize(w.list.Size().Width, 4))
	w.line.Move(fyne.NewPos(0, fyne.Max(0, fyne.Min(ly, h-4))))
	w.line.Show()
	w.marks.Refresh()
}

func (w *walzePanel) reorderEnd() {
	r := &w.reorder
	if !r.active {
		return
	}
	r.active = false
	w.touch() // before Move: the song playing may get another place by it
	w.u.drag.hideGhost()
	w.line.Hide()
	w.marks.Refresh()
	to := r.slot
	if to > r.from {
		to--
	}
	if to != r.from {
		w.u.player.Move(r.from, to)
	}
}

// ---- rows ------------------------------------------------------------------

// walzeRow is one song on the Walze. A double tap plays it; the grip moves
// it. Swiped to the right it is taken off the Walze; dragged up or down
// anywhere but the grip, it scrolls the list - the drag is handed on to the
// list's flick.
type walzeRow struct {
	widget.BaseWidget
	w    *walzePanel
	idx  int
	look *rowLook
	grip *grip

	// under is what a swipe uncovers: red, with a bin at the left.
	under *canvas.Rectangle
	bin   *iconBox
	g     gesture
	went  bool
}

// swipeRemove is how far a row has to be swiped, as a share of its width,
// for letting go to remove it. Less, and it slides back.
const swipeRemove = 0.35

func newWalzeRow(w *walzePanel) *walzeRow {
	r := &walzeRow{w: w}
	r.grip = newGrip(r)
	r.look = newRowLook(r.grip, 44)
	r.under = canvas.NewRectangle(colDanger)
	r.under.CornerRadius = 6
	r.bin = newIconBox(theme.DeleteIcon(), 26)
	r.ExtendBaseWidget(r)
	return r
}

func (r *walzeRow) CreateRenderer() fyne.WidgetRenderer { return &walzeRowRenderer{r} }

type walzeRowRenderer struct{ r *walzeRow }

func (x *walzeRowRenderer) Layout(s fyne.Size) {
	r := x.r
	r.under.Resize(s)
	r.bin.Resize(fyne.NewSize(44*zoom, s.Height))
	visible := r.look.shift > 0
	r.under.Hidden, r.bin.Hidden = !visible, !visible
	r.look.layout(s)
}

func (x *walzeRowRenderer) MinSize() fyne.Size { return fyne.NewSize(80*zoom, rowHeight) }
func (x *walzeRowRenderer) Refresh() {
	x.Layout(x.r.look.size)
	for _, o := range x.Objects() {
		o.Refresh()
	}
}

func (x *walzeRowRenderer) Destroy() {}

// Objects puts what a swipe uncovers under the row, not over it.
func (x *walzeRowRenderer) Objects() []fyne.CanvasObject {
	return append([]fyne.CanvasObject{x.r.under, x.r.bin}, x.r.look.objects()...)
}

// slide moves the row to the right by dx, the finger's way.
func (r *walzeRow) slide(dx float32) {
	if r.look.shift == dx {
		return
	}
	r.look.shift = dx
	r.Refresh()
}

func (r *walzeRow) Dragged(ev *fyne.DragEvent) {
	switch r.g.feed(ev) {
	case scrolling:
		if !r.went {
			r.went = true
			r.w.fl.Dragged(r.g.pending(ev))
			return
		}
		r.w.fl.Dragged(ev)
	case dragging:
		r.w.touch()
		d := ev.Dragged.DX
		if !r.went {
			r.went = true
			d = r.g.acc.DX // the pixels it took to tell a swipe from a scroll
		}
		r.slide(max(0, r.look.shift+d))
	}
}

func (r *walzeRow) DragEnd() {
	switch r.g.mode {
	case scrolling:
		r.w.fl.DragEnd()
	case dragging:
		r.w.touch()
		// The song playing cannot be removed; that row slides back.
		if r.look.shift > r.Size().Width*swipeRemove {
			r.w.u.player.Remove(r.idx)
		}
		r.slide(0)
	}
	r.g.reset()
	r.went = false
}

// MouseDown and TouchDown pass a press on to the list, which stops coasting.
func (r *walzeRow) MouseDown(*desktop.MouseEvent)  { r.w.fl.catch() }
func (r *walzeRow) MouseUp(*desktop.MouseEvent)    {}
func (r *walzeRow) TouchDown(*mobile.TouchEvent)   { r.w.fl.catch() }
func (r *walzeRow) TouchUp(*mobile.TouchEvent)     {}
func (r *walzeRow) TouchCancel(*mobile.TouchEvent) {}

func (r *walzeRow) show(i int) {
	if r.idx != i {
		r.slide(0) // a recycled row shows another song, not a swipe half done
	}
	r.idx = i
	if i >= len(r.w.view.Rows) {
		return
	}
	row := r.w.view.Rows[i]
	title, sub := row.Track.DisplayTitle(), trackDetail(row.Track)
	fg, subFg, bg, bold := colText, colDim, colSurface, false
	switch row.Kind {
	case queue.Played:
		fg, bg = colDim, colBackground
	case queue.Current, queue.Spont:
		fg, subFg, bg, bold = colOnAccent, colOnAccent, colAccent, true
	case queue.Interrupted:
		fg, subFg, bg = colText, colText, colAccentDim
		sub = "Continues after the song above"
	}
	r.look.set(title, sub, fg, subFg, bg, bold)
}

func (r *walzeRow) DoubleTapped(*fyne.PointEvent) {
	if r.w.fl.scrolling() {
		r.w.fl.tapped()
		return
	}
	r.w.u.player.JumpTo(r.idx)
}

// grip is the handle at the left of a Walze row.
type grip struct {
	widget.BaseWidget
	row  *walzeRow
	icon *iconBox
}

func newGrip(r *walzeRow) *grip {
	g := &grip{row: r, icon: newIconBox(theme.MenuIcon(), 26)}
	g.ExtendBaseWidget(g)
	return g
}

func (g *grip) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(g.icon) }

func (g *grip) Dragged(ev *fyne.DragEvent) { g.row.w.reorderMove(g.row.idx, dragAt(g, ev)) }
func (g *grip) DragEnd()                   { g.row.w.reorderEnd() }
