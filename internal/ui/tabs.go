package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// tabBar is the row of tabs at the top, with the volume beside them.
//
// Fyne's AppTabs keeps its tab row to itself - nothing else can go in it -
// and the volume belongs up there, always in reach whatever tab is open. So
// the tabs are drawn here: a row of labels, the chosen one underlined, and a
// stack of pages of which one is visible.
//
// A phone held upright has no room for the volume beside three tabs and the
// player selector: squeezed into what was left, the slider could not be
// used. There it gets a row of its own under the tabs (tabLayout).
type tabBar struct {
	bg         *canvas.Rectangle
	line       *canvas.Rectangle
	row        *fyne.Container
	selector   fyne.CanvasObject // nil without a network
	volume     fyne.CanvasObject
	body       *fyne.Container
	buttons    []*tabButton
	pages      []fyne.CanvasObject
	current    int
	onSelected func(int)
	root       fyne.CanvasObject
}

// Tab indexes, in the order the concept lists them.
const (
	tabPlaying = iota
	tabSearch
	tabSources
)

const tabBarHeight = 52 * zoom

func newTabBar(labels []string, pages []fyne.CanvasObject, selector, volume fyne.CanvasObject) *tabBar {
	t := &tabBar{pages: pages, selector: selector, volume: volume}
	var row []fyne.CanvasObject
	for i, l := range labels {
		b := newTabButton(l, func() { t.selectTab(i) })
		t.buttons = append(t.buttons, b)
		row = append(row, b)
	}
	t.row = container.NewHBox(row...)
	t.line = canvas.NewRectangle(colSeparator)
	t.bg = canvas.NewRectangle(colBackground)
	t.body = container.NewStack(pages...)
	objs := []fyne.CanvasObject{t.bg, t.line, t.row, volume, t.body}
	if selector != nil {
		objs = append(objs, selector)
	}
	t.root = container.New(tabLayout{t}, objs...)
	t.show(0)
	return t
}

// tabLayout lays out the whole window: the tab row with the selector and
// the volume beside it, the page below. Upright (taller than wide) the
// volume goes under the tabs, across the whole width.
type tabLayout struct{ t *tabBar }

func (l tabLayout) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	t, h := l.t, float32(tabBarHeight)
	upright := size.Height > size.Width

	tw := t.row.MinSize().Width
	t.row.Move(fyne.NewPos(0, 0))
	t.row.Resize(fyne.NewSize(tw, h))
	x := tw
	if t.selector != nil {
		// Upright the selector has the rest of the row; it is a button of
		// its own width, centred there.
		sw := t.selector.MinSize().Width
		if upright {
			sw = fyne.Max(0, size.Width-tw)
		}
		t.selector.Move(fyne.NewPos(x, 0))
		t.selector.Resize(fyne.NewSize(sw, h))
		x += sw
	}
	top := h
	if upright {
		t.volume.Move(fyne.NewPos(0, h))
		t.volume.Resize(fyne.NewSize(size.Width, h))
		top = 2 * h
	} else {
		t.volume.Move(fyne.NewPos(x, 0))
		t.volume.Resize(fyne.NewSize(fyne.Max(0, size.Width-x), h))
	}
	t.bg.Move(fyne.NewPos(0, 0))
	t.bg.Resize(fyne.NewSize(size.Width, top))
	t.line.Move(fyne.NewPos(0, top))
	t.line.Resize(fyne.NewSize(size.Width, 1))
	t.body.Move(fyne.NewPos(0, top+1))
	t.body.Resize(fyne.NewSize(size.Width, fyne.Max(0, size.Height-top-1)))
}

func (l tabLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	t := l.t
	w := t.row.MinSize().Width
	if t.selector != nil {
		w += t.selector.MinSize().Width
	}
	return fyne.NewSize(w, tabBarHeight+1+t.body.MinSize().Height)
}

// tint colours the tab row while another player is steered.
func (t *tabBar) tint(c color.Color) {
	if t.bg.FillColor != c {
		t.bg.FillColor = c
		t.bg.Refresh()
	}
}

