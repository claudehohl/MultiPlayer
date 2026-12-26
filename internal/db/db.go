// Package db keeps the library, the Abspielwalze and the few settings in one
// SQLite file.
//
// The scanner writes while the interface reads, so the database runs in WAL
// mode: readers never wait for a writer, and the scanner commits one folder at
// a time so it never holds the write lock for long either.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	sql    *sql.DB
	search searchIndex // see search.go
	keys   keyCache    // see net.go

	// For the network (net.go): this player's id, read once, and what
	// LibraryVersion is made of.
	idOnce  sync.Once
	id      string
	started int64
	libGen  atomic.Int64 // every change to the own music
	// What LibraryVersion shows: libGen as it was when no scan of an own
	// source was running (net.go, Scanning).
	libMu    sync.Mutex
	libShown int64
	libScans int // own sources being scanned
}

const schema = `
CREATE TABLE IF NOT EXISTS sources (
	id        INTEGER PRIMARY KEY,
	url       TEXT NOT NULL UNIQUE,
	username  TEXT NOT NULL DEFAULT '',
	password  TEXT NOT NULL DEFAULT '',
	added_at  INTEGER NOT NULL,
	last_scan INTEGER NOT NULL DEFAULT 0,
	tracks    INTEGER NOT NULL DEFAULT 0,
	skipped   TEXT NOT NULL DEFAULT '',
	error     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS folders (
	id        INTEGER PRIMARY KEY,
	source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	parent_id INTEGER REFERENCES folders(id) ON DELETE CASCADE,
	path      TEXT NOT NULL,
	name      TEXT NOT NULL,
	name_lc   TEXT NOT NULL,
	seen      INTEGER NOT NULL DEFAULT 0,
	UNIQUE (source_id, path)
);
CREATE INDEX IF NOT EXISTS folders_parent ON folders(parent_id, name_lc);
CREATE TABLE IF NOT EXISTS tracks (
	id             INTEGER PRIMARY KEY,
	source_id      INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
	folder_id      INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
	path           TEXT NOT NULL,
	filename       TEXT NOT NULL,
	artist         TEXT NOT NULL DEFAULT '',
	title          TEXT NOT NULL DEFAULT '',
	album          TEXT NOT NULL DEFAULT '',
	track_no       INTEGER NOT NULL DEFAULT 0,
	size           INTEGER NOT NULL,
	mtime          INTEGER NOT NULL,
	search_lc      TEXT NOT NULL,
	duration_ms    INTEGER,
	audio_start_ms INTEGER,
	audio_end_ms   INTEGER,
	seen           INTEGER NOT NULL DEFAULT 0,
	UNIQUE (source_id, path)
);
CREATE INDEX IF NOT EXISTS tracks_folder ON tracks(folder_id);
-- The waveforms of songs played (audio.Wave), made once. size and mtime are
-- the file's as it was then: a changed file has no waveform until the next.
CREATE TABLE IF NOT EXISTS waves (
	track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
	size     INTEGER NOT NULL,
	mtime    INTEGER NOT NULL,
	points   BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS walze (
	pos      INTEGER PRIMARY KEY,
	track_id INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS virtuals (
	id      TEXT PRIMARY KEY,
	ver     INTEGER NOT NULL,
	by      TEXT NOT NULL,
	deleted INTEGER NOT NULL DEFAULT 0,
	def     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS virtual_state (
	id    TEXT PRIMARY KEY,
	state TEXT NOT NULL
);
`

// Open opens or creates the database file, and its directory if need be.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)"
	s, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := s.Exec(schema); err != nil {
		s.Close()
		return nil, fmt.Errorf("creating schema: %w", err)
	}
	if err := migrate(s); err != nil {
		s.Close()
		return nil, fmt.Errorf("migrating: %w", err)
	}
	if err := dropOldPeers(s); err != nil {
		s.Close()
		return nil, fmt.Errorf("removing copies of the old name: %w", err)
	}
	return &DB{sql: s, started: time.Now().UnixNano()}, nil
}

// oldPeerScheme is how another player was named as a source while the
// program was called Just Play.
const oldPeerScheme = "justplay://"

