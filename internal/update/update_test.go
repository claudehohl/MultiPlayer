package update

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/download/MultiPlayer.json" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"version":"0.1.0","build":7,"apk":"MultiPlayer.apk"}`))
	}))
	defer srv.Close()

	info, err := Latest(context.Background(), srv.URL+"/download/")
	if err != nil {
		t.Fatal(err)
	}
	if info.Build != 7 || info.APK != "MultiPlayer.apk" {
		t.Fatalf("got %+v", info)
	}
	u, err := info.URL(srv.URL + "/download/")
	if err != nil || u.String() != srv.URL+"/download/MultiPlayer.apk?b=7" {
		t.Fatalf("URL = %v, %v", u, err)
	}

	if _, err := Latest(context.Background(), srv.URL+"/nothing/"); err == nil {
		t.Fatal("a missing index was no error")
	}
}

func TestDownload(t *testing.T) {
	pkg := append([]byte("PK\x03\x04"), make([]byte, 100000)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.apk":
			w.Header().Set("Content-Length", strconv.Itoa(len(pkg)))
			w.Write(pkg)
		case "/page.apk":
			// What a misconfigured server sends for a missing file.
			w.Write([]byte("<html>not here</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var buf bytes.Buffer
	var last, total int64
	err := Download(context.Background(), srv.URL+"/ok.apk", &buf, func(d, t int64) { last, total = d, t })
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), pkg) {
		t.Fatalf("got %d bytes, want %d", buf.Len(), len(pkg))
	}
	if last != int64(len(pkg)) || total != int64(len(pkg)) {
		t.Fatalf("progress ended at %d of %d", last, total)
	}

	for _, p := range []string{"/page.apk", "/missing.apk"} {
		if err := Download(context.Background(), srv.URL+p, io.Discard, nil); err == nil {
			t.Errorf("%s: no error", p)
		}
	}
}
