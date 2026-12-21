package audio

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"strings"
	"unicode/utf8"
)

// A radio station that is asked to (the request header Icy-MetaData: 1) puts
// a block of metadata into its stream every icy-metaint bytes: one length
// byte, times 16, then text like
//
//	StreamTitle='Artist - Title';StreamUrl='';
//
// padded with zeros. The decoder must never see those blocks.

// icyReader hands on the audio of a stream and takes the metadata out.
type icyReader struct {
	r        io.Reader
	every    int // icy-metaint: audio bytes between two blocks
	left     int // audio bytes until the next block
	onTitle  func(string)
	lastMeta string
}

func newICYReader(r io.Reader, every int, onTitle func(string)) io.Reader {
	if every <= 0 {
		return r
	}
	return &icyReader{r: r, every: every, left: every, onTitle: onTitle}
}

func (c *icyReader) Read(p []byte) (int, error) {
	if c.left == 0 {
		if err := c.meta(); err != nil {
			return 0, err
		}
		c.left = c.every
	}
	if len(p) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= n
	return n, err
}

// meta reads one metadata block.
func (c *icyReader) meta() error {
	var l [1]byte
	if _, err := io.ReadFull(c.r, l[:]); err != nil {
		return err
	}
	if l[0] == 0 {
		return nil // nothing new: most blocks are empty
	}
	buf := make([]byte, int(l[0])*16)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return err
	}
	m := string(bytes.TrimRight(buf, "\x00"))
	if m == c.lastMeta {
		return nil
	}
	c.lastMeta = m
	if t, ok := streamTitle(m); ok && c.onTitle != nil {
		c.onTitle(t)
	}
	return nil
}

// streamTitle finds StreamTitle in a metadata block. Stations send UTF-8 or
// Latin-1 without saying which; text that is not valid UTF-8 is taken for
// Latin-1, which gets the umlauts right in both cases.
func streamTitle(m string) (string, bool) {
	const key = "StreamTitle='"
	i := strings.Index(m, key)
	if i < 0 {
		return "", false
	}
	v := m[i+len(key):]
	// The value ends at "';", not at the first quote: titles have
	// apostrophes ("Don't Stop").
	if j := strings.Index(v, "';"); j >= 0 {
		v = v[:j]
	} else {
		v = strings.TrimSuffix(v, "'")
	}
	if !utf8.ValidString(v) {
		v = latin1(v)
	}
	return strings.TrimSpace(v), true
}

// latin1 reads s as ISO 8859-1, where every byte is the character of the same
// number.
func latin1(s string) string {
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return string(r)
}

// icyConn lets Go's HTTP client talk to old SHOUTcast servers, which answer
// "ICY 200 OK" where HTTP says "HTTP/1.0 200 OK". The rest of their answer is
// HTTP, so the first word is all that needs changing.
type icyConn struct {
	net.Conn
	r     *bufio.Reader
	first bool
	rest  []byte
}

func newICYConn(c net.Conn) net.Conn { return &icyConn{Conn: c, r: bufio.NewReader(c), first: true} }

func (c *icyConn) Read(p []byte) (int, error) {
	if c.first {
		c.first = false
		if head, err := c.r.Peek(4); err == nil && string(head) == "ICY " {
			c.r.Discard(4)
			c.rest = []byte("HTTP/1.0 ")
		}
	}
	if len(c.rest) > 0 {
		n := copy(p, c.rest)
		c.rest = c.rest[n:]
		return n, nil
	}
	return c.r.Read(p)
}
