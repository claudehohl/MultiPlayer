// Package ui draws the touchscreen interface.
//
// It is built for a panel in a kitchen with no keyboard and no mouse: every
// target is a finger high, text is readable from a step away, and nothing is
// drawn that has not changed. On a Pi 3 the last point is what keeps both the
// interface quick and the board cool.
package ui

import (
	"context"
	"log/slog"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/db"
	"multiplayer/internal/mediakeys"
	"multiplayer/internal/peer"
	"multiplayer/internal/player"
	"multiplayer/internal/scan"
	"multiplayer/internal/virtual"
)

type Options struct {
	Fullscreen bool
	// BlankAfter switches the backlight off after this long without a touch.
	// Zero keeps it on.
	BlankAfter time.Duration
	// Opening is set when the player was started to play a file: the
	// interface then opens on that song, not on the first-run sources.
	Opening bool
	// GrabMouse lets a mouse control the player - left button play/pause,
	// right button next song, wheel the volume - and takes it away from
	// X (package mouse). For the panel, which shows no pointer.
	GrabMouse bool
	// Net is the player on the network, nil when it stays off it.
	Net *peer.Network
	// Virtual is this player's part in virtual players, nil off the
	// network.
	Virtual *virtual.Service
}

type UI struct {
	ctx context.Context
	db  *db.DB
	// player is the player shown and steered: local, or another one on the
	// network (steer.go). local is always this one's own.
	player Controller
	local  *player.Player
	remote *peer.Remote
	// steerVP is the virtual player steered through remote, "" when it is
	// a player. heard is what these speakers played last, playing still or
	// not: "" for the own Walze, else a virtual player's id. The interface
	// follows it (steer.go).
	steerVP string
	heard   string
	// steerGen numbers the choices of a player to steer: a connection that
	// comes about after another choice is dropped. choosing says the one
	// pending was made by hand (steer.go).
	steerGen int
	choosing bool
	vs       *virtual.Service
	// onVirtualChange redraws the virtual player being edited, if one is.
	onVirtualChange func()
	scanner         *scan.Scanner
	log             *slog.Logger

	win      fyne.Window
	tabs     *tabBar
	drag     *dragLayer
	keyboard *keyboard
	playing  *playingTab
	browser  *browser
	walze    *walzePanel
	sources  *sourcesTab
	blank    *blanker
	keys     *keyCatcher
	// media is told what plays, nil where there are no media keys (media.go).
	media *mediakeys.Keys

	// panel: the player runs on the kitchen panel (-fullscreen), which has no
	// keys and gets the on-screen keyboard. The flag, not one of its own: a
	// self-update replaces the program on a Pi but not its start script.
	panel bool
	// pages are the pages open over the window, the top one last (page.go).
	pages []page

	// setVolume moves the volume and the slider in the tab row (volumeControl).
	setVolume func(float64)
	// showVolume moves the slider to the volume of the player steered.
	showVolume func()
	// selector says which player is steered (steer.go).
	selector *button
	// onPlayerChange is what the player shown calls after a change.
	onPlayerChange func()

	// grabMouse: the mouse is read from the kernel (package mouse), so the
	// Playing tab needs no click area of its own (mouseArea).
	grabMouse bool

	progress  map[int64]*scan.Progress
	rootNames map[int64]string

	// net is the player on the network, nil when it stays off it. peerOf
	// maps the sources that are other players to their instance ids.
	net    *peer.Network
	peerOf map[int64]string
	// devices names the device each source is on (readSources, device).
	devices map[int64]string

	// frame remembers where the window is, nil on a panel or a phone.
	frame *frame

	// upd offers a newer package, on a phone (update.go).
	upd updateState

	// changed coalesces the player's change notices: however many arrive
	// before the drawing goroutine gets round to them, they cost one update.
	changed atomic.Bool
}

// App is the one Fyne application, made on first use. On Android main needs
// it before the database is opened - the app's own storage is the only place
// it may write to - and Run must then take that same one rather than make a
// second. On the desktop nothing asks before Run, so nothing of Fyne is
// started by a run that only hands a file over or prints the version.
var App = sync.OnceValue(func() fyne.App { return app.NewWithID("ch.multiplayer") })

