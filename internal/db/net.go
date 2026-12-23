package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the network needs from the library: who this player is, how to tell
// whether its library changed, the library as another player receives it,
// and a name for a song that every player understands.
//
// Another player's library is a source of its own here, with the URL
// multiplayer://<its instance id> (PeerURL). Its folders and songs are copied
// in like those of any folder, so browsing, searching and the Walze work on
// them without knowing. A song from there keeps its owner's path, prefixed
// with the id of the owner's source: "<source id>/<path>". That is what the
// owner is asked for when it plays, and what names the song between players
// (Key).

// PeerScheme starts the URL of a source that is another player.
const PeerScheme = "multiplayer://"

// PeerURL is the source URL of another player.
func PeerURL(instance string) string { return PeerScheme + instance }

// PeerOf says whether a source URL is another player, and which one.
func PeerOf(url string) (string, bool) {
	if !strings.HasPrefix(url, PeerScheme) {
		return "", false
	}
	id := strings.TrimPrefix(url, PeerScheme)
	return id, id != ""
}

// ---- who this player is -------------------------------------------------------

// InstanceID is this player's name on the network, made once and kept. It
// is not the host name: two players on one machine (a test copy) and a
// renamed one must stay apart.
func (d *DB) InstanceID() string {
	d.idOnce.Do(func() {
		d.id = d.Setting("instance_id", "")
		if d.id != "" {
			return
		}
		b := make([]byte, 16)
		rand.Read(b)
		d.id = hex.EncodeToString(b)
		d.SetSetting("instance_id", d.id)
	})
	return d.id
}

// Name is what other players call this one: set in the Sources tab, the
// host name until then.
func (d *DB) Name() string {
	if n := d.Setting("name", ""); n != "" {
		return n
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "MultiPlayer"
}

func (d *DB) SetName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("the player needs a name")
	}
	return d.SetSetting("name", name)
}

// SettingList is a setting that holds a list, comma separated. The values
// (instance ids, host:port) have no commas of their own.
func (d *DB) SettingList(key string) []string {
	var out []string
	for _, s := range strings.Split(d.Setting(key, ""), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (d *DB) SetSettingList(key string, values []string) error {
	return d.SetSetting(key, strings.Join(values, ","))
}

// ---- whether the library changed ------------------------------------------------

// LibraryVersion changes whenever this player's own music changes: a song
// or folder added, changed or gone. Other players compare it with what they
// copied last, and only then fetch the library again. It starts afresh with
// every start of the player - they fetch once more then, which is cheaper
// than keeping a counter on disk in step with every write.
//
// Copying another player's library in does not change it: that music is not
// passed on (Export), and two players would otherwise fetch from each other
// forever, each copy a change for the other.
//
// While an own source is being scanned it stays as it was, and moves on
// once the last such scan has ended (Scanning): a scan commits folder by
// folder, and a share of 17 000 songs changed the version every two
// seconds for many minutes. Every other player fetched the library anew
// each time, and the copy, cancelled by the next change, never got to the
// end (14.12.2026). What is fetched meanwhile, for another reason (a
// player started), is the library as far as scanned, under the old
// version; the version moving on at the end fetches the rest.
func (d *DB) LibraryVersion() string {
	d.libMu.Lock()
	n := d.libShown
	d.libMu.Unlock()
	return strconv.FormatInt(d.started, 36) + "." + strconv.FormatInt(n, 36)
}

// libraryChanged counts a change to a source's music, unless the source is
// another player.
func (d *DB) libraryChanged(source int64) {
	if d.isPeer(source) {
		return
	}
	n := d.libGen.Add(1)
	d.libMu.Lock()
	if d.libScans == 0 {
		d.libShown = n
	}
	d.libMu.Unlock()
}

func (d *DB) isPeer(source int64) bool {
	var url string
	if err := d.sql.QueryRow(`SELECT url FROM sources WHERE id = ?`, source).Scan(&url); err == nil {
		_, peer := PeerOf(url)
		return peer
	}
	return false
}

// Scanning holds LibraryVersion back while an own source is scanned, until
// the returned function is called at the end of the scan. Copying another
// player's library holds nothing back: it does not change the version.
func (d *DB) Scanning(source int64) (done func()) {
	if d.isPeer(source) {
		return func() {}
	}
	d.libMu.Lock()
	d.libScans++
	d.libMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			d.libMu.Lock()
			if d.libScans--; d.libScans == 0 {
				d.libShown = d.libGen.Load()
			}
			d.libMu.Unlock()
		})
	}
}

