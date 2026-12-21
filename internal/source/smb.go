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
	// smbMaxIdle is how many connections are kept open between uses: as many
	// as the scanner has tag readers, so a scan does not dial per file.
	smbMaxIdle = 16
)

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
	sess, err := d.Dial(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	share, err := sess.Mount(f.loc.Share)
	if err != nil {
		sess.Logoff()
		conn.Close()
		return nil, err
	}
	return &smbConn{conn: conn, sess: sess, share: share}, nil
}

func (c *smbConn) close() {
	c.share.Umount()
	c.sess.Logoff()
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
// and the retry should not pick one of those up.
func (f *smbFS) dropIdle() {
	f.mu.Lock()
	idle := f.idle
	f.idle = nil
	f.mu.Unlock()
	for _, c := range idle {
		c.close()
	}
}

// with runs op on a connection of its own, and once more on a fresh one if
// the first attempt failed for any reason other than the file itself. On
// success the connection is handed to the caller, who gives it back with put
// (Open keeps it until the file is closed); on error it is dealt with here.
func (f *smbFS) with(op func(*smb2.Share) error) (*smbConn, error) {
	for attempt := 0; ; attempt++ {
		c, err := f.get()
		if err == nil {
			err = op(c.share)
			if err == nil {
				return c, nil
			}
		}
		fileErr := badName(err) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission)
		if c != nil {
			if fileErr {
				f.put(c) // the connection is fine, the name was not
			} else {
				c.close()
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

func (s *smbFile) Close() error {
	err := s.File.Close()
	if err != nil {
		s.c.close()
	} else {
		s.fs.put(s.c)
	}
	return err
}

func (f *smbFS) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.dropIdle()
	return nil
}