func (t *tabBar) selectTab(i int) {
	if i == t.current {
		return
	}
	t.show(i)
	if t.onSelected != nil {
		t.onSelected(i)
	}
}

func (t *tabBar) show(i int) {
	t.current = i
	for j, p := range t.pages {
		if j == i {
			p.Show()
		} else {
			p.Hide()
		}
		t.buttons[j].setSelected(j == i)
	}
}

// tabButton is one tab: its name, underlined in the accent colour when it is
// the one on screen.
type tabButton struct {
	widget.BaseWidget
	label *canvas.Text
	line  *canvas.Rectangle
	onTap func()
}

func newTabButton(text string, onTap func()) *tabButton {
	b := &tabButton{label: canvas.NewText(text, colText), line: canvas.NewRectangle(colAccent), onTap: onTap}
	b.label.TextSize = textMain
	b.label.TextStyle.Bold = true
	b.ExtendBaseWidget(b)
	return b
}

func (b *tabButton) setSelected(on bool) {
	c := colText
	if on {
		c = colAccent
		b.line.Show()
	} else {
		b.line.Hide()
	}
	b.label.Color = c
	b.label.Refresh()
	b.line.Refresh()
}

func (b *tabButton) Tapped(*fyne.PointEvent) { b.onTap() }

func (b *tabButton) CreateRenderer() fyne.WidgetRenderer { return &tabButtonRenderer{b} }

type tabButtonRenderer struct{ b *tabButton }

// tabPad is the room on either side of a tab's name. Generous, because the
// tab is as wide as what can be tapped.
const tabPad = 16 * zoom

func (r *tabButtonRenderer) Layout(size fyne.Size) {
	ts := r.b.label.MinSize()
	r.b.label.Move(fyne.NewPos(tabPad, (size.Height-ts.Height)/2))
	r.b.label.Resize(ts)
	r.b.line.Resize(fyne.NewSize(size.Width, 3*zoom))
	r.b.line.Move(fyne.NewPos(0, size.Height-3))
}

func (r *tabButtonRenderer) MinSize() fyne.Size {
	return fyne.NewSize(r.b.label.MinSize().Width+2*tabPad, tabBarHeight)
}

func (r *tabButtonRenderer) Refresh() { r.Layout(r.b.Size()) }
func (r *tabButtonRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.b.label, r.b.line}
}
func (r *tabButtonRenderer) Destroy() {}

// volumeControl is the volume slider in the tab row: a speaker at the left,
// the slider to the right edge. It acts while the finger moves, like the
// brightness slider on GaGa's panel.
func (u *UI) volumeControl() fyne.CanvasObject {
	icon := newIconBox(theme.VolumeUpIcon(), 28)
	showIcon := func(v float64) {
		if v == 0 {
			icon.setResource(theme.VolumeMuteIcon())
		} else {
			icon.setResource(theme.VolumeUpIcon())
		}
	}
	b := newBar(true, tabBarHeight/zoom, func(v float64) {
		u.player.SetVolume(v)
		showIcon(v)
	})
	b.plain(colText)
	b.set(u.player.Volume(), true)
	showIcon(u.player.Volume())
	// The player steered may change its volume itself (another player's
	// slider, its mouse wheel). A slider being dragged keeps its place.
	u.showVolume = func() {
		v := u.player.Volume()
		b.set(v, true)
		showIcon(v)
	}
	// The mouse wheel (mouse.go) sets the volume from outside; the slider and
	// the speaker follow.
	u.setVolume = func(v float64) {
		u.player.SetVolume(v)
		showIcon(v)
		b.set(v, true)
	}
	return container.New(inset{left: 32, right: 12}, container.NewBorder(nil, nil, icon, nil, b))
}

// inset keeps a margin left and right of its one child.
type inset struct{ left, right float32 }

func (l inset) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Move(fyne.NewPos(l.left, 0))
		o.Resize(fyne.NewSize(size.Width-l.left-l.right, size.Height))
	}
}

func (l inset) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var s fyne.Size
	for _, o := range objs {
		s = s.Max(o.MinSize())
	}
	return s.AddWidthHeight(l.left+l.right, 0)
}
