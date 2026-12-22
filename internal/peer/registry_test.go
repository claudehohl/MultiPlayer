package peer

import (
	"net"
	"testing"
	"time"
)

func kinds(evs []Event) []EventKind {
	var out []EventKind
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

func TestRegistry(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRegistry("me", func() time.Time { return now })
	ip := net.ParseIP("192.168.1.5")

	if evs := r.Heard(Announce{ID: "me", Name: "Me", Port: 1}, ip); evs != nil {
		t.Fatalf("own beacon: %v", evs)
	}
	ws := Announce{ID: "ws", Name: "Workstation", Port: 47100, Lib: "a"}
	if k := kinds(r.Heard(ws, ip)); len(k) != 1 || k[0] != Found {
		t.Fatalf("first beacon: %v", k)
	}
	if p, _ := r.Get("ws"); p.Addr != "192.168.1.5:47100" || !p.Online {
		t.Fatalf("peer %+v", p)
	}
	if evs := r.Heard(ws, ip); evs != nil {
		t.Fatalf("the same beacon again: %v", evs)
	}
	ws.Name, ws.Lib = "Büro", "b"
	if k := kinds(r.Heard(ws, ip)); len(k) != 2 || k[0] != Renamed || k[1] != Library {
		t.Fatalf("renamed with a new library: %v", k)
	}

	now = now.Add(offlineAfter - time.Second)
	if evs := r.Sweep(); evs != nil {
		t.Fatalf("offline too early: %v", evs)
	}
	now = now.Add(2 * time.Second)
	if k := kinds(r.Sweep()); len(k) != 1 || k[0] != Lost {
		t.Fatalf("not offline after silence: %v", k)
	}
	if evs := r.Sweep(); evs != nil {
		t.Fatalf("lost twice: %v", evs)
	}
	// Back again: found, even with the old library.
	if k := kinds(r.Heard(ws, ip)); len(k) != 1 || k[0] != Found {
		t.Fatalf("back: %v", k)
	}
	if k := kinds(r.Heard(Announce{ID: "ws", Port: 47100, Bye: true}, ip)); len(k) != 1 || k[0] != Lost {
		t.Fatalf("bye: %v", k)
	}
	if all := r.All(); len(all) != 1 || all[0].Online {
		t.Fatalf("all: %+v", all)
	}
}

// A player whose beacon comes but whose port does not answer is found, but
// not usable; once its port answers it is usable again, and each change is
// told once.
func TestReach(t *testing.T) {
	r := NewRegistry("me", nil)
	ip := net.ParseIP("192.168.1.5")
	if evs := r.Reach("ws", "blocked"); evs != nil {
		t.Fatalf("unknown player: %v", evs)
	}
	r.Heard(Announce{ID: "ws", Name: "Workstation", Port: 47100}, ip)
	if p, _ := r.Get("ws"); !p.Usable() {
		t.Fatal("not asked yet counts as usable")
	}
	if k := kinds(r.Reach("ws", "blocked")); len(k) != 1 || k[0] != Unreachable {
		t.Fatalf("blocked: %v", k)
	}
	if p, _ := r.Get("ws"); p.Usable() || !p.Online {
		t.Fatalf("blocked player %+v", p)
	}
	if evs := r.Reach("ws", "still blocked"); evs != nil {
		t.Fatalf("no change: %v", evs)
	}
	if k := kinds(r.Reach("ws", "")); len(k) != 1 || k[0] != Reachable {
		t.Fatalf("open again: %v", k)
	}
	if p, _ := r.Get("ws"); !p.Usable() {
		t.Fatal("open player not usable")
	}
}

// A player started again under the same id is found anew, even when its
// Bye was lost; an answer without a run (from /api/info) is not a restart.
func TestRestart(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRegistry("me", func() time.Time { return now })
	ip := net.ParseIP("192.168.1.5")
	a := Announce{ID: "ws", Name: "Workstation", Port: 47100, Run: "one"}
	r.Heard(a, ip)
	r.Reach("ws", "blocked")
	if evs := r.Heard(Announce{ID: "ws", Name: "Workstation", Port: 47100}, ip); evs != nil {
		t.Fatalf("answer without a run: %v", evs)
	}
	if evs := r.Heard(a, ip); evs != nil {
		t.Fatalf("the same run again: %v", evs)
	}
	a.Run, a.Port = "two", 47101
	if k := kinds(r.Heard(a, ip)); len(k) != 1 || k[0] != Found {
		t.Fatalf("restarted: %v", k)
	}
	if p, _ := r.Get("ws"); p.Addr != "192.168.1.5:47101" || p.Unreachable != "" || !p.Usable() {
		t.Fatalf("restarted player %+v", p)
	}
}

// A player whose beacons stop but whose port answers stays online.
func TestAnswered(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRegistry("me", func() time.Time { return now })
	a, ip := Announce{ID: "ws", Name: "Workstation", Port: 47100}, net.ParseIP("192.168.1.5")
	r.Heard(a, ip)
	if late := r.Late(7 * time.Second); len(late) != 0 {
		t.Fatalf("late at once: %+v", late)
	}
	for range 10 {
		now = now.Add(8 * time.Second)
		if late := r.Late(7 * time.Second); len(late) != 1 {
			t.Fatalf("not late: %+v", late)
		}
		if evs := r.Answered(a, ip); evs != nil {
			t.Fatalf("nothing changed: %v", evs)
		}
		if evs := r.Sweep(); evs != nil {
			t.Fatalf("lost although its port answers: %v", evs)
		}
	}
	// Where no beacon gets through, the answers are all there is: a new
	// library must be heard of from them.
	a.Lib = "2"
	if k := kinds(r.Answered(a, ip)); len(k) != 1 || k[0] != Library {
		t.Fatalf("new library: %v", k)
	}
	now = now.Add(offlineAfter + time.Second)
	if k := kinds(r.Sweep()); len(k) != 1 || k[0] != Lost {
		t.Fatalf("not lost: %v", k)
	}
	r.Answered(a, ip)
	if p, _ := r.Get("ws"); p.Online {
		t.Fatal("an answer brought a lost player back")
	}
}

// TestOffers: a player that starts passing on its program, or runs another
// (found by address, whose answers say no run), is told about; the same
// again is not.
func TestOffers(t *testing.T) {
	r := NewRegistry("me", nil)
	ip := net.ParseIP("192.168.1.5")
	pi := Announce{ID: "pi", Name: "Pi", Port: 47100, Ver: "2026-12-12.1000"}
	r.Heard(pi, ip)
	pi.Upd = "linux-arm64"
	if k := kinds(r.Heard(pi, ip)); len(k) != 1 || k[0] != Offers {
		t.Fatalf("passing on its program: %v", k)
	}
	if p, _ := r.Get("pi"); p.Upd != "linux-arm64" {
		t.Fatalf("peer %+v", p)
	}
	if evs := r.Heard(pi, ip); evs != nil {
		t.Fatalf("the same again: %v", evs)
	}
	pi.Ver = "2026-12-12.2000"
	if k := kinds(r.Heard(pi, ip)); len(k) != 1 || k[0] != Offers {
		t.Fatalf("another version: %v", k)
	}
}
