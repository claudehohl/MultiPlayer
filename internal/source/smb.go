package source

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"
)

// smbFS talks SMB2/3 itself instead of mounting the share. A mount needs root
// or an fstab entry, and a share that disappears takes a mounted filesystem -
// and every process reading it - down into uninterruptible sleep. Here a dead
// share is just an error.
//
// A share also goes away on its own: the PC it is on sleeps, the router drops
// idle connections. Every call therefore retries once on a fresh connection.
//
// Each connection serves one caller at a time, taken from a small pool. The
// scanner reads tags in parallel, and go-smb2 does not survive that on a
// single connection: with a dozen requests in flight the server starts
// answering STATUS_INVALID_PARAMETER, and the library's receive loop can
// panic on a truncated reply - which would take the whole player down.
type smbFS struct {
	loc  Location
	cred Credentials

	mu     sync.Mutex
	idle   []*smbConn
	closed bool
}

type smbConn struct {
	conn  net.Conn
	sess  *smb2.Session
	share *smb2.Share
}

const (
	smbDialTimeout = 5 * time.Second
	// smbMaxIdle is how many connections are kept open between uses: more
	// than a scan's tag readers and the songs open at once need, so neither
	// dials per file.
	smbMaxIdle = 16
	// smbStall is how long the server may take over one call before the
	// connection counts as dead. A PC that went to sleep leaves it open, and
	// the system takes a quarter of an hour to give up on it; go-smb2 waits
	// all that time. Longer than disks that have to spin up first take.
	smbStall = 15 * time.Second
	// smbBye is how long taking leave of the server may take.
	smbBye = 2 * time.Second
)

// watch runs one call on a connection and closes the connection if it takes
// longer than limit: go-smb2 then ends the call with an error.
func watch(c net.Conn, limit time.Duration, call func()) {
	t := time.AfterFunc(limit, func() { c.Close() })
	defer t.Stop()
	call()
}

func openSMB(loc Location, cred Credentials) (FS, error) {
	f := &smbFS{loc: loc, cred: cred}
	c, err := f.dial()
	if err != nil {
		return nil, err
	}
	f.put(c)
	return f, nil
}

func (f *smbFS) dial() (*smbConn, error) {
	addr := f.loc.Host
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "445")
	}
	conn, err := net.DialTimeout("tcp", addr, smbDialTimeout)
	if err != nil {
		return nil, err
	}
	user, domain := f.cred.User, ""
	if i := strings.IndexAny(user, `\/`); i >= 0 {
		domain, user = user[:i], user[i+1:]
	}
	if user == "" {
		user = "guest"
	}
	d := &smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: user, Password: f.cred.Password, Domain: domain}}
	c := &smbConn{conn: conn}
	watch(conn, smbStall, func() {
		if c.sess, err = d.Dial(conn); err != nil {
			return
		}
		if c.share, err = c.sess.Mount(f.loc.Share); err != nil {
			c.sess.Logoff()
		}
	})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *smbConn) close() {
	watch(c.conn, smbBye, func() {
		c.share.Umount()
		c.sess.Logoff()
	})
	c.conn.Close()
}

// get hands out an idle connection, or dials a new one.
func (f *smbFS) get() (*smbConn, error) {
	f.mu.Lock()
	if n := len(f.idle); n > 0 {
		c := f.idle[n-1]
		f.idle = f.idle[:n-1]
		f.mu.Unlock()
		return c, nil
	}
	f.mu.Unlock()
	return f.dial()
}

// put gives a connection that is known to work back to the pool.
func (f *smbFS) put(c *smbConn) {
	f.mu.Lock()
	if !f.closed && len(f.idle) < smbMaxIdle {
		f.idle = append(f.idle, c)
		f.mu.Unlock()
		return
	}
	f.mu.Unlock()
	c.close()
}

// dropIdle closes every idle connection. After one connection failed the
// others are most likely dead too - the PC slept, the router forgot them -
// and the retry should not pick one of those up. Nor should it wait for
// them: they are closed without taking leave.
func (f *smbFS) dropIdle() {
	for _, c := range f.takeIdle() {
		c.conn.Close()
	}
}

func (f *smbFS) takeIdle() []*smbConn {
	f.mu.Lock()
	defer f.mu.Unlock()
	idle := f.idle
	f.idle = nil
	return idle
}

// with runs op on a connection of its own, and once more on a fresh one if
// the first attempt failed for any reason other than the file itself. On
// success the connection is handed to the caller, who gives it back with put
// (Open keeps it until the file is closed); on error it is dealt with here.
func (f *smbFS) with(op func(*smb2.Share) error) (*smbConn, error) {
	for attempt := 0; ; attempt++ {
		c, err := f.get()
		if err == nil {
			watch(c.conn, smbStall, func() { err = op(c.share) })
			if err == nil {
				return c, nil
			}
		}
		fileErr := badName(err) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission)
		if c != nil {
			if fileErr {
				f.put(c) // the connection is fine, the name was not
			} else {
				c.conn.Close() // no leave taken: it does not answer
				f.dropIdle()
			}
		}
		if badName(err) {
			return nil, fmt.Errorf("%w: %w", ErrBadName, err)
		}
		if fileErr || attempt == 1 {
			return nil, err
		}
	}
}

// statusObjectNameInvalid is STATUS_OBJECT_NAME_INVALID. A Samba server lists
// names from a Linux disk that Windows rules forbid - a trailing dot or
// space, a colon or question mark - and then refuses to open them by that
// name. go-smb2 keeps its status constants internal.
const statusObjectNameInvalid = 0xC0000033

func badName(err error) bool {
	var re *smb2.ResponseError
	return errors.As(err, &re) && re.Code == statusObjectNameInvalid
}

func (f *smbFS) full(name string) string {
	return strings.TrimLeft(path.Join(f.loc.Path, name), "/")
}

func (f *smbFS) ReadDir(dir string) ([]Entry, error) {
	var out []Entry
	c, err := f.with(func(s *smb2.Share) error {
		fis, err := s.ReadDir(f.full(dir))
		if err != nil {
			return err
		}
		out = make([]Entry, 0, len(fis))
		for _, fi := range fis {
			out = append(out, Entry{Name: fi.Name(), Dir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	f.put(c)
	return out, nil
}

func (f *smbFS) Open(name string) (io.ReadSeekCloser, error) {
	var file *smb2.File
	c, err := f.with(func(s *smb2.Share) (err error) {
		file, err = s.Open(f.full(name))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &smbFile{File: file, fs: f, c: c}, nil
}

// smbFile keeps its connection to itself until it is closed.
type smbFile struct {
	*smb2.File
	fs *smbFS
	c  *smbConn
}

func (s *smbFile) Read(p []byte) (n int, err error) {
	watch(s.c.conn, smbStall, func() { n, err = s.File.Read(p) })
	return n, err
}

// Seek asks the server for the size when it is from the end.
func (s *smbFile) Seek(off int64, whence int) (pos int64, err error) {
	watch(s.c.conn, smbStall, func() { pos, err = s.File.Seek(off, whence) })
	return pos, err
}

func (s *smbFile) Close() (err error) {
	watch(s.c.conn, smbBye, func() { err = s.File.Close() })
	if err != nil {
		s.c.conn.Close()
	} else {
		s.fs.put(s.c)
	}
	return err
}

func (f *smbFS) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	for _, c := range f.takeIdle() {
		c.close()
	}
	return nil
}