// Run builds the window and hands control to Fyne. It must be called from the
// main goroutine - Fyne draws there and nowhere else.
func Run(ctx context.Context, d *db.DB, p *player.Player, sc *scan.Scanner, log *slog.Logger, opt Options) {
	u := &UI{ctx: ctx, db: d, player: p, local: p, scanner: sc, log: log, progress: map[int64]*scan.Progress{}, grabMouse: opt.GrabMouse, panel: opt.Fullscreen,
		net: opt.Net, peerOf: map[int64]string{}, vs: opt.Virtual}

	a := App()
	// Set before anything can call do: see do.go.
	a.Lifecycle().SetOnStarted(started)
	a.SetIcon(appIcon)
	a.Settings().SetTheme(kitchenTheme{})
	u.win = a.NewWindow("MultiPlayer")

	u.drag = newDragLayer()
	u.keyboard = u.newKeyboard(func() { u.win.Canvas().Unfocus(); u.catchKeys() })
	u.playing = u.buildPlaying()
	u.browser = u.buildBrowser()
	u.walze = u.buildWalze()
	u.sources = u.buildSources()

	search := container.NewBorder(nil, u.keyboard.root, nil, nil,
		container.New(searchColumns(), u.browser.root, u.walze.root()))

	var selector fyne.CanvasObject
	if u.net != nil {
		selector = container.NewCenter(u.buildSelector())
	}
	u.tabs = newTabBar([]string{"Playing", "Search", "Sources"},
		[]fyne.CanvasObject{u.playing.root, search, u.sources.root}, selector, u.volumeControl())
	u.tabs.onSelected = func(i int) {
		u.keyboard.hide()
		u.tick()
		if i == tabSources && u.net != nil {
			u.net.Look() // who comes here may be missing a player
		}
	}

	// No padding around the window's content, so the tab bar reaches the top
	// edge of the screen: a tap just above a tab should still hit it.
	u.win.SetPadded(false)
	u.keys = newKeyCatcher(u.key, func(r rune) {
		if u.tabs.current == tabSearch && u.page() == nil {
			u.browser.typeAhead(r)
		}
	})
	u.win.SetContent(container.NewStack(u.keys, u.withUpdates(u.tabs.root), u.drag.root))
	// Between a tap that took the focus away and the next tick, the canvas
	// hears the keys itself. Tab is not among them (see keyCatcher).
	u.win.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) { u.key(ev.Name) })
	u.addShortcuts()
	u.catchKeys()

	u.onPlayerChange = func() {
		if u.changed.CompareAndSwap(false, true) {
			do(func() {
				u.playerChanged()
				// After it: a change from here on is told anew, so none
				// is missed.
				u.ownHeard()
			})
		}
	}
	p.Listen(u.onPlayerChange)
	sc.OnProgress = func(pr scan.Progress) { do(func() { u.scanProgress(pr) }) }
	if u.vs != nil {
		u.vs.Listen(func() { do(u.virtualChanged) })
		u.vs.OnSpeakers(func(vp string) { do(func() { u.speakersChanged(vp) }) })
	}
	if u.net != nil {
		u.net.Listen(func() { do(u.networkChanged) })
		// The others answer the start's hello within milliseconds - often
		// while the window is still being built, after the selector read
		// the list and before this listener was there. Nothing tells of
		// them again (a player online stays so without news), so the list
		// is read once more now that no news can be missed.
		u.networkChanged()
	}

	u.sourcesChanged()
	u.playerChanged()
	// The first start has nothing to play, so it opens where music is added.
	if srcs, _ := d.Sources(); len(srcs) == 0 && !opt.Opening {
		u.tabs.selectTab(tabSources)
	}
	// Songs and folders dragged onto the window from a file manager go to
	// the end of the Walze.
	u.win.SetOnDropped(func(_ fyne.Position, uris []fyne.URI) {
		var paths []string
		for _, uri := range uris {
			if uri.Scheme() == "file" {
				paths = append(paths, uri.Path())
			}
		}
		// The Search tab shows the Walze, so the songs are seen arriving.
		go func() {
			if p.AppendFiles(paths) > 0 {
				do(func() {
					u.tabs.selectTab(tabSearch)
					u.walze.showEnd()
				})
			}
		}()
	})
	// A file opened while the player runs is shown where it plays.
	p.OnOpen = func() {
		do(func() {
			u.tabs.selectTab(tabPlaying)
			u.win.RequestFocus()
		})
	}

	u.startBlanking(ctx, opt.BlankAfter)
	if opt.GrabMouse {
		u.startMouse(ctx)
	}
	u.startMedia(ctx)
	u.startUpdates()
	go u.ticker(ctx)
	u.openWindow(opt.Fullscreen)
	a.Run()
}

// playerChanged redraws what depends on the Walze.
func (u *UI) playerChanged() {
	u.changed.Store(false)
	u.walze.update()
	u.playing.update()
	if u.showVolume != nil {
		u.showVolume()
	}
}

// tickEvery is how often the position of the song is redrawn. Four times a
// second is smooth enough for a clock that shows seconds.
const tickEvery = 250 * time.Millisecond

