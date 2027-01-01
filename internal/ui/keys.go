package ui

import (
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/db"
)

// seekStep is how far the arrow keys jump within a song.
const seekStep = 10 * time.Second

// keyCatcher takes the desktop keyboard shortcuts: space plays and pauses,
// Tab switches between Playing and Search, the arrows jump 10 s. The ones
// with Ctrl are shortcuts on the canvas instead (addShortcuts).
//
// Fyne keeps Tab to itself - it moves the focus on, and a shortcut without a
// modifier is never looked up - unless the widget in focus asks for Tab. So
// this invisible widget holds the focus whenever nothing else does, asks for
// Tab and hears every key. Typing in the search field is not disturbed: the
// field has the focus then, and the keys go to it.
type keyCatcher struct {
	widget.BaseWidget
	onKey  func(fyne.KeyName)
	onRune func(rune)
	// shift is held down. Fyne hands Shift+Enter to TypedKey as a plain
	// Enter, so the catcher watches Shift itself (desktop.Keyable).
	shift bool
}

func (k *keyCatcher) KeyDown(ev *fyne.KeyEvent) {
	if ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight {
		k.shift = true
	}
}

func (k *keyCatcher) KeyUp(ev *fyne.KeyEvent) {
	if ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight {
		k.shift = false
	}
}

func newKeyCatcher(onKey func(fyne.KeyName), onRune func(rune)) *keyCatcher {
	k := &keyCatcher{onKey: onKey, onRune: onRune}
	k.ExtendBaseWidget(k)
	return k
}

func (k *keyCatcher) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(&fyne.Container{})
}
func (k *keyCatcher) MinSize() fyne.Size         { return fyne.Size{} }
func (k *keyCatcher) FocusGained()               {}
func (k *keyCatcher) FocusLost()                 {}
func (k *keyCatcher) TypedRune(r rune)           { k.onRune(r) }
func (k *keyCatcher) AcceptsTab() bool           { return true }
func (k *keyCatcher) TypedKey(ev *fyne.KeyEvent) { k.onKey(ev.Name) }

// key runs a shortcut. On the Search tab the arrows and Enter move through
// the library instead (browser.navKey).
//
// A page over the window has the keys to itself, except for the space bar:
// Enter there must not play a song in the library behind it.
func (u *UI) key(name fyne.KeyName) {
	if u.page() != nil {
		if !u.pageKey(name) && name == fyne.KeySpace {
			u.player.TogglePause()
		}
		return
	}
	if u.tabs.current == tabSearch && u.browser.navKey(name, u.keys.shift) {
		return
	}
	if name == fyne.KeySpace && u.tabs.current == tabSearch && u.browser.typing() {
		return // a space within a name being typed (typeAhead)
	}
	switch name {
	case fyne.KeySpace:
		u.player.TogglePause()
	case fyne.KeyTab:
		u.switchTab()
	case fyne.KeyRight:
		u.player.SeekBy(seekStep)
	case fyne.KeyLeft:
		u.player.SeekBy(-seekStep)
	}
}

// switchTab goes between Playing and Search; from Sources to Playing.
func (u *UI) switchTab() {
	if u.tabs.current == tabPlaying {
		u.tabs.selectTab(tabSearch)
	} else {
		u.tabs.selectTab(tabPlaying)
	}
}

// addShortcuts registers the keys with Ctrl: the next and the previous song
// on the arrows, and Ctrl+Tab for the tabs as in a browser. A key event
// carries no modifiers in Fyne, so these cannot go through key.
func (u *UI) addShortcuts() {
	c := u.win.Canvas()
	add := func(k fyne.KeyName, f func()) {
		c.AddShortcut(&desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierControl},
			func(fyne.Shortcut) { f() })
	}
	add(fyne.KeyRight, func() { u.player.Next() })
	add(fyne.KeyLeft, func() { u.player.Prev() })
	// Not while a page covers the tabs.
	addTabs := func(k fyne.KeyName, f func()) {
		add(k, func() {
			if u.page() == nil {
				f()
			}
		})
	}
	addTabs(fyne.KeyTab, u.switchTab)
	addTabs(fyne.KeyF, u.focusSearch)
	enqueueEnd := func() {
		if u.tabs.current == tabSearch {
			u.browser.navEnqueue(false)
		}
	}
	addTabs(fyne.KeyReturn, enqueueEnd)
	addTabs(fyne.KeyEnter, enqueueEnd)
}

// focusSearch is Ctrl+F: to the Search tab and into its field.
func (u *UI) focusSearch() {
	u.tabs.selectTab(tabSearch)
	u.win.Canvas().Focus(u.browser.search)
}

// ---- moving through the library by keyboard ---------------------------------

// navAt says whether row i of column col carries the keyboard's mark.
func (b *browser) navAt(col, i int) bool {
	if !b.nav || col != b.navCol {
		return false
	}
	if col == 1 {
		return i == b.navRight
	}
	return b.query != "" && i == b.navLeft
}

// leftIndex is the row on the left the keys are on: the chosen folder while
// browsing, the keyboard's own place in a search.
func (b *browser) leftIndex() int {
	if b.query != "" {
		return b.navLeft
	}
	for i, f := range b.left {
		if f.ID == b.selected {
			return i
		}
	}
	return 0
}

