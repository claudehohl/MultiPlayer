package db

import (
	"context"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

// The search runs over an index in memory rather than over the tables. With
// SQLite, every letter typed read all 70 000 songs and sorted every match -
// for "c", tens of thousands - which on a Pi 3 took more than a second of
// processor and made the music stutter, and the results of "c" were still
// on screen while "claude" was being typed.
//
// The index holds every song's search text in the order results are shown,
// and every folder's name in name order. A search walks it and stops at the
// SearchLimit-th match: a common query is done at once, and even one that
// matches nothing is a few milliseconds of strings.Contains. Only the songs
// found are then read from the database.
//
// Whatever changes the library marks the index stale, and the next search
// builds it anew. A scan changes it all the time, so while one runs the
// index is rebuilt at most every searchRebuild: a search may miss the songs
// of the last few seconds.
type searchIndex struct {
	mu      sync.Mutex
	built   time.Time
	stale   bool
	current *indexed
}

// Fold writes a text the way texts are compared: in lower case, and composed.
// "ä" is one character, or an "a" and a combining diaeresis, as macOS and some
// taggers write it. A keyboard types the first, which did not find the second.
func Fold(s string) string { return norm.NFC.String(strings.ToLower(s)) }

type indexed struct {
	tracks  []indexedTrack
	folders []indexedFolder
}

type indexedTrack struct {
	id   int64
	text string // search_lc, composed
}

type indexedFolder struct {
	Folder
	text string // name_lc, composed
}

// searchRebuild is how often a stale index is built anew at most. A variable
// for the tests, which change the library and search right away.
var searchRebuild = 10 * time.Second

// changed marks the index stale after a write to the library.
func (s *searchIndex) changed() {
	s.mu.Lock()
	s.stale = true
	s.mu.Unlock()
}

// drop throws the index away, so the next search builds it anew whatever the
// time: for a change that must not linger in the results, like a source
// removed.
func (s *searchIndex) drop() {
	s.mu.Lock()
	s.current = nil
	s.mu.Unlock()
}

// get hands out the index, building it first when there is none yet or it is
// stale and old enough. What it hands out is never changed afterwards, so the
// caller reads it without the lock.
func (s *searchIndex) get(ctx context.Context, d *DB) (*indexed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil && (!s.stale || time.Since(s.built) < searchRebuild) {
		return s.current, nil
	}
	started := time.Now()
	ix, err := d.buildIndex(ctx)
	if err != nil {
		if s.current != nil {
			return s.current, nil // better than nothing: last one's results
		}
		return nil, err
	}
	s.current, s.built, s.stale = ix, started, false
	return ix, nil
}

func (d *DB) buildIndex(ctx context.Context) (*indexed, error) {
	ix := &indexed{}
	// Within an album, this player's own songs come before those of other
	// players, and each other player's stay together. The same folder kept on
	// a laptop and a phone finds every song twice, and the one to take is the
	// one here: the phone can freeze. By path alone, a copied path - it starts
	// with a number (Key) - would mostly come first.
	rows, err := d.sql.QueryContext(ctx, `SELECT t.id, t.search_lc FROM tracks t
		JOIN sources s ON s.id = t.source_id
		ORDER BY t.artist COLLATE NOCASE, t.album COLLATE NOCASE,
			CASE WHEN s.url LIKE '`+PeerScheme+`%' THEN s.id ELSE 0 END,
			t.path COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t indexedTrack
		if err := rows.Scan(&t.id, &t.text); err != nil {
			rows.Close()
			return nil, err
		}
		// Composed here and not when a song is stored: this also covers the
		// songs already in the library, without a migration.
		t.text = norm.NFC.String(t.text)
		ix.tracks = append(ix.tracks, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = d.sql.QueryContext(ctx, `SELECT `+folderCols+`, name_lc FROM folders
		WHERE parent_id IS NOT NULL ORDER BY name_lc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f indexedFolder
		if err := rows.Scan(&f.ID, &f.SourceID, &f.ParentID, &f.Path, &f.Name, &f.text); err != nil {
			return nil, err
		}
		f.text = norm.NFC.String(f.text)
		ix.folders = append(ix.folders, f)
	}
	return ix, rows.Err()
}
