package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// touchEntry is a text field that says when it is touched, so the on-screen
// keyboard can come up on the panel, which has no other.
type touchEntry struct {
	widget.Entry
	onTouch func(*touchEntry)
	// onKey sees a key first and says whether it took it: how the search
	// field hands the arrows and Enter on to the results.
	onKey func(fyne.KeyName) bool
}

func (e *touchEntry) TypedKey(ev *fyne.KeyEvent) {
	if e.onKey != nil && e.onKey(ev.Name) {
		return
	}
	e.Entry.TypedKey(ev)
}

// fill puts text into the field with the cursor behind it, ready to go on
// typing. SetText leaves the cursor where it was, which is in front.
func (e *touchEntry) fill(s string) {
	e.SetText(s)
	e.CursorRow, e.CursorColumn = 0, len([]rune(s))
	e.Refresh()
}

func newTouchEntry(placeholder string, password bool, onTouch func(*touchEntry)) *touchEntry {
	e := &touchEntry{onTouch: onTouch}
	e.Password = password
	e.PlaceHolder = placeholder
	e.ExtendBaseWidget(e)
	return e
}

func (e *touchEntry) Tapped(ev *fyne.PointEvent) {
	e.Entry.Tapped(ev)
	if e.onTouch != nil {
		e.onTouch(e)
	}
}

func (e *touchEntry) FocusGained() {
	e.Entry.FocusGained()
	if e.onTouch != nil {
		e.onTouch(e)
	}
}

// keyboard is a German on-screen keyboard. It types into whichever field it
// is pointed at. Shift holds for one letter, as on a phone; the 123 key
// switches to digits and symbols, which share-passwords need.
//
// Only the panel has it (-fullscreen): a desktop has real keys, and a phone
// brings up its own keyboard for the field in focus. Everywhere else show
// does nothing. So bring it up with show only, never with root.Show: the
// forms did that once, and a phone had two keyboards on the screen.
type keyboard struct {
	on     bool
	root   *fyne.Container
	target *touchEntry
	onDone func()
	// onVisible is told when the keyboard comes up or goes away, so the
	// screen above it can make room.
	onVisible func(bool)
	shift     bool
	symbols   bool
	chars     []*charKey
	shiftK    *button
	modeK     *button
}

type charKey struct {
	b             *button
	lower, symbol string
}

var (
	kbLetters = [3]string{"qwertzuiopü", "asdfghjklöä", "yxcvbnm"}
	// "=" rather than ";": a stream URL can need it (?type=mp3).
	kbSymbols = [3]string{"1234567890ß", "@-_/\\:=()&'", ".,?!\"#+"}
)

func (u *UI) newKeyboard(onDone func()) *keyboard {
	k := &keyboard{on: u.panel, onDone: onDone}
	var rows []fyne.CanvasObject
	for r := 0; r < 3; r++ {
		letters, symbols := []rune(kbLetters[r]), []rune(kbSymbols[r])
		var keys []fyne.CanvasObject
		var weights []float32
		if r == 2 {
			k.shiftK = newButton("", theme.MoveUpIcon(), k.toggleShift)
			keys, weights = append(keys, k.shiftK), append(weights, 1.5)
		}
		for i := range letters {
			ck := &charKey{lower: string(letters[i]), symbol: string(symbols[i])}
			ck.b = newButton(ck.lower, nil, func() { k.typeKey(ck) })
			k.chars = append(k.chars, ck)
			keys, weights = append(keys, ck.b), append(weights, 1)
		}
		if r == 2 {
			keys = append(keys, newButton("", theme.NavigateBackIcon(), k.backspace))
			weights = append(weights, 1.5)
		}
		rows = append(rows, container.New(&weightRow{weights: weights}, keys...))
	}
	k.modeK = newButton("123", nil, k.toggleSymbols)
	space := newButton("", nil, func() { k.typeRune(' ') })
	done := newButton("Done", nil, k.done)
	done.setAccent(true)
	rows = append(rows, container.New(&weightRow{weights: []float32{1.5, 1, 5, 1, 2}},
		k.modeK, newButton(",", nil, func() { k.typeRune(',') }), space,
		newButton(".", nil, func() { k.typeRune('.') }), done))

	for _, row := range rows {
		for _, o := range row.(*fyne.Container).Objects {
			o.(*button).minHeight = keyHeight
		}
	}
	k.root = container.NewPadded(container.NewGridWithRows(4, rows...))
	k.root.Hide()
	return k
}

// keyHeight is flatter than the other buttons: the keyboard shares the
// screen with the results it finds, and 44 px is still a safe target for a
// thumb.
const keyHeight = 44 * zoom

// show points the keyboard at a field and brings it up.
func (k *keyboard) show(target *touchEntry) {
	if !k.on || fyne.CurrentDevice().IsMobile() {
		return
	}
	k.target = target
	if !k.root.Visible() {
		k.root.Show()
		if k.onVisible != nil {
			k.onVisible(true)
		}
	}
}

func (k *keyboard) hide() {
	if k.root.Visible() {
		k.root.Hide()
		if k.onVisible != nil {
			k.onVisible(false)
		}
	}
}

func (k *keyboard) typeKey(ck *charKey) {
	s := ck.lower
	if k.symbols {
		s = ck.symbol
	} else if k.shift {
		s = strings.ToUpper(s)
	}
	for _, r := range s {
		k.typeRune(r)
	}
	if k.shift && !k.symbols {
		k.toggleShift()
	}
}

func (k *keyboard) typeRune(r rune) {
	if k.target != nil {
		k.target.TypedRune(r)
	}
}

func (k *keyboard) backspace() {
	if k.target != nil {
		k.target.TypedKey(&fyne.KeyEvent{Name: fyne.KeyBackspace})
	}
}

func (k *keyboard) done() {
	k.hide()
	if k.onDone != nil {
		k.onDone()
	}
}

func (k *keyboard) toggleShift() {
	k.shift = !k.shift
	k.shiftK.setAccent(k.shift)
	k.relabel()
}

func (k *keyboard) toggleSymbols() {
	k.symbols = !k.symbols
	if k.symbols {
		k.modeK.setText("abc")
	} else {
		k.modeK.setText("123")
	}
	k.relabel()
}

func (k *keyboard) relabel() {
	for _, ck := range k.chars {
		switch {
		case k.symbols:
			ck.b.setText(ck.symbol)
		case k.shift:
			ck.b.setText(strings.ToUpper(ck.lower))
		default:
			ck.b.setText(ck.lower)
		}
	}
}

// weightRow lays keys out side by side, each as wide as its weight says.
type weightRow struct{ weights []float32 }

func (l *weightRow) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	gap := theme.Size(theme.SizeNamePadding)
	var total float32
	for _, w := range l.weights {
		total += w
	}
	unit := (size.Width - gap*float32(len(objs)-1)) / total
	x := float32(0)
	for i, o := range objs {
		w := unit * l.weights[i]
		o.Resize(fyne.NewSize(w, size.Height))
		o.Move(fyne.NewPos(x, 0))
		x += w + gap
	}
}

func (l *weightRow) MinSize(objs []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(float32(len(objs))*30*zoom, keyHeight)
}