// dropOldPeers removes the sources of other players under the old name,
// with their copied songs and the Walze's rows of them. Nothing reads them
// any more - the players are found again as multiplayer:// - and they stood
// in the Sources tab as copies that could not be scanned ("not a file"),
// as on the living-room Pi, updated in place on 14.12.2026. Copies only:
// the music itself is with its owners.
func dropOldPeers(s *sql.DB) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const old = `SELECT id FROM sources WHERE url LIKE '` + oldPeerScheme + `%'`
	if _, err := tx.Exec(`DELETE FROM walze WHERE track_id IN (SELECT id FROM tracks WHERE source_id IN (` + old + `))`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sources WHERE id IN (` + old + `)`); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) Close() error { return d.sql.Close() }

// ---- sources ----------------------------------------------------------------

type Source struct {
	ID  int64
	URL string
	// Name is what a radio station is called (source.IsStream). Folders
	// and shares are named by their URL.
	Name     string
	User     string
	Password string
	LastScan time.Time
	Tracks   int
	// Skipped counts audio files the player cannot decode, by extension. It
	// is how the Sources tab says "your m4a files are not in here".
	Skipped map[string]int
	Error   string
}

func (d *DB) Sources() ([]Source, error) {
	rows, err := d.sql.Query(`SELECT id, url, name, username, password, last_scan, tracks, skipped, error FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var s Source
		var last int64
		var skipped string
		if err := rows.Scan(&s.ID, &s.URL, &s.Name, &s.User, &s.Password, &last, &s.Tracks, &skipped, &s.Error); err != nil {
			return nil, err
		}
		if last > 0 {
			s.LastScan = time.Unix(last, 0)
		}
		s.Skipped = decodeCounts(skipped)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) Source(id int64) (Source, error) {
	all, err := d.Sources()
	if err != nil {
		return Source{}, err
	}
	for _, s := range all {
		if s.ID == id {
			return s, nil
		}
	}
	return Source{}, sql.ErrNoRows
}

// AddSource stores a new source. The same URL twice is refused rather than
// scanned twice into two identical trees.
func (d *DB) AddSource(url, user, password string) (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO sources (url, username, password, added_at) VALUES (?, ?, ?, ?)`,
		url, user, password, time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errors.New("this source is already in the list")
		}
		return 0, err
	}
	return res.LastInsertId()
}

// AddStation stores an internet radio station: a source of its own, with the
// stream's URL and the name it is shown by.
func (d *DB) AddStation(name, url string) (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO sources (url, name, added_at) VALUES (?, ?, ?)`,
		url, name, time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errors.New("this station is already in the list")
		}
		return 0, err
	}
	return res.LastInsertId()
}

// RemoveSource deletes a source with all its folders and tracks. Entries on
// the Walze that pointed into it go as well.
func (d *DB) RemoveSource(id int64) error {
	d.libraryChanged(id) // asked before the source is gone
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM walze WHERE track_id IN (SELECT id FROM tracks WHERE source_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sources WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Gone from the search at once, not only at the next rebuild.
	d.search.drop()
	d.keys.songsRemoved()
	return nil
}

// ScanFinished records the outcome of a scan.
func (d *DB) ScanFinished(id int64, tracks int, skipped map[string]int, scanErr error) error {
	msg := ""
	if scanErr != nil {
		msg = scanErr.Error()
	}
	_, err := d.sql.Exec(`UPDATE sources SET last_scan = ?, tracks = ?, skipped = ?, error = ? WHERE id = ?`,
		time.Now().Unix(), tracks, encodeCounts(skipped), msg, id)
	return err
}

func encodeCounts(m map[string]int) string {
	var parts []string
	for k, v := range m {
		parts = append(parts, k+"="+strconv.Itoa(v))
	}
	return strings.Join(parts, ",")
}

func decodeCounts(s string) map[string]int {
	m := map[string]int{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		if n, err := strconv.Atoi(v); ok && err == nil {
			m[k] = n
		}
	}
	return m
}

// ---- settings ---------------------------------------------------------------

func (d *DB) Setting(key, fallback string) string {
	var v string
	if err := d.sql.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return fallback
	}
	return v
}

func (d *DB) SetSetting(key, value string) error {
	_, err := d.sql.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ---- Walze ------------------------------------------------------------------

// Walze returns the track ids on the Abspielwalze in order. Ids whose track
// has gone - removed by a rescan - are left out.
func (d *DB) Walze() ([]int64, error) {
	rows, err := d.sql.Query(`SELECT w.track_id FROM walze w JOIN tracks t ON t.id = w.track_id ORDER BY w.pos`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (d *DB) SaveWalze(ids []int64) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM walze`); err != nil {
		return err
	}
	st, err := tx.Prepare(`INSERT INTO walze (pos, track_id) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, id := range ids {
		if _, err := st.Exec(i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// migrate brings an older database up to date, one step per user_version.
func migrate(s *sql.DB) error {
	var v int
	if err := s.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v < 1 {
		// Version 1: songs are no longer found by the names of their
		// folders (searchText). The text is rebuilt in Go, not with SQL's
		// lower(), which leaves umlauts alone.
		if err := rebuildSearch(s); err != nil {
			return err
		}
	}
	if v < 2 {
		// Version 2: internet radio stations, which are sources with a name.
		// The column may be there already from a start that stopped before
		// the version was written.
		if _, err := s.Exec(`ALTER TABLE sources ADD COLUMN name TEXT NOT NULL DEFAULT ''`); err != nil &&
			!strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	_, err := s.Exec(`PRAGMA user_version = 2`)
	return err
}

func rebuildSearch(s *sql.DB) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id, artist, title, album, filename FROM tracks`)
	if err != nil {
		return err
	}
	type row struct {
		id int64
		t  Track
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.t.Artist, &r.t.Title, &r.t.Album, &r.t.Filename); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		if _, err := tx.Exec(`UPDATE tracks SET search_lc = ? WHERE id = ?`, searchText(r.t), r.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
