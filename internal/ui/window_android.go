package ui

// openWindow: a phone's app fills the screen.
func (u *UI) openWindow(bool) { u.win.Show() }

func (f *frame) now() (place, bool) { return place{}, false }
