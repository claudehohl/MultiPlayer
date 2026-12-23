package netapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/player"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// steered is a player with three songs in its library and a server to
// steer it. The songs have no files: nothing here plays, it is about the
// Walze and the buttons.
func steered(t *testing.T) (*db.DB, *player.Player, string) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	src, _ := d.AddSource("file:///nowhere", "", "")
	b, _ := d.BeginFolder(src, 0, "", "m", 1)
	for _, n := range []string{"a", "b", "c"} {
		b.Put(db.Track{Path: n + ".mp3", Filename: n + ".mp3", Title: strings.ToUpper(n), Size: 1, MTime: 1})
	}
	b.Commit()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	eng := audio.NewEngine()
	p := player.New(ctx, d, eng, quiet)
	srv, err := Start(ctx, "127.0.0.1:0", d, p, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	return d, p, "http://127.0.0.1:" + strconv.Itoa(srv.Port())
}

func post(t *testing.T, base string, c Command) int {
	t.Helper()
	body, _ := json.Marshal(c)
	resp, err := http.Post(base+"/api/control", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func key(t *testing.T, d *db.DB, path string) db.Key {
	t.Helper()
	tr, err := d.OwnTrack(1, path)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := d.KeyOf(tr.ID)
	return k
}

func TestControl(t *testing.T) {
	d, p, base := steered(t)
	if code := post(t, base, Command{Op: "append", Keys: []db.Key{key(t, d, "a.mp3"), key(t, d, "b.mp3"), {Instance: "x", Path: "1/none"}}}); code != http.StatusNoContent {
		t.Fatalf("append: %d", code)
	}
	v := p.View()
	if len(v.Rows) != 2 || v.Rows[0].Track.Title != "A" {
		t.Fatalf("Walze after append: %+v", v.Rows)
	}
	// A row moved with an old revision is refused, with the current one done.
	if code := post(t, base, Command{Op: "move", Rev: v.Rev - 1, I: 0, To: 1}); code != http.StatusConflict {
		t.Fatalf("stale move: %d", code)
	}
	if code := post(t, base, Command{Op: "move", Rev: v.Rev, I: 0, To: 1}); code != http.StatusNoContent {
		t.Fatalf("move: %d", code)
	}
	if v := p.View(); v.Rows[0].Track.Title != "B" {
		t.Fatalf("not moved: %+v", v.Rows)
	}
	if code := post(t, base, Command{Op: "volume", V: 0.25}); code != http.StatusNoContent || p.Volume() != 0.25 {
		t.Fatalf("volume: %d, %v", code, p.Volume())
	}
	if code := post(t, base, Command{Op: "playNow", Key: db.Key{Instance: "x", Path: "1/none"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown song: %d", code)
	}
	if code := post(t, base, Command{Op: "dance"}); code != http.StatusBadRequest {
		t.Fatalf("unknown command: %d", code)
	}

	// The state as another player sees it, keys included.
	resp, err := http.Get(base + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	var st State
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if len(st.Rows) != 2 || st.Rows[1].Key != key(t, d, "a.mp3") || st.Volume != 0.25 {
		t.Fatalf("state %+v", st)
	}
}

// The event stream sends the state at once and again after a change.
func TestEvents(t *testing.T) {
	d, p, base := steered(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 1<<20)
	next := func() State {
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var st State
				if err := json.Unmarshal([]byte(data), &st); err != nil {
					t.Fatal(err)
				}
				return st
			}
		}
		t.Fatal("stream ended: ", sc.Err())
		return State{}
	}
	if st := next(); len(st.Rows) != 0 {
		t.Fatalf("first state %+v", st)
	}
	tr, _ := d.OwnTrack(1, "c.mp3")
	p.Append([]int64{tr.ID})
	if st := next(); len(st.Rows) != 1 || st.Rows[0].Title != "C" {
		t.Fatalf("after append %+v", st)
	}
}

// A web page open in a browser at home must not press the buttons.
func TestWebPagesAreRefused(t *testing.T) {
	_, p, base := steered(t)
	was := p.Volume()
	req, _ := http.NewRequest(http.MethodPost, base+"/api/control", strings.NewReader(`{"op":"volume","v":1}`))
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || p.Volume() != was {
		t.Errorf("%s, volume %v (was %v)", resp.Status, p.Volume(), was)
	}
}
