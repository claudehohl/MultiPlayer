package source

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type localFS struct{ root string }

func openLocal(root string) (FS, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	return localFS{root: root}, nil
}

func (f localFS) abs(name string) string {
	return filepath.Join(f.root, filepath.FromSlash(name))
}

func (f localFS) ReadDir(dir string) ([]Entry, error) {
	des, err := os.ReadDir(f.abs(dir))
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		// os.Stat rather than de.Info, so a symlink counts as what it points
		// to. Music collections are full of linked folders.
		st, err := os.Stat(filepath.Join(f.abs(dir), de.Name()))
		if err != nil {
			continue // a dangling link is not worth failing the scan over
		}
		out = append(out, Entry{Name: de.Name(), Dir: st.IsDir(), Size: st.Size(), ModTime: st.ModTime()})
	}
	return out, nil
}

func (f localFS) Open(name string) (io.ReadSeekCloser, error) { return os.Open(f.abs(name)) }

func (f localFS) Close() error { return nil }
