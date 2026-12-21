package scan

import (
	"bytes"
	"io"
	"testing"
)

func TestTagWindow(t *testing.T) {
	data := make([]byte, tagHead+tagTail+1000)
	w := newTagWindow(bytes.NewReader(data))
	// The whole head reads, and not a byte more.
	if n, err := io.CopyN(io.Discard, w, tagHead+10); n != tagHead || err != errTagWindow {
		t.Fatalf("head: read %d, %v", n, err)
	}
	// The end reads after a seek, the way ID3v1 is found.
	if _, err := w.Seek(-128, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(w); len(b) != 128 || err != nil {
		t.Fatalf("tail: read %d, %v", len(b), err)
	}
	// The middle does not.
	w.Seek(tagHead+10, io.SeekStart)
	if n, err := w.Read(make([]byte, 10)); n != 0 || err != errTagWindow {
		t.Fatalf("middle: read %d, %v", n, err)
	}
	// A small file is not wrapped at all.
	if _, ok := newTagWindow(bytes.NewReader(make([]byte, 100))).(*tagWindow); ok {
		t.Fatal("small file wrapped")
	}
}