func (u *UI) ticker(ctx context.Context) {
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n++
			recenter := n%8 == 0
			do(func() {
				u.catchKeys()
				u.frame.tick()
				// Here and not on a change of the player: this also follows
				// a station's songs and the choice of another player.
				u.media.Show(mediaState(u.player.NowPlaying()))
				if u.blank.dark() {
					return // nobody can see it; the Pi can rest
				}
				u.tick()
				if recenter && u.tabs.current == tabSearch {
					u.walze.center(false)
				}
			})
		}
	}
}

// tick redraws the parts that move while a song plays.
func (u *UI) tick() {
	if u.tabs.current == tabPlaying {
		u.playing.update()
	}
}

func (u *UI) scanProgress(p scan.Progress) {
	pp := p
	u.progress[p.SourceID] = &pp
	u.sources.progress(p)
	u.browser.refreshSoon()
	if !p.Running {
		u.local.Reload()
	}
}

// sourcesChanged follows a source being added or removed.
func (u *UI) sourcesChanged() {
	u.readSources()
	u.sources.update()
	u.browser.reload()
}

// folderPath writes where a folder is: the source's name and the folders
// down to it, or down to its parent.
func (u *UI) folderPath(f db.Folder, self bool) string {
	name, ok := u.rootNames[f.SourceID]
	if !ok {
		if roots, err := u.db.Roots(); err == nil {
			for _, r := range roots {
				u.rootNames[r.SourceID] = r.Name
			}
		}
		name = u.rootNames[f.SourceID]
	}
	p := f.Path
	if !self {
		if p = path.Dir(p); p == "." {
			p = ""
		}
	}
	parts := []string{name}
	if p != "" {
		parts = append(parts, strings.Split(p, "/")...)
	}
	if _, peer := u.peerOf[f.SourceID]; peer && len(parts) > 1 {
		// Another player's music: the path starts with the id of its
		// source there, whose folder has the name to show.
		if top, err := u.db.FolderByPath(f.SourceID, parts[1]); err == nil {
			parts[1] = top.Name
		}
	}
	return strings.Join(parts, " / ")
}

// fullPopUp covers the window with a modal page. enter is what the Enter key
// does there, nil for nothing. Escape does cancel, nil for closing the page.
func (u *UI) fullPopUp(content fyne.CanvasObject, enter, cancel func()) *widget.PopUp {
	c := u.win.Canvas()
	bg := canvas.NewRectangle(colBackground)
	pop := widget.NewModalPopUp(container.New(fillCanvas{c}, bg, container.NewPadded(content)), c)
	_, area := c.InteractiveArea()
	pop.Resize(area)
	u.addPage(pop, enter, cancel)
	return pop
}

// fillCanvas is a stack that asks for the size of the whole window. When the
// window changes, Fyne gives a pop-up the size it has, at least its minimum
// and at most the window's: a page shrank with the window and stayed small
// when the window grew again. The window's own minimum does not depend on
// pop-ups, so it can still be made smaller.
//
// The size is that of the interactive area. On a phone the canvas reaches
// under the status bar and the navigation bar, but Fyne lays pop-ups out
// between them: a page as high as the canvas lost its lowest buttons. On a
// desktop both sizes are the same.
type fillCanvas struct{ c fyne.Canvas }

func (l fillCanvas) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Move(fyne.NewPos(0, 0))
		o.Resize(size)
	}
}

func (l fillCanvas) MinSize([]fyne.CanvasObject) fyne.Size {
	_, area := l.c.InteractiveArea()
	return area
}

// showIn shows or hides an object within the container it lies in.
//
// Show alone is not enough for one hidden since the start: Fyne learns which
// window an object belongs to when it first draws it, and a refresh of an
// object without a window does nothing. The selector of the player stayed
// invisible until something else had the window drawn - with no song playing,
// until it was resized.
func showIn(parent, o fyne.CanvasObject, show bool) {
	if show == o.Visible() {
		return
	}
	if show {
		o.Show()
	} else {
		o.Hide()
	}
	parent.Refresh()
}

// confirm asks before something that cannot be undone.
func (u *UI) confirm(question, action string, yes func()) {
	var pop *widget.PopUp
	q := widget.NewLabel(question)
	q.Wrapping = fyne.TextWrapWord
	no := newButton("Cancel", nil, func() { pop.Hide() })
	apply := func() { pop.Hide(); yes() }
	ok := newButton(action, theme.DeleteIcon(), apply)
	ok.setDanger()
	body := container.NewVBox(q, layout.NewSpacer(), container.NewGridWithColumns(2, no, ok))
	pop = u.fullPopUp(container.NewCenter(container.NewGridWrap(fyne.NewSize(520*zoom, 240*zoom), body)), apply, nil)
	pop.Show()
}
