package scan

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

// errUnchanged ends the copy of a player's library that has not changed
// since the last one: nothing is written, nothing swept.
var errUnchanged = errors.New("library unchanged")

// libraryClient waits longer than for a song: the library of a big
// collection is a few megabytes, and a Pi on WLAN builds and sends it slowly.
var libraryClient = &http.Client{Timeout: 2 * time.Minute}

func etagKey(src int64) string { return "peer_etag_" + strconv.FormatInt(src, 10) }

// peer copies another player's library into this one. It is laid out under
// a top folder with the player's name: below it one folder per source of
// that player, and below those the folders as they are there. Every path
// here starts with the owner's source id, which keeps two of its sources
// apart and is what the owner is asked for when a song plays (db/net.go).
//
// Songs that did not change - same size and time - are only marked as seen,
// as when a folder is scanned: a copy of a big library that changed in one
// song costs the reading, not the writing.
func (w *walker) peer() error {
	id, _ := db.PeerOf(w.src.URL)
	addr, who, ok := source.PeerAddr(id)
	if !ok {
		if who == "" {
			who = w.src.Name
		}
		return source.ErrOffline{Name: who}
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodGet, "http://"+addr+"/api/library", nil)
	if err != nil {
		return err
	}
	// Only with something copied already: a source made anew - the player
	// hidden and shown again - may have the id of an old one, and its old
	// ETag would leave it empty.
	if etag := w.s.db.Setting(etagKey(w.src.ID), ""); etag != "" && w.src.Tracks > 0 {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := libraryClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return errUnchanged
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New("the player answers " + resp.Status)
	}
	var ex db.Export
	if err := json.NewDecoder(resp.Body).Decode(&ex); err != nil {
		return err
	}

	name := strings.TrimSpace(w.src.Name)
	if name == "" {
		name = who
	}
	b, err := w.s.db.BeginFolder(w.src.ID, 0, "", name, w.gen)
	if err != nil {
		return err
	}
	if err := b.Commit(); err != nil {
		return err
	}
	ids := map[string]int64{"": b.ID}

	// Every folder, parents before children: the owner's sources, its
	// folders, and any folder a song is in that the list missed.
	names := map[string]string{}
	for _, s := range ex.Sources {
		names[strconv.FormatInt(s.ID, 10)] = s.Name
	}
	for _, f := range ex.Folders {
		names[local(f.Source, f.Path)] = f.Name
	}
	songs := map[string][]db.ExportTrack{}
	for _, t := range ex.Tracks {
		dir := path.Dir(t.Path)
		if dir == "." {
			dir = ""
		}
		songs[local(t.Source, dir)] = append(songs[local(t.Source, dir)], t)
		for d := local(t.Source, dir); d != ""; d = parent(d) {
			if _, ok := names[d]; !ok {
				names[d] = path.Base(d)
			}
		}
	}
	folders := make([]string, 0, len(names))
	for f := range names {
		folders = append(folders, f)
	}
	slices.SortFunc(folders, func(a, b string) int {
		if d := strings.Count(a, "/") - strings.Count(b, "/"); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})

	for _, f := range folders {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		parentID, ok := ids[parent(f)]
		if !ok {
			parentID = ids[""]
		}
		name := names[f]
		if name == "" {
			name = path.Base(f)
		}
		b, err := w.s.db.BeginFolder(w.src.ID, parentID, f, name, w.gen)
		if err != nil {
			return err
		}
		ids[f] = b.ID
		known, err := b.Known()
		if err != nil {
			b.Rollback()
			return err
		}
		for _, t := range songs[f] {
			p := local(t.Source, t.Path)
			if k, ok := known[p]; ok && k.Size == t.Size && k.MTime == t.MTime {
				err = b.Touch(k.ID)
			} else {
				err = b.Put(copied(p, t))
			}
			if err != nil {
				b.Rollback()
				return err
			}
			w.tracks++
		}
		if err := b.Commit(); err != nil {
			return err
		}
		w.report(true, name)
	}
	if etag := resp.Header.Get("ETag"); etag != "" {
		w.s.db.SetSetting(etagKey(w.src.ID), etag)
	}
	return nil
}

// local is the path here of a folder or song of the owner's source src.
func local(src int64, p string) string {
	s := strconv.FormatInt(src, 10)
	if p == "" {
		return s
	}
	return s + "/" + p
}

func parent(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

func copied(p string, t db.ExportTrack) db.Track {
	out := db.Track{Path: p, Filename: t.Filename, Artist: t.Artist, Title: t.Title, Album: t.Album,
		TrackNo: t.TrackNo, Size: t.Size, MTime: t.MTime}
	if len(t.Bounds) == 3 {
		ms := time.Millisecond
		out.Bounds = &db.Bounds{Duration: time.Duration(t.Bounds[0]) * ms,
			Start: time.Duration(t.Bounds[1]) * ms, End: time.Duration(t.Bounds[2]) * ms}
	}
	return out
}
