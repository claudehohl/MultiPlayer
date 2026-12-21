// Package mouse controls the player with a mouse attached to the kitchen
// panel: left button plays and pauses, right button skips to the next song,
// the wheel sets the volume.
//
// The panel is worked by touch and shows no pointer, so the mouse is not a
// pointer here at all. It is read straight from the kernel's input device and
// taken away from X (EVIOCGRAB): a click then cannot press whatever lies under
// the invisible pointer, and it does not matter where on the screen the
// player is, or which tab is showing.
//
// Fyne could not do this. A finger tap reaches it as a left click, so a mouse
// handler in the interface would skip a song on every touch.
package mouse

// Handlers is what the mouse does. Each runs on a goroutine of its own, not
// on Fyne's.
type Handlers struct {
	// Activity is called before anything else, for every button press and
	// every step of the wheel: somebody is there. It lights a dark panel.
	Activity func()
	// Left and Right are the buttons, called on the press.
	Left  func()
	Right func()
	// Wheel gets the notches turned since the last event: positive for away
	// from the user (up), negative towards.
	Wheel func(notches int)
}
