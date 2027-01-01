package ui

import (
	"image/color"
	"slices"
	"strconv"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/text/unicode/norm"

	"multiplayer/internal/db"
)

// button is a large flat target with an icon, a label or both.
//
// widget.Button takes its background from the theme and its size from its
// text; a button here needs a colour of our choosing and has to be as big as
// the space it is given, the way GaGa's tiles are.
type button struct {
	widget.BaseWidget

	bg    *canvas.Rectangle
	icon  *canvas.Image
	label *canvas.Text
	fill  color.Color
	onTap func()
	// iconSize is the icon's edge length; 0 sizes it to the label.
	iconSize float32
	// minHeight overrides the usual finger-high minimum, for the keyboard,
	// whose keys have to share the screen with what is being searched.
	minHeight float32
	// minWidth widens a button with an icon alone, for a thumb.
	minWidth float32
	disabled bool
}

func newButton(text string, icon fyne.Resource, onTap func()) *button {
	b := &button{}
	b.init(text, icon, onTap)
	b.ExtendBaseWidget(b)
	return b
}

// init sets a button up; the widget that embeds it extends BaseWidget
// itself (spinButton).
func (b *button) init(text string, icon fyne.Resource, onTap func()) {
	b.bg = canvas.NewRectangle(colRaised)
	b.label = canvas.NewText(text, colText)
	b.fill = colRaised
	b.onTap = onTap
	b.bg.CornerRadius = 8
	b.label.TextSize = textMain
	b.label.Alignment = fyne.TextAlignCenter
	if icon != nil {
		b.icon = canvas.NewImageFromResource(icon)
		b.icon.FillMode = canvas.ImageFillContain
	}
}

// big makes the icon large, for the transport buttons.
func (b *button) big(size float32) *button {
	b.iconSize = size * zoom
	return b
}

func (b *button) setText(s string) {
	if b.label.Text != s {
		b.label.Text = s
		b.Refresh()
	}
}

func (b *button) setIcon(r fyne.Resource) {
	if b.icon != nil && b.icon.Resource != r {
		b.icon.Resource = r
		b.icon.Refresh()
	}
}

// setAccent colours the button as the main action, or as what is on.
func (b *button) setAccent(on bool) {
	b.fill, b.label.Color = colRaised, colText
	if on {
		b.fill, b.label.Color = colAccent, colOnAccent
	}
	b.bg.FillColor = b.fill
	b.Refresh()
}

func (b *button) setDanger() {
	b.fill = colDanger
	b.bg.FillColor = b.fill
	b.Refresh()
}

func (b *button) setDisabled(off bool) {
	b.disabled = off
	b.label.Color = colText
	if off {
		b.label.Color = colDim
	} else if b.fill == colAccent {
		b.label.Color = colOnAccent
	}
	b.Refresh()
}

// Tapped flashes the button, so a finger that covers it still gets to see
// that the tap arrived.
func (b *button) Tapped(*fyne.PointEvent) {
	if onlyCaught() || b.disabled {
		return
	}
	b.bg.FillColor = colText
	b.bg.Refresh()
	go func() {
		time.Sleep(90 * time.Millisecond)
		do(func() {
			b.bg.FillColor = b.fill
			b.bg.Refresh()
		})
	}()
	if b.onTap != nil {
		b.onTap()
	}
}

func (b *button) CreateRenderer() fyne.WidgetRenderer {
	return &buttonRenderer{b: b}
}

type buttonRenderer struct{ b *button }

func (r *buttonRenderer) objects() []fyne.CanvasObject {
	objs := []fyne.CanvasObject{r.b.bg}
	if r.b.icon != nil {
		objs = append(objs, r.b.icon)
	}
	if r.b.label.Text != "" {
		objs = append(objs, r.b.label)
	}
	return objs
}

func (r *buttonRenderer) Objects() []fyne.CanvasObject { return r.objects() }
func (r *buttonRenderer) Destroy()                     {}

func (r *buttonRenderer) iconEdge() float32 {
	if r.b.iconSize > 0 {
		return r.b.iconSize
	}
	return 30 * zoom
}

