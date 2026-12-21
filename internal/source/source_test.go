package source

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want Location
		str  string
		name string
	}{
		{"file:///home/me/My Music/", Location{Scheme: "file", Path: "/home/me/My Music"}, "file:///home/me/My Music", "My Music"},
		{"smb://nas/Musik", Location{Scheme: "smb", Host: "nas", Share: "Musik"}, "smb://nas/Musik", "Musik"},
		{`smb://192.168.1.10:445/Musik\Rock/`, Location{Scheme: "smb", Host: "192.168.1.10:445", Share: "Musik", Path: "Rock"}, "smb://192.168.1.10:445/Musik/Rock", "Rock"},
		{"multiplayer://0123abcd", Location{Scheme: "multiplayer", Host: "0123abcd"}, "multiplayer://0123abcd", "0123abcd"},
		{"smb://nas/Musik/Züri West/Home Run", Location{Scheme: "smb", Host: "nas", Share: "Musik", Path: "Züri West/Home Run"}, "smb://nas/Musik/Züri West/Home Run", "Home Run"},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got != c.want || got.String() != c.str || got.Name() != c.name {
			t.Fatalf("%s: got %+v %q %q", c.in, got, got.String(), got.Name())
		}
		// What the Sources tab shows parses back to the same place.
		if again, _ := Parse(got.String()); again != got {
			t.Fatalf("%s does not round-trip: %+v", c.in, again)
		}
	}
	for _, bad := range []string{"smb://nas", "smb:///share", "http://x", "/home/me", "multiplayer://"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("%s: accepted", bad)
		}
	}
}
