package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// page is a page over the window (fullPopUp) and what its keys do: Enter is
// its main button, Escape is Cancel.
//
// The keys arrive on two ways. A field in focus gets them itself and hands
// them on (formEntry). With no field in focus they come to UI.key, because a
// pop-up takes the focus away from the key catcher under it.
type page struct {
	pop           *widget.PopUp
	enter, cancel func()
}

func (u *UI) addPage(pop *widget.PopUp, enter, cancel func()) {
	if cancel == nil {
		cancel = pop.Hide
	}
	// Pages are closed in many places, with Hide alone: the closed ones go
	// here.
	open := u.pages[:0]
	for _, p := range u.pages {
		if p.pop.Visible() {
			open = append(open, p)
		}
	}
	u.pages = append(open, page{pop, enter, cancel})
}

// page is the page on top, nil when none is open: the last one opened that is
// still there. Fyne's overlay stack cannot tell, its top is not the PopUp.
func (u *UI) page() *page {
	for i := len(u.pages) - 1; i >= 0; i-- {
		if u.pages[i].pop.Visible() {
			return &u.pages[i]
		}
	}
	return nil
}

// pageKey gives a key to the page on top and says whether it took it.
func (u *UI) pageKey(name fyne.KeyName) bool {
	p := u.page()
	if p == nil {
		return false
	}
	switch name {
	case fyne.KeyReturn, fyne.KeyEnter:
		if p.enter != nil {
			p.enter()
		}
		return true
	case fyne.KeyEscape:
		p.cancel()
		return true
	}
	return false
}

// formEntry is a field on a page: it brings up the page's keyboard, and
// Enter and Escape in it are the page's.
func (u *UI) formEntry(kb *keyboard, placeholder string, password bool) *touchEntry {
	e := newTouchEntry(placeholder, password, kb.show)
	e.onKey = u.pageKey
	return e
}