func (r *buttonRenderer) MinSize() fyne.Size {
	pad := theme.Size(theme.SizeNameInnerPadding)
	w, h := float32(0), float32(0)
	if r.b.label.Text != "" {
		ts := fyne.MeasureText(r.b.label.Text, r.b.label.TextSize, r.b.label.TextStyle)
		w, h = ts.Width, ts.Height
	}
	if r.b.icon != nil {
		e := r.iconEdge()
		if w > 0 {
			w += pad / 2
		}
		w += e
		h = fyne.Max(h, e)
	}
	minH := r.b.minHeight
	if minH == 0 {
		minH = fyne.Max(52*zoom, h+2*pad)
	}
	return fyne.NewSize(fyne.Max(r.b.minWidth, w+2*pad), minH)
}

func (r *buttonRenderer) Layout(size fyne.Size) {
	r.b.bg.Resize(size)
	pad := theme.Size(theme.SizeNameInnerPadding)
	var tw float32
	if r.b.label.Text != "" {
		tw = fyne.MeasureText(r.b.label.Text, r.b.label.TextSize, r.b.label.TextStyle).Width
	}
	var iw float32
	if r.b.icon != nil {
		iw = r.iconEdge()
	}
	gap := float32(0)
	if tw > 0 && iw > 0 {
		gap = pad / 2
	}
	x := (size.Width - tw - iw - gap) / 2
	if r.b.icon != nil {
		r.b.icon.Resize(fyne.NewSquareSize(iw))
		r.b.icon.Move(fyne.NewPos(x, (size.Height-iw)/2))
		x += iw + gap
	}
	if tw > 0 {
		th := r.b.label.MinSize().Height
		r.b.label.Resize(fyne.NewSize(fyne.Min(tw, size.Width-x), th))
		r.b.label.Move(fyne.NewPos(x, (size.Height-th)/2))
	}
}

func (r *buttonRenderer) Refresh() {
	r.b.bg.FillColor = r.b.fill
	r.b.bg.Refresh()
	r.b.label.Refresh()
	if r.b.icon != nil {
		r.b.icon.Refresh()
	}
	r.Layout(r.b.Size())
}

