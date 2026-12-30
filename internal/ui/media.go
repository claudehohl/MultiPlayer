package ui

import (
	"context"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/mediakeys"
)

// startMedia lets the media keys of the keyboard control the player shown,
// like the space bar and Ctrl with the arrows. They work in the background
// too (package mediakeys).
func (u *UI) startMedia(ctx context.Context) {
	key := func(f func()) func() { return func() { do(f) } }
	u.media = mediakeys.Watch(ctx, u.log, mediakeys.Handlers{
		PlayPause: key(func() { u.player.TogglePause() }),
		Play:      key(func() { u.setPlaying(true) }),
		Pause:     key(func() { u.setPlaying(false) }),
		Next:      key(func() { u.player.Next() }),
		Prev:      key(func() { u.player.Prev() }),
	})
}

// setPlaying plays or pauses, whichever is asked for. The player itself only
// knows the button that does both.
func (u *UI) setPlaying(on bool) {
	if mediaState(u.player.NowPlaying()).Playing != on {
		u.player.TogglePause()
	}
}

// mediaState is what the desktop is told about the song, in the words of the
// Playing tab.
func mediaState(t db.Track, st audio.Status, ok bool) mediakeys.State {
	if !ok {
		return mediakeys.State{}
	}
	s := mediakeys.State{Loaded: true, Playing: !st.Paused, Title: t.DisplayTitle(), Artist: t.Artist, Album: t.Album, Length: st.Length}
	if st.Live {
		// The station's name is its title. It moves to the album once the
		// station says what it plays.
		if artist, title := splitStreamTitle(st.StreamTitle); title != "" {
			s.Title, s.Artist, s.Album = title, artist, t.DisplayTitle()
		}
		s.Length = 0
	}
	return s
}