// ---- the library as another player receives it --------------------------------

// Export is this player's own music, as another player copies it: the
// folders and files of its folder and share sources. Not passed on are
// radio stations (no files to fetch), music copied from other players (that
// comes from its owner directly, and passing it on would make loops), and
// above all no user names or passwords of shares.
type Export struct {
	Sources []ExportSource `json:"sources"`
	Folders []ExportFolder `json:"folders"`
	Tracks  []ExportTrack  `json:"tracks"`
}

// ExportSource is a source by its id and its name - the name of its top
// folder, never its URL, which may name a server and a share.
type ExportSource struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ExportFolder is a folder below a source's top folder.
type ExportFolder struct {
	Source int64  `json:"s"`
	Path   string `json:"p"`
	Name   string `json:"n"`
}

// ExportTrack is a song, with its silence bounds when they were measured
// (milliseconds: length, start, end), so the copy need not measure again.
type ExportTrack struct {
	Source   int64   `json:"s"`
	Path     string  `json:"p"`
	Filename string  `json:"f"`
	Artist   string  `json:"a,omitempty"`
	Title    string  `json:"t,omitempty"`
	Album    string  `json:"al,omitempty"`
	TrackNo  int     `json:"no,omitempty"`
	Size     int64   `json:"sz"`
	MTime    int64   `json:"mt"`
	Bounds   []int64 `json:"b,omitempty"`
}

// ownFiles picks the sources whose music is passed on (see Export).
const ownFiles = `url NOT LIKE 'multiplayer://%' AND url NOT LIKE 'http://%' AND url NOT LIKE 'https://%'`

func (d *DB) Export() (*Export, error) {
	ex := &Export{Sources: []ExportSource{}, Folders: []ExportFolder{}, Tracks: []ExportTrack{}}
	rows, err := d.sql.Query(`SELECT s.id, COALESCE(f.name, '') FROM sources s
		LEFT JOIN folders f ON f.source_id = s.id AND f.parent_id IS NULL
		WHERE ` + ownFiles + ` ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s ExportSource
		if err := rows.Scan(&s.ID, &s.Name); err != nil {
			rows.Close()
			return nil, err
		}
		ex.Sources = append(ex.Sources, s)
	}
	rows.Close()

	rows, err = d.sql.Query(`SELECT source_id, path, name FROM folders
		WHERE parent_id IS NOT NULL AND source_id IN (SELECT id FROM sources WHERE ` + ownFiles + `)
		ORDER BY source_id, path`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f ExportFolder
		if err := rows.Scan(&f.Source, &f.Path, &f.Name); err != nil {
			rows.Close()
			return nil, err
		}
		ex.Folders = append(ex.Folders, f)
	}
	rows.Close()

	rows, err = d.sql.Query(`SELECT source_id, path, filename, artist, title, album, track_no, size, mtime,
			duration_ms, audio_start_ms, audio_end_ms FROM tracks
		WHERE source_id IN (SELECT id FROM sources WHERE ` + ownFiles + `)
		ORDER BY source_id, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t ExportTrack
		var dur, start, end sql.NullInt64
		if err := rows.Scan(&t.Source, &t.Path, &t.Filename, &t.Artist, &t.Title, &t.Album, &t.TrackNo,
			&t.Size, &t.MTime, &dur, &start, &end); err != nil {
			return nil, err
		}
		if dur.Valid && start.Valid && end.Valid {
			t.Bounds = []int64{dur.Int64, start.Int64, end.Int64}
		}
		ex.Tracks = append(ex.Tracks, t)
	}
	return ex, rows.Err()
}

// OwnTrack finds a song this player passes on, by its source and path - what
// another player asks for when it plays one. Anything else is not found:
// the path comes from the network, and must name a song in the library, not
// any file the source could open.
func (d *DB) OwnTrack(source int64, path string) (Track, error) {
	ts, err := scanTracks(d.sql.Query(`SELECT `+trackCols+` FROM tracks t
		WHERE t.source_id = ? AND t.path = ? AND t.source_id IN (SELECT id FROM sources WHERE `+ownFiles+`)`,
		source, path))
	if err != nil {
		return Track{}, err
	}
	if len(ts) == 0 {
		return Track{}, sql.ErrNoRows
	}
	return ts[0], nil
}

// ---- other players as sources ---------------------------------------------------