// fit shortens text with an ellipsis until it fits a width.
func fit(s string, size float32, style fyne.TextStyle, width float32) string {
	if width <= 0 {
		return ""
	}
	if fyne.MeasureText(s, size, style).Width <= width {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fyne.MeasureText(string(r[:mid])+"…", size, style).Width <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(r[:lo]) + "…"
}

// fitLeft shortens from the front instead: for paths, whose end is the part
// that says where one is.
func fitLeft(s string, size float32, style fyne.TextStyle, width float32) string {
	if width <= 0 {
		return ""
	}
	if fyne.MeasureText(s, size, style).Width <= width {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fyne.MeasureText("…"+string(r[len(r)-mid:]), size, style).Width <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return "…" + string(r[len(r)-lo:])
}

// rowLook is how every row in every list looks: a background, something at
// the left - an icon or the Walze's grip - and a title with a line of detail
// under it. The lists are drawn with plain canvas text, fitted by hand: on a
// Pi 3 that is noticeably cheaper than a label widget per row.
type rowLook struct {
	bg     *canvas.Rectangle
	lead   fyne.CanvasObject
	leadW  float32
	title  *canvas.Text
	sub    *canvas.Text
	titleS string
	subS   string
	size   fyne.Size
	// marks are the search words found in the title and the detail line,
	// underlaid with a block of colour. A fixed pool, hidden when unused:
	// rows are recycled while a list scrolls, and allocating would be
	// felt on the Pi.
	words []string
	marks [maxMarks]*canvas.Rectangle
	// tag is a short word in a box at the right, tagS as it was given. Only
	// rows that asked for one (addTag) have it: the others do not pay for
	// two more objects.
	tag   *canvas.Text
	tagBg *canvas.Rectangle
	tagS  string
	// shift moves the whole row to the right, as far as a finger swiping it
	// away has taken it.
	shift float32
}

// maxMarks is how many matches a row highlights; more than this in one
// title is rare, and the rest simply stay unmarked.
const maxMarks = 8

func newRowLook(lead fyne.CanvasObject, leadW float32) *rowLook {
	r := &rowLook{
		bg:    canvas.NewRectangle(color.Transparent),
		lead:  lead,
		leadW: leadW * zoom,
		title: canvas.NewText("", colText),
		sub:   canvas.NewText("", colDim),
	}
	r.bg.CornerRadius = 6
	for i := range r.marks {
		r.marks[i] = canvas.NewRectangle(colAccentDim)
		r.marks[i].CornerRadius = 3
		r.marks[i].Hide()
	}
	r.title.TextSize = textMain
	r.sub.TextSize = textSmall
	return r
}

// tagShare is how much of the room for text a tag takes at most: the title
// matters more than the whole of a long name.
const tagShare = 0.4

// addTag gives the row a tag, empty until setTag. Before the row is drawn.
func (r *rowLook) addTag() {
	r.tag = canvas.NewText("", colDim)
	r.tag.TextSize = textSmall
	r.tag.Alignment = fyne.TextAlignCenter
	r.tagBg = canvas.NewRectangle(colRaised)
	r.tagBg.CornerRadius = 4
	r.tag.Hide()
	r.tagBg.Hide()
}

// setTag changes the tag; "" for none. The search does not look for it, so
// its text is never marked as found (placeMarks).
func (r *rowLook) setTag(text string, fg color.Color) {
	if r.tagS == text && r.tag.Color == fg {
		return
	}
	r.tagS, r.tag.Color = text, fg
	r.layout(r.size)
	r.title.Refresh()
	r.sub.Refresh()
	r.tagBg.Refresh()
	r.tag.Refresh()
}

// layoutTag puts the tag at the right end of the room for text, from x on
// and w wide, and returns how much of it is left for the text.
func (r *rowLook) layoutTag(x, w float32) float32 {
	if r.tag == nil {
		return w
	}
	const pad = 6 * zoom
	r.tag.Text = ""
	if r.tagS != "" {
		r.tag.Text = fit(r.tagS, r.tag.TextSize, r.tag.TextStyle, w*tagShare-2*pad)
	}
	if r.tag.Text == "" {
		r.tag.Hide()
		r.tagBg.Hide()
		return w
	}
	text := r.tag.MinSize()
	box := fyne.NewSize(text.Width+2*pad, text.Height+4*zoom)
	at := fyne.NewPos(x+w-box.Width, (r.size.Height-box.Height)/2)
	r.tagBg.Resize(box)
	r.tagBg.Move(at)
	r.tag.Resize(box)
	r.tag.Move(at)
	r.tagBg.Show()
	r.tag.Show()
	return w - box.Width - pad
}

// set changes what the row shows. Nothing is redrawn if nothing changed,
// which is most of the time while a list scrolls.
func (r *rowLook) set(title, sub string, fg, subFg, bg color.Color, bold bool) {
	changed := r.titleS != title || r.subS != sub || r.title.Color != fg || r.sub.Color != subFg ||
		r.bg.FillColor != bg || r.title.TextStyle.Bold != bold
	if !changed {
		return
	}
	r.titleS, r.subS = title, sub
	r.title.Color, r.sub.Color, r.bg.FillColor = fg, subFg, bg
	r.title.TextStyle.Bold = bold
	r.layout(r.size)
	r.bg.Refresh()
	r.title.Refresh()
	r.sub.Refresh()
}

func (r *rowLook) objects() []fyne.CanvasObject {
	objs := []fyne.CanvasObject{r.bg}
	if r.lead != nil {
		objs = append(objs, r.lead)
	}
	for _, m := range r.marks {
		objs = append(objs, m)
	}
	if r.tag != nil {
		objs = append(objs, r.tagBg, r.tag)
	}
	return append(objs, r.title, r.sub)
}

// mark highlights the search words (db.SearchQuery) in the row; nil for none.
func (r *rowLook) mark(words []string) {
	if slices.Equal(r.words, words) {
		return
	}
	r.words = words
	r.layout(r.size)
}

// placeMarks lays the highlight blocks under every match of the search
// words in the text as it is shown - after fit may have cut it short.
func (r *rowLook) placeMarks() {
	n := 0
	for _, t := range []*canvas.Text{r.title, r.sub} {
		if len(r.words) == 0 || t.Text == "" {
			continue
		}
		// Composed like the words (db.Fold), so the letters line up.
		shown := []rune(norm.NFC.String(t.Text))
		lower := []rune(db.Fold(t.Text))
		if len(lower) != len(shown) {
			continue // a letter whose lower case is longer: no reliable positions
		}
		for _, w := range r.words {
			wr := []rune(w)
			for i := 0; i+len(wr) <= len(lower) && n < maxMarks; i++ {
				if string(lower[i:i+len(wr)]) != w {
					continue
				}
				x := fyne.MeasureText(string(shown[:i]), t.TextSize, t.TextStyle).Width
				mw := fyne.MeasureText(string(shown[i:i+len(wr)]), t.TextSize, t.TextStyle).Width
				m := r.marks[n]
				m.Move(fyne.NewPos(t.Position().X+x-1, t.Position().Y))
				m.Resize(fyne.NewSize(mw+2, t.Size().Height))
				m.Show()
				m.Refresh()
				n++
				i += len(wr) - 1
			}
		}
	}
	for ; n < maxMarks; n++ {
		r.marks[n].Hide()
	}
}

func (r *rowLook) layout(size fyne.Size) {
	r.size = size
	r.bg.Resize(size)
	r.bg.Move(fyne.NewPos(r.shift, 0))
	pad := float32(8)
	x := pad
	if r.lead != nil {
		r.lead.Resize(fyne.NewSize(r.leadW, size.Height))
		r.lead.Move(fyne.NewPos(r.shift, 0))
		x = r.leadW
	}
	w := size.Width - x - pad
	x += r.shift
	w = r.layoutTag(x, w)
	r.title.Text = fit(r.titleS, r.title.TextSize, r.title.TextStyle, w)
	r.sub.Text = fit(r.subS, r.sub.TextSize, r.sub.TextStyle, w)
	th := r.title.MinSize().Height
	sh := r.sub.MinSize().Height
	if r.subS == "" {
		r.title.Move(fyne.NewPos(x, (size.Height-th)/2))
	} else {
		top := (size.Height - th - sh) / 2
		r.title.Move(fyne.NewPos(x, top))
		r.sub.Move(fyne.NewPos(x, top+th))
	}
	r.title.Resize(fyne.NewSize(w, th))
	r.sub.Resize(fyne.NewSize(w, sh))
	r.placeMarks()
}

type rowRenderer struct {
	look  *rowLook
	extra []fyne.CanvasObject
}

func (r *rowRenderer) Layout(s fyne.Size)           { r.look.layout(s) }
func (r *rowRenderer) MinSize() fyne.Size           { return fyne.NewSize(80*zoom, rowHeight) }
func (r *rowRenderer) Refresh()                     { r.look.layout(r.look.size) }
func (r *rowRenderer) Objects() []fyne.CanvasObject { return append(r.look.objects(), r.extra...) }
func (r *rowRenderer) Destroy()                     {}

// iconBox centres an icon in the lead area of a row.
type iconBox struct {
	widget.BaseWidget
	img  *canvas.Image
	edge float32
}

func newIconBox(res fyne.Resource, edge float32) *iconBox {
	b := &iconBox{img: canvas.NewImageFromResource(res), edge: edge * zoom}
	b.img.FillMode = canvas.ImageFillContain
	b.ExtendBaseWidget(b)
	return b
}

func (b *iconBox) setResource(res fyne.Resource) {
	if b.img.Resource != res {
		b.img.Resource = res
		b.img.Refresh()
	}
}

func (b *iconBox) CreateRenderer() fyne.WidgetRenderer { return &iconBoxRenderer{b} }

type iconBoxRenderer struct{ b *iconBox }

func (r *iconBoxRenderer) Layout(s fyne.Size) {
	r.b.img.Resize(fyne.NewSquareSize(r.b.edge))
	r.b.img.Move(fyne.NewPos((s.Width-r.b.edge)/2, (s.Height-r.b.edge)/2))
}
func (r *iconBoxRenderer) MinSize() fyne.Size           { return fyne.NewSquareSize(r.b.edge) }
func (r *iconBoxRenderer) Refresh()                     { r.b.img.Refresh() }
func (r *iconBoxRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.b.img} }
func (r *iconBoxRenderer) Destroy()                     {}

// fixedRatio lays two objects side by side, the first taking a fixed share of
// the width. A split container would do the same, but its divider can be
// dragged - and on a touchscreen it would be, by accident.
//
// With upright set, that is the first one's share in a room taller than wide.
// With stack set too, they are above each other there, and it is a share of
// the height.
type fixedRatio struct {
	share, upright float32
	stack          bool
}

// searchColumns lays out the Search tab: the library beside the Walze. On a
// phone held upright each has half the width, and the library puts its own
// two columns above each other (libraryColumns): three columns side by side
// left a song's title some 13 letters there. The Walze keeps the whole height,
// because whoever sorts it needs to see what is around a song. It was below
// the library once, and showed six rows.
//
// Only on a phone: a window on a desktop has the width even when it is taller
// than wide.
func searchColumns() fixedRatio {
	if zoom < 1 {
		return fixedRatio{share: 0.6, upright: 0.5}
	}
	return fixedRatio{share: 0.6}
}

// libraryColumns lays out the library: the folders beside what is in the
// chosen one, on a phone held upright above it.
func libraryColumns() fixedRatio {
	if zoom < 1 {
		return fixedRatio{share: 0.45, upright: 0.45, stack: true}
	}
	return fixedRatio{share: 0.45}
}

func (l fixedRatio) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	gap := theme.Size(theme.SizeNamePadding)
	share := l.share
	if l.upright > 0 && size.Height > size.Width {
		share = l.upright
	}
	if l.stack && size.Height > size.Width {
		h := (size.Height - gap) * share
		objs[0].Resize(fyne.NewSize(size.Width, h))
		objs[0].Move(fyne.NewPos(0, 0))
		objs[1].Resize(fyne.NewSize(size.Width, size.Height-h-gap))
		objs[1].Move(fyne.NewPos(0, h+gap))
		return
	}
	w := (size.Width - gap) * share
	objs[0].Resize(fyne.NewSize(w, size.Height))
	objs[0].Move(fyne.NewPos(0, 0))
	objs[1].Resize(fyne.NewSize(size.Width-w-gap, size.Height))
	objs[1].Move(fyne.NewPos(w+gap, 0))
}