// navKey handles a key on the Search tab and says whether it did.
//
//	up, down     the row before or after
//	right        from a folder into its songs; on a folder there, into it
//	left         back to the folders; on the folders, one level up
//	enter        play the song at once, or open the folder
//	shift+enter  song or folder next on the Walze (ctrl+enter: at the end,
//	             a shortcut, see addShortcuts)
func (b *browser) navKey(name fyne.KeyName, shift bool) bool {
	switch name {
	case fyne.KeyUp, fyne.KeyDown, fyne.KeyLeft, fyne.KeyRight, fyne.KeyReturn, fyne.KeyEnter:
	default:
		return false
	}
	if !b.nav {
		// The first key only shows where the mark is.
		b.nav = true
		if name == fyne.KeyUp || name == fyne.KeyDown {
			b.refreshNav()
			return true
		}
	}
	step := 1
	switch name {
	case fyne.KeyUp:
		step = -1
		fallthrough
	case fyne.KeyDown:
		if b.navCol == 1 {
			b.navRight = clampIndex(b.navRight+step, len(b.right))
			b.rightList.ScrollTo(b.navRight)
		} else if b.query != "" {
			b.navLeft = clampIndex(b.navLeft+step, len(b.left))
			b.leftList.ScrollTo(b.navLeft)
		} else if i := clampIndex(b.leftIndex()+step, len(b.left)); i >= 0 {
			b.tapLeft(i)
			b.leftList.ScrollTo(i)
		}
	case fyne.KeyRight:
		if b.navCol == 0 {
			b.toRight()
		} else if b.navRight < len(b.right) && b.right[b.navRight].folder != nil {
			b.tapRight(b.navRight)
		}
	case fyne.KeyLeft:
		if b.navCol == 1 {
			b.navCol = 0
		} else {
			b.up()
		}
	case fyne.KeyReturn, fyne.KeyEnter:
		if shift {
			b.navEnqueue(true)
			return true
		}
		if b.navCol == 0 {
			if b.query != "" {
				b.tapLeft(b.navLeft)
			} else {
				b.toRight()
			}
		} else if b.navRight < len(b.right) {
			if e := b.right[b.navRight]; e.track != nil {
				if !b.u.offline(e.track.SourceID) {
					b.u.player.PlayNow(e.track.ID)
				}
			} else {
				b.tapRight(b.navRight)
			}
		}
	}
	b.refreshNav()
	return true
}

// toRight moves the keys into the right column, onto its first row.
func (b *browser) toRight() {
	if len(b.right) == 0 {
		return
	}
	b.navCol, b.navRight = 1, 0
	b.rightList.ScrollToTop()
}

// navEnqueue puts what the keys are on on the Walze: next, or at the end.
func (b *browser) navEnqueue(next bool) {
	if !b.nav {
		return
	}
	i := b.navRight
	if b.navCol == 0 {
		i = b.leftIndex()
	}
	if p, ok := b.payload(b.navCol, i); ok {
		b.u.enqueue(p, next)
	}
}

func (b *browser) refreshNav() {
	b.leftList.Refresh()
	b.rightList.Refresh()
}

// leaveSearch takes the keys from the search field to the results.
func (b *browser) leaveSearch() {
	b.u.keyboard.hide()
	b.u.focusKeys()
	b.nav = true
	b.navCol = 0
	if len(b.left) == 0 || b.one {
		b.toRight()
	}
	b.refreshNav()
}

// ---- jumping by typing -------------------------------------------------------

// typeAheadPause ends a name being typed: after it, a letter starts anew.
const typeAheadPause = time.Second

// typing says whether a name is being typed, so a space belongs to it and
// does not pause the music.
func (b *browser) typing() bool {
	return b.typed != "" && time.Since(b.typedAt) < typeAheadPause
}

// typeAhead jumps, in the column the keys are in, to the first row whose
// name begins with what was typed - or, failing that, contains it. Typed
// letters add up while they come quickly, as in a file manager.
func (b *browser) typeAhead(r rune) {
	if !b.typing() {
		b.typed = ""
	}
	b.typed = db.Fold(b.typed + string(r))
	b.typedAt = time.Now()

	var names []string
	if b.navCol == 0 {
		for _, f := range b.left {
			names = append(names, f.Name)
		}
	} else {
		for _, e := range b.right {
			if e.folder != nil {
				names = append(names, e.folder.Name)
			} else {
				names = append(names, e.track.DisplayTitle())
			}
		}
	}
	found := -1
	for i, n := range names {
		if strings.HasPrefix(db.Fold(n), b.typed) {
			found = i
			break
		}
	}
	if found < 0 {
		for i, n := range names {
			if strings.Contains(db.Fold(n), b.typed) {
				found = i
				break
			}
		}
	}
	if found < 0 {
		return
	}
	b.nav = true
	switch {
	case b.navCol == 1:
		b.navRight = found
		b.rightList.ScrollTo(found)
	case b.query != "":
		b.navLeft = found
		b.leftList.ScrollTo(found)
	default:
		b.tapLeft(found)
		b.leftList.ScrollTo(found)
	}
	b.refreshNav()
}

func clampIndex(i, n int) int {
	return max(0, min(i, n-1))
}

// catchKeys gives the focus back to the key catcher once nothing holds it -
// after the search field is left, or a tap somewhere took it away.
//
// Not on a phone: Fyne's mobile driver brings up the system keyboard for
// whatever widget is in focus, so the catcher would keep it on the screen for
// good. A phone has no keys to catch anyway.
func (u *UI) catchKeys() {
	if fyne.CurrentDevice().IsMobile() {
		return
	}
	if c := u.win.Canvas(); c.Focused() == nil {
		c.Focus(u.keys)
	}
}

// focusKeys hands the keys to the catcher, or on a phone just lets go of
// them (see catchKeys).
func (u *UI) focusKeys() {
	if fyne.CurrentDevice().IsMobile() {
		u.win.Canvas().Unfocus()
		return
	}
	u.win.Canvas().Focus(u.keys)
}
