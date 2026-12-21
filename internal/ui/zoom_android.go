package ui

// zoom scales every size the interface sets itself. On a phone the panel's
// sizes are far too big: Fyne's mobile driver fixes its scale by the
// screen's density (3 on a 1080 px wide phone, so 360 units across) and
// offers no setting to change it, unlike FYNE_SCALE on the desktop. Shrinking
// our own sizes is the only lever; 0.6 puts about 600 of the panel's units
// across a phone held upright, with text still a thumb's width tall.
const zoom = 0.6