func (l fixedRatio) MinSize(objs []fyne.CanvasObject) fyne.Size {
	a, b := objs[0].MinSize(), objs[1].MinSize()
	return fyne.NewSize(a.Width+b.Width, fyne.Max(a.Height, b.Height))
}

// tightLines puts labels under each other like the lines of one text, in the
// middle of the height it is given.
//
// A label keeps the theme's inner padding on all sides, and a box adds its
// own between two of them: the lines stood apart by more than their height,
// and a card with three of them filled a third of the Pi's screen. The
// labels draw nothing but their text, so here their margins overlap.
type tightLines struct{}

func (tightLines) margin() float32 { return theme.Size(theme.SizeNameInnerPadding) }

func (l tightLines) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	// A label knows the height of its wrapped text only once it has its
	// width.
	for _, o := range objs {
		o.Resize(fyne.NewSize(size.Width, o.Size().Height))
	}
	y := fyne.Max(0, (size.Height-l.MinSize(objs).Height)/2) - l.margin()
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		h := o.MinSize().Height
		o.Resize(fyne.NewSize(size.Width, h))
		o.Move(fyne.NewPos(0, y))
		y += h - 2*l.margin()
	}
}

func (l tightLines) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var s fyne.Size
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		m := o.MinSize()
		s.Width = fyne.Max(s.Width, m.Width)
		s.Height += m.Height - 2*l.margin()
	}
	return s
}

// fmtDuration writes 3:07 or 1:02:03.
func fmtDuration(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s < 0 {
		s = 0
	}
	if s >= 3600 {
		return strconv.Itoa(s/3600) + ":" + pad2(s/60%60) + ":" + pad2(s%60)
	}
	return strconv.Itoa(s/60) + ":" + pad2(s%60)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
