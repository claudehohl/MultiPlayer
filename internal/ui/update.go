package ui

import (
	"context"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"multiplayer/internal/update"
)

// updateState is the offer of a newer package, on a phone only: the
// desktop and the Pi are built from source. The app looks on start and
// when it comes to the front, at most once an hour; a newer build shows a
// button along the bottom of the window, under every tab, that downloads
// and installs it. The Sources tab shows the running build and looks at
// once on request.
type updateState struct {
	button  *button
	root    fyne.CanvasObject // the window's content with the button under it
	card    fyne.CanvasObject // the Sources tab's, made once: the tab rebuilds its list
	info    update.Info       // the newer package; Build 0 while there is none
	checked time.Time         // the last look at the index
	looking bool              // a look at the index is under way
	loading bool              // a download is under way
}

// updateEvery keeps the look at the index from running on every switch
// between apps.
const updateEvery = time.Hour

// withUpdates puts the hidden update button under content, on a phone.
func (u *UI) withUpdates(content fyne.CanvasObject) fyne.CanvasObject {
	if !update.Supported {
		return content
	}
	b := newButton("", theme.DownloadIcon(), func() { u.installUpdate() })
	b.setAccent(true)
	b.Hide()
	u.upd.button = b
	u.upd.root = container.NewBorder(nil, b, nil, nil, content)
	return u.upd.root
}

// startUpdates removes the package an earlier update left in Downloads and
// takes the first look for a newer one.
func (u *UI) startUpdates() {
	if !update.Supported {
		return
	}
	App().Lifecycle().SetOnEnteredForeground(func() {
		u.checkUpdate()
		// Out of the pocket, perhaps in somebody's hotspot by now, and the
		// other player started since (peer/gateway.go). There is only one
		// such hook, so it is set here.
		if u.net != nil {
			u.net.Look()
		}
	})
	go func() {
		if err := update.Cleanup(); err != nil {
			u.log.Warn("old update package not deleted", "error", err)
		}
	}()
	u.checkUpdate()
}

// checkUpdate looks for a newer package unless it looked a short while ago.
// Errors stay quiet: without network there is simply no offer.
func (u *UI) checkUpdate() {
	if !update.Supported || u.upd.looking || time.Since(u.upd.checked) < updateEvery {
		return
	}
	u.upd.looking = true
	go func() {
		info, err := latestUpdate()
		do(func() {
			u.upd.looking = false
			if err != nil {
				u.log.Info("update check failed", "error", err)
				return
			}
			u.upd.checked = time.Now()
			u.offerUpdate(info)
		})
	}()
}

func latestUpdate() (update.Info, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return update.Latest(ctx, update.Base)
}

// offerUpdate shows the button if info is newer than the running build.
func (u *UI) offerUpdate(info update.Info) {
	if info.Build <= App().Metadata().Build {
		return
	}
	u.upd.info = info
	if !u.upd.loading {
		u.paintUpdate()
	}
}

func (u *UI) paintUpdate() {
	b := u.upd.button
	b.setText(fmt.Sprintf("Install update (build %d)", u.upd.info.Build))
	b.setDisabled(false)
	showIn(u.upd.root, b, true)
}

// installUpdate downloads the offered package and starts the system
// installer. Android ends the app when it replaces it, so the Walze is
// written first.
func (u *UI) installUpdate() {
	if u.upd.loading || u.upd.info.Build == 0 {
		return
	}
	u.upd.loading = true
	b := u.upd.button
	b.setDisabled(true)
	b.setText("Downloading update…")
	info := u.upd.info
	go func() {
		u.local.Save()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		last := -1
		err := update.Install(ctx, info, update.Base, func(done, total int64) {
			if total <= 0 {
				return
			}
			// One redraw per percent, not one per network read.
			if p := int(done * 100 / total); p != last {
				last = p
				do(func() { b.setText(fmt.Sprintf("Downloading update… %d %%", p)) })
			}
		})
		do(func() {
			u.upd.loading = false
			u.paintUpdate()
			if err != nil {
				u.log.Warn("update failed", "error", err)
				u.notice("Update failed: " + err.Error())
			}
		})
	}()
}

// updateCard is the Sources tab's card with the running version and a
// button that looks for a newer one at once, past the hourly limit. Nil
// where updates are not installed from within the app.
func (u *UI) updateCard() fyne.CanvasObject {
	if !update.Supported {
		return nil
	}
	if u.upd.card != nil {
		return u.upd.card
	}
	meta := App().Metadata()
	running := fmt.Sprintf("MultiPlayer %s (build %d)", meta.Version, meta.Build)
	status := smallLabel(running)
	var check *button
	check = newButton("Check for update", theme.ViewRefreshIcon(), func() {
		check.setDisabled(true)
		status.SetText("Looking…")
		go func() {
			info, err := latestUpdate()
			do(func() {
				check.setDisabled(false)
				switch {
				case err != nil:
					status.SetText(running + ". Looking failed: " + err.Error())
				case info.Build <= meta.Build:
					u.upd.checked = time.Now()
					status.SetText(running + " is the newest.")
				default:
					u.upd.checked = time.Now()
					u.offerUpdate(info)
					status.SetText(fmt.Sprintf("%s. New: %s (build %d), the button at the bottom installs it.",
						running, info.Version, info.Build))
				}
			})
		}()
	})
	u.upd.card = card(lines(status), check)
	return u.upd.card
}
