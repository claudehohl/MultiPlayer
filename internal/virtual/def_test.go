package virtual

import "testing"

func TestLeadsTerm(t *testing.T) {
	for _, c := range []struct {
		list, vp string
		term     int64
		ok       bool
	}{
		{"", "aa", 0, false},
		{"aa:3", "aa", 3, true},
		{"aa:3,bb:12", "bb", 12, true},
		{"aa", "aa", 0, true}, // a version before terms
		{"aaa:2", "aa", 0, false},
		{"aa:2", "", 0, false},
	} {
		term, ok := leadsTerm(c.list, c.vp)
		if term != c.term || ok != c.ok {
			t.Errorf("leadsTerm(%q, %q) = %d, %v; want %d, %v", c.list, c.vp, term, ok, c.term, c.ok)
		}
	}
}

func TestPickLeader(t *testing.T) {
	ws := candidate{id: "a5"}
	laptop := candidate{id: "e2"}
	phone := candidate{id: "0f", mobile: true}
	lead := func(c candidate, term int64) candidate { c.leads, c.term = true, term; return c }
	for _, c := range []struct {
		name string
		cs   []candidate
		want string
	}{
		{"nobody online", nil, ""},
		{"nobody leads: smallest id, not the phone", []candidate{phone, ws, laptop}, "a5"},
		{"nobody leads, only the phone", []candidate{phone}, "0f"},
		{"one leads", []candidate{phone, ws, lead(laptop, 2)}, "e2"},
		{"the newer term wins", []candidate{lead(ws, 3), lead(laptop, 4)}, "e2"},
		{"same term: smallest id", []candidate{lead(laptop, 4), lead(ws, 4)}, "a5"},
		{"a phone back from its pocket with a newer term loses", []candidate{lead(phone, 6), lead(ws, 5)}, "a5"},
		{"a phone that leads alone keeps it", []candidate{lead(phone, 6), ws, laptop}, "0f"},
		{"two phones: the newer term", []candidate{lead(phone, 3), lead(candidate{id: "ff", mobile: true}, 4)}, "ff"},
	} {
		if got := pickLeader(c.cs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