// AddPeer makes another player a source, or finds the one it is already.
func (d *DB) AddPeer(instance, name string) (int64, error) {
	if _, err := d.sql.Exec(`INSERT INTO sources (url, name, added_at) VALUES (?, ?, ?)
		ON CONFLICT(url) DO NOTHING`, PeerURL(instance), name, time.Now().Unix()); err != nil {
		return 0, err
	}
	var id int64
	err := d.sql.QueryRow(`SELECT id FROM sources WHERE url = ?`, PeerURL(instance)).Scan(&id)
	return id, err
}

// PeerSource is the source that is another player, if it is one here.
func (d *DB) PeerSource(instance string) (Source, bool) {
	all, err := d.Sources()
	if err != nil {
		return Source{}, false
	}
	for _, s := range all {
		if s.URL == PeerURL(instance) {
			return s, true
		}
	}
	return Source{}, false
}

// SetPeerName follows another player's new name: the source and its top
// folder in the browser.
func (d *DB) SetPeerName(source int64, name string) error {
	if _, err := d.sql.Exec(`UPDATE sources SET name = ? WHERE id = ?`, name, source); err != nil {
		return err
	}
	if _, err := d.sql.Exec(`UPDATE folders SET name = ?, name_lc = ? WHERE source_id = ? AND parent_id IS NULL`,
		name, strings.ToLower(name), source); err != nil {
		return err
	}
	d.search.changed()
	return nil
}

// ---- naming a song between players ----------------------------------------------

// Key names a song the same way on every player: the player it belongs to
// and the path there, "<source id>/<path in the source>". A song copied
// from another player has exactly that as its path here (see the top of
// this file), so a key resolves without a table of its own.
type Key struct {
	Instance string `json:"i"`
	Path     string `json:"p"`
}

// keyCache keeps the keys asked for. A Walze sent to another player needs
// the key of every row, after every change and for everyone listening: a
// party of six with 300 songs on its Walze asked the database 1800 times
// for one step of the volume slider.
//
// An id names the same song for as long as the song is in the library. Once
// songs are removed SQLite gives their ids to new ones, so the keys are
// thrown away then; whoever else keeps songs by their id looks at Removals.
type keyCache struct {
	mu       sync.Mutex
	keys     map[int64]Key
	removals int64
}

func (c *keyCache) songsRemoved() {
	c.mu.Lock()
	c.keys = nil
	c.removals++
	c.mu.Unlock()
}

// Removals counts how often songs were removed from the library. Songs
// remembered by their id are only good while it stays the same.
func (d *DB) Removals() int64 {
	d.keys.mu.Lock()
	defer d.keys.mu.Unlock()
	return d.keys.removals
}

// KeyOf is the key of a song in this library.
func (d *DB) KeyOf(id int64) (Key, error) {
	c := &d.keys
	c.mu.Lock()
	k, ok := c.keys[id]
	before := c.removals
	c.mu.Unlock()
	if ok {
		return k, nil
	}
	k, err := d.readKey(id)
	if err != nil {
		return Key{}, err
	}
	c.mu.Lock()
	if c.removals == before { // else it may be the key of a song just removed
		if c.keys == nil {
			c.keys = map[int64]Key{}
		}
		c.keys[id] = k
	}
	c.mu.Unlock()
	return k, nil
}

func (d *DB) readKey(id int64) (Key, error) {
	var url, p string
	var src int64
	err := d.sql.QueryRow(`SELECT s.url, t.source_id, t.path FROM tracks t JOIN sources s ON s.id = t.source_id
		WHERE t.id = ?`, id).Scan(&url, &src, &p)
	if err != nil {
		return Key{}, err
	}
	if inst, ok := PeerOf(url); ok {
		return Key{Instance: inst, Path: p}, nil
	}
	return Key{Instance: d.InstanceID(), Path: strconv.FormatInt(src, 10) + "/" + p}, nil
}

// Resolve finds the song a key names in this library.
func (d *DB) Resolve(k Key) (int64, error) {
	var id int64
	var err error
	if k.Instance == d.InstanceID() {
		srcText, p, ok := strings.Cut(k.Path, "/")
		src, convErr := strconv.ParseInt(srcText, 10, 64)
		if !ok || convErr != nil {
			return 0, fmt.Errorf("not a song: %q", k.Path)
		}
		err = d.sql.QueryRow(`SELECT id FROM tracks WHERE source_id = ? AND path = ?`, src, p).Scan(&id)
	} else {
		err = d.sql.QueryRow(`SELECT t.id FROM tracks t JOIN sources s ON s.id = t.source_id
			WHERE s.url = ? AND t.path = ?`, PeerURL(k.Instance), k.Path).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("this song is not in the library here")
	}
	return id, err
}
