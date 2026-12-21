package source

import "testing"

// A folder picked on Windows arrives as file://C:\Users\me\Music; the drive
// has to stay at the front of the path, and survive the round trip through
// the Sources tab.
func TestParseWindowsDrive(t *testing.T) {
	cases := []struct {
		in   string
		want string
		name string
	}{
		{`file://C:\Users\me\My Music\`, "C:/Users/me/My Music", "My Music"},
		{"file:///D:/Musik", "D:/Musik", "Musik"},
		{`file://E:\`, "E:/", "E:"},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got.Path != c.want || got.Name() != c.name {
			t.Fatalf("%s: got %q %q", c.in, got.Path, got.Name())
		}
		if again, _ := Parse(got.String()); again != got {
			t.Fatalf("%s does not round-trip: %+v", c.in, again)
		}
	}
}
