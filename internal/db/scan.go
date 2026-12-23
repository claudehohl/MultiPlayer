package db

import (
	"database/sql"
	"strconv"
	"strings"
)

func itoa(n int) string { return strconv.Itoa(n) }

// A scan marks everything it finds with its own generation number and, once
// it has walked the whole source, deletes what it did not see. A scan that
// fails halfway deletes nothing: a share that dropped out must not empty the
// library.

// Known is what a previous scan stored about a file, enough to tell whether
// its tags have to be read again.
type Known struct {
	ID    int64
	Size  int64
	MTime int64
}

// FolderBatch writes one folder and the songs directly in it, in one
// transaction. One per folder keeps the write lock short enough that the
// interface never waits on the scanner.
type FolderBatch struct {
	tx  *sql.Tx
	d   *DB
	gen int64
	src int64
	ID  int64
	// changed says the batch adds or alters what the search finds: a new
	// folder, a new or re-tagged song. A rescan that finds everything as it
	// was leaves the search index alone.
	changed bool
}

// BeginFolder stores a folder (or finds it again) and opens its batch.
// parent 0 makes it the source's top folder.
func (d *DB) BeginFolder(source, parent int64, path, name string, gen int64) (*FolderBatch, error) {
	// Whether the folder is new is asked before the transaction, not in it.
	// A transaction that reads first holds only a read lock, and SQLite
	// refuses to turn it into a write lock - SQLITE_BUSY at once, without
	// waiting - when another scan has written meanwhile. One that starts
	// with the write waits for its turn like it should.
	var known string
	changed := false
	switch err := d.sql.QueryRow(`SELECT name FROM folders WHERE source_id = ? AND path = ?`, source, path).Scan(&known); {
	case err == sql.ErrNoRows:
		changed = true
	case err != nil:
		return nil, err
	default:
		changed = known != name
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	var parentArg any
	if parent != 0 {
		parentArg = parent
	}
	b := &FolderBatch{tx: tx, d: d, gen: gen, src: source, changed: changed}
	err = tx.QueryRow(`INSERT INTO folders (source_id, parent_id, path, name, name_lc, seen) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_id, path) DO UPDATE SET parent_id = excluded.parent_id, name = excluded.name,
			name_lc = excluded.name_lc, seen = excluded.seen
		RETURNING id`, source, parentArg, path, name, strings.ToLower(name), gen).Scan(&b.ID)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	return b, nil
}

// Known returns the songs a previous scan stored in this folder, by path.
func (b *FolderBatch) Known() (map[string]Known, error) {
	rows, err := b.tx.Query(`SELECT id, path, size, mtime FROM tracks WHERE folder_id = ?`, b.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Known{}
	for rows.Next() {
		var k Known
		var p string
		if err := rows.Scan(&k.ID, &p, &k.Size, &k.MTime); err != nil {
			return nil, err
		}
		out[p] = k
	}
	return out, rows.Err()
}

// Touch keeps an unchanged song.
func (b *FolderBatch) Touch(id int64) error {
	_, err := b.tx.Exec(`UPDATE tracks SET seen = ? WHERE id = ?`, b.gen, id)
	return err
}

// searchText is what a song is found by: its tags and its file name. Not the
// folders it is in - a search for "guitar" would otherwise list every song
// in a folder "Guitar Music" beside the folder itself, which is already in
// the left column.
func searchText(t Track) string {
	return strings.ToLower(strings.Join([]string{t.Artist, t.Title, t.Album, t.Filename}, " "))
}

// Put stores a new or changed song. A file that changed loses its cached
// silence bounds, since they were measured on the old content.
func (b *FolderBatch) Put(t Track) error {
	search := searchText(t)
	_, err := b.tx.Exec(`INSERT INTO tracks (source_id, folder_id, path, filename, artist, title, album, track_no,
			size, mtime, search_lc, seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_id, path) DO UPDATE SET folder_id = excluded.folder_id, filename = excluded.filename,
			artist = excluded.artist, title = excluded.title, album = excluded.album, track_no = excluded.track_no,
			search_lc = excluded.search_lc, seen = excluded.seen,
			duration_ms    = CASE WHEN tracks.size = excluded.size AND tracks.mtime = excluded.mtime THEN tracks.duration_ms END,
			audio_start_ms = CASE WHEN tracks.size = excluded.size AND tracks.mtime = excluded.mtime THEN tracks.audio_start_ms END,
			audio_end_ms   = CASE WHEN tracks.size = excluded.size AND tracks.mtime = excluded.mtime THEN tracks.audio_end_ms END,
			size = excluded.size, mtime = excluded.mtime`,
		b.src, b.ID, t.Path, t.Filename, t.Artist, t.Title, t.Album, t.TrackNo, t.Size, t.MTime, search, b.gen)
	b.changed = true
	if err == nil && t.Bounds != nil {
		// Known already: a song copied from another player, which measured it.
		_, err = b.tx.Exec(`UPDATE tracks SET duration_ms = ?, audio_start_ms = ?, audio_end_ms = ?
			WHERE source_id = ? AND path = ?`,
			t.Bounds.Duration.Milliseconds(), t.Bounds.Start.Milliseconds(), t.Bounds.End.Milliseconds(), b.src, t.Path)
	}
	return err
}

func (b *FolderBatch) Commit() error {
	if err := b.tx.Commit(); err != nil {
		return err
	}
	if b.changed {
		b.d.search.changed()
		b.d.libraryChanged(b.src)
	}
	return nil
}

func (b *FolderBatch) Rollback() error { return b.tx.Rollback() }

// Sweep ends a complete scan: whatever it did not see is gone from the source,
// and folders left without any song below them are not worth browsing into.
// It returns the number of songs the source now has.
func (d *DB) Sweep(source, gen int64) (int, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmts := []string{
		`DELETE FROM tracks WHERE source_id = ? AND seen <> ?`,
		`DELETE FROM folders WHERE source_id = ? AND seen <> ?`,
	}
	gone := false // anything the search could still find
	for _, s := range stmts {
		res, err := tx.Exec(s, source, gen)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			gone = true
		}
	}
	// Empty folders go bottom-up, one layer per round, until a round finds
	// nothing more. The top folder stays even when the source is empty, so
	// the source is still visible in the browser.
	for {
		res, err := tx.Exec(`DELETE FROM folders WHERE source_id = ? AND parent_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.folder_id = folders.id)
			AND NOT EXISTS (SELECT 1 FROM folders c WHERE c.parent_id = folders.id)`, source)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			break
		}
		gone = true
	}
	if _, err := tx.Exec(`DELETE FROM walze WHERE track_id NOT IN (SELECT id FROM tracks)`); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tracks WHERE source_id = ?`, source).Scan(&n); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if gone {
		d.keys.songsRemoved()
		d.search.changed()
		d.libraryChanged(source)
	}
	return n, nil
}
