package db

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"strings"
	"time"
)

// Folder is a directory that holds music somewhere below it. The top folder
// of each source has ParentID 0 and the empty path.
type Folder struct {
	ID       int64
	SourceID int64
	ParentID int64
	Path     string
	Name     string
}

type Track struct {
	ID       int64
	SourceID int64
	FolderID int64
	Path     string
	Filename string
	Artist   string
	Title    string
	Album    string
	TrackNo  int
	Size     int64
	MTime    int64

	// Bounds is where the audible part of the song begins and ends, found
	// the first time it was played. Until then it is not known.
	Bounds *Bounds
}

type Bounds struct {
	Duration, Start, End time.Duration
}

// DisplayTitle is the tag title, or the file name without its extension when
// the file has none.
func (t Track) DisplayTitle() string {
	if t.Title != "" {
		return t.Title
	}
	return strings.TrimSuffix(t.Filename, path.Ext(t.Filename))
}

const folderCols = `id, source_id, COALESCE(parent_id, 0), path, name`

func scanFolders(rows *sql.Rows, err error) ([]Folder, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.SourceID, &f.ParentID, &f.Path, &f.Name); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

const trackCols = `t.id, t.source_id, t.folder_id, t.path, t.filename, t.artist, t.title, t.album,
	t.track_no, t.size, t.mtime, t.duration_ms, t.audio_start_ms, t.audio_end_ms`

func scanTracks(rows *sql.Rows, err error) ([]Track, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		var t Track
		var dur, start, end sql.NullInt64
		if err := rows.Scan(&t.ID, &t.SourceID, &t.FolderID, &t.Path, &t.Filename, &t.Artist, &t.Title,
			&t.Album, &t.TrackNo, &t.Size, &t.MTime, &dur, &start, &end); err != nil {
			return nil, err
		}
		if dur.Valid && start.Valid && end.Valid {
			ms := time.Millisecond
			t.Bounds = &Bounds{Duration: time.Duration(dur.Int64) * ms, Start: time.Duration(start.Int64) * ms, End: time.Duration(end.Int64) * ms}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Roots returns the top folder of every source.
func (d *DB) Roots() ([]Folder, error) {
	return scanFolders(d.sql.Query(`SELECT ` + folderCols + ` FROM folders WHERE parent_id IS NULL ORDER BY source_id`))
}

func (d *DB) Folder(id int64) (Folder, error) {
	fs, err := scanFolders(d.sql.Query(`SELECT `+folderCols+` FROM folders WHERE id = ?`, id))
	if err != nil {
		return Folder{}, err
	}
	if len(fs) == 0 {
		return Folder{}, sql.ErrNoRows
	}
	return fs[0], nil
}

// FolderByPath finds a folder of a source by its path there.
func (d *DB) FolderByPath(source int64, path string) (Folder, error) {
	fs, err := scanFolders(d.sql.Query(`SELECT `+folderCols+` FROM folders WHERE source_id = ? AND path = ?`, source, path))
	if err != nil {
		return Folder{}, err
	}
	if len(fs) == 0 {
		return Folder{}, sql.ErrNoRows
	}
	return fs[0], nil
}

// SubFolders lists a folder's folders by name, only those with a song
// somewhere below them. Parent 0 lists the roots. Sweep drops the empty ones
// at the end of a scan; until then - a new source of mostly other files is
// scanned for a long while - they would show up and lead nowhere. The
// songs below are looked up by path range, which the (source_id, path)
// index answers directly: "0" is the character after "/".
func (d *DB) SubFolders(parent int64) ([]Folder, error) {
	if parent == 0 {
		return d.Roots()
	}
	return scanFolders(d.sql.Query(`SELECT `+folderCols+` FROM folders f WHERE parent_id = ?
		AND EXISTS (SELECT 1 FROM tracks t WHERE t.source_id = f.source_id
			AND t.path >= f.path || '/' AND t.path < f.path || '0')
		ORDER BY name_lc`, parent))
}

// FolderTracks lists the songs directly in a folder, in file name order -
// which is what the collection's owner sees in a file manager, and where
// "01 - ..." prefixes put albums in order.
func (d *DB) FolderTracks(folder int64) ([]Track, error) {
	return scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t WHERE t.folder_id = ? ORDER BY t.filename COLLATE NOCASE`, folder))
}

// TracksUnder returns every song in a folder and all folders below it, in
// path order. It is what dropping a folder onto the Walze adds.
func (d *DB) TracksUnder(folder int64) ([]Track, error) {
	f, err := d.Folder(folder)
	if err != nil {
		return nil, err
	}
	if f.Path == "" {
		return scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t WHERE t.source_id = ? ORDER BY t.path COLLATE NOCASE`, f.SourceID))
	}
	// A path range rather than LIKE, so a folder called "100%" matches itself
	// only - and rather than substr, which counts characters while Go counts
	// bytes: a folder with an umlaut, "Lügner", found nothing. "0" is the
	// character after "/"; the (source_id, path) index answers the range.
	return scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t
		WHERE t.source_id = ? AND t.path >= ? AND t.path < ?
		ORDER BY t.path COLLATE NOCASE`, f.SourceID, f.Path+"/", f.Path+"0"))
}

func (d *DB) Track(id int64) (Track, error) {
	ts, err := scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t WHERE t.id = ?`, id))
	if err != nil {
		return Track{}, err
	}
	if len(ts) == 0 {
		return Track{}, sql.ErrNoRows
	}
	return ts[0], nil
}

