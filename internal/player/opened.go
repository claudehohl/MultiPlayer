package player

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/scan"
)

// OpenFile plays a file from outside the library at once, like a song double
// tapped in it: what plays comes back afterwards, what was paused comes back
// paused, and with nothing current nothing follows it.
func (p *Player) OpenFile(path string) {
	t := openedTrack(path)
	// The song that was current before a restart must be back first, or
	// it would find this one playing and give up its place.
	<-p.restored
	defer p.chose()
	p.do(func() {
		id := p.addOpened(t)
		p.log.Info("playing an opened file", "path", path)
		if !p.w.HasCurrent() {
			p.lone = id
		}
		mode := audio.Replace
		if p.w.StartSpont(id) {
			mode = audio.Interrupt
		}
		p.start(id, mode)
		p.saveSoon()
	})
	if p.OnOpen != nil {
		p.OnOpen()
	}
}

// AppendFiles puts files from outside the library - dropped on the window -
// at the end of the Walze. A folder brings the songs in it and below it, in
// the order of their paths. Like an opened file, they are not kept over a
// restart. It reports how many songs it added.
func (p *Player) AppendFiles(paths []string) int {
	var files []string
	for _, path := range paths {
		files = append(files, playableUnder(path)...)
	}
	if len(files) == 0 {
		return 0
	}
	// Reading the tags of a whole album off a slow disk takes a moment, so
	// several files are read at once - a few, not all: a big folder would
	// otherwise open thousands of files together. Each lands in its own
	// slot, so the order stays.
	tracks := make([]db.Track, len(files))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, f := range files {
		slots <- struct{}{}
		wg.Go(func() {
			tracks[i] = openedTrack(f)
			<-slots
		})
	}
	wg.Wait()
	<-p.restored
	p.do(func() {
		ids := make([]int64, len(tracks))
		for i, t := range tracks {
			ids[i] = p.addOpened(t)
		}
		p.log.Info("appending dropped files", "songs", len(ids))
		p.lone = 0 // there is something to follow it now
		p.w.Append(ids)
		p.afterEdit()
	})
	return len(files)
}

// playableUnder lists the playable files at path: the file itself, or every
// one in a folder and its subfolders, sorted.
func playableUnder(path string) []string {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if !fi.IsDir() {
		if audio.Supported(path) {
			return []string{path}
		}
		return nil
	}
	var out []string
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && audio.Supported(p) {
			out = append(out, p)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// openedTrack describes a file from outside the library, by its tags where
// it has them.
func openedTrack(path string) db.Track {
	t := db.Track{Path: path, Filename: filepath.Base(path)}
	if f, err := os.Open(path); err == nil {
		scan.ReadTags(f, &t)
		f.Close()
	}
	return t
}

// addOpened gives a file from outside the library its id - a negative one,
// never stored. Under lock.
func (p *Player) addOpened(t db.Track) int64 {
	p.lastOpened--
	t.ID = p.lastOpened
	p.opened[t.ID] = t.Path
	p.cache[t.ID] = t
	return t.ID
}