// Tracks looks up many songs at once. Missing ids are simply not in the map.
func (d *DB) Tracks(ids []int64) (map[int64]Track, error) {
	out := make(map[int64]Track, len(ids))
	const chunk = 500 // stay well below SQLite's limit on bound parameters
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		ts, err := scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t WHERE t.id IN (?`+strings.Repeat(",?", n-1)+`)`, args...))
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			out[t.ID] = t
		}
		ids = ids[n:]
	}
	return out, nil
}

// SearchLimit caps a result list. Nobody scrolls through more on a kitchen
// panel, and the Pi should not build rows for them.
const SearchLimit = 200

// searchQuery is the query as it is looked for: lower case, spaces tidied.
// The query is found as one piece of text: "la la la" finds "La La La" and
// nothing that merely has "la" in it here and there. Runs of spaces count as
// one.
func searchQuery(query string) string {
	return strings.Join(strings.Fields(strings.ToLower(query)), " ")
}

// SearchFolders finds folders by name, in name order. A cancelled ctx stops
// it midway: the search box asks anew with every letter typed, and a search
// nobody waits for any more should not go on taking the processor.
func (d *DB) SearchFolders(ctx context.Context, query string) ([]Folder, error) {
	q := searchQuery(query)
	if q == "" {
		return nil, nil
	}
	ix, err := d.search.get(ctx, d)
	if err != nil {
		return nil, err
	}
	var out []Folder
	for i, f := range ix.folders {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if strings.Contains(f.text, q) {
			out = append(out, f.Folder)
			if len(out) == SearchLimit {
				break
			}
		}
	}
	return out, nil
}

// SearchTracks finds songs by artist, title, album or file name, ordered by
// artist and album, there this player's own songs first, then path (see
// buildIndex). ctx as for SearchFolders.
func (d *DB) SearchTracks(ctx context.Context, query string) ([]Track, error) {
	q := searchQuery(query)
	if q == "" {
		return nil, nil
	}
	ix, err := d.search.get(ctx, d)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for i, t := range ix.tracks {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if strings.Contains(t.text, q) {
			ids = append(ids, t.id)
			if len(ids) == SearchLimit {
				break
			}
		}
	}
	got, err := d.Tracks(ids)
	if err != nil {
		return nil, err
	}
	out := make([]Track, 0, len(ids))
	for _, id := range ids {
		if t, ok := got[id]; ok { // gone since the index was built
			out = append(out, t)
		}
	}
	return out, nil
}

// SetBounds caches where a song's audible part begins and ends.
func (d *DB) SetBounds(id int64, b Bounds) error {
	_, err := d.sql.Exec(`UPDATE tracks SET duration_ms = ?, audio_start_ms = ?, audio_end_ms = ? WHERE id = ?`,
		b.Duration.Milliseconds(), b.Start.Milliseconds(), b.End.Milliseconds(), id)
	return err
}

// Wave is a song's waveform (audio.Wave), nil if there is none yet or the
// file changed since it was made.
func (d *DB) Wave(id int64) ([]byte, error) {
	var points []byte
	err := d.sql.QueryRow(`SELECT w.points FROM waves w JOIN tracks t ON t.id = w.track_id
		WHERE t.id = ? AND w.size = t.size AND w.mtime = t.mtime`, id).Scan(&points)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return points, err
}

// SetWave keeps the waveform of a song, made from the file as t has it.
// Nothing is kept if the library has another song or file under t's id by
// now: the work takes a while, and a scan may have run meanwhile.
func (d *DB) SetWave(t Track, points []byte) error {
	_, err := d.sql.Exec(`INSERT OR REPLACE INTO waves (track_id, size, mtime, points)
		SELECT id, size, mtime, ? FROM tracks
		WHERE id = ? AND source_id = ? AND path = ? AND size = ? AND mtime = ?`,
		points, t.ID, t.SourceID, t.Path, t.Size, t.MTime)
	return err
}
