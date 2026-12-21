package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTPFile reads a file from a web server as if it were on disk, through
// range requests: Seek only remembers where to read, and Read asks the server
// for the bytes from there. While reading goes straight on, one response is
// read to its end; a jump closes it and the next Read asks anew.
//
// It is how a song is played from another player (multiplayer://). Chunk
// limits how much one request asks for, for servers that slow a long
// request down to the pace of playing.
type HTTPFile struct {
	url    string
	client *http.Client
	header http.Header
	// Chunk is the most one request asks for; 0 asks for the rest.
	Chunk int64

	size int64
	pos  int64
	body io.ReadCloser
	end  int64 // where body stops, exclusive
}

// ErrExpired is a server refusing a file it served before: an address that
// was only valid for a while (YouTube) or a song its owner no longer has.
var ErrExpired = errors.New("the server no longer hands out this file")

// httpClient waits a few seconds for a server to answer, never for a
// response to finish: a song is read over minutes. A player that stops
// answering mid-song is noticed by internal/stream, which tries again.
var httpClient = &http.Client{Transport: &http.Transport{
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	ResponseHeaderTimeout: 10 * time.Second,
	MaxIdleConnsPerHost:   4,
	IdleConnTimeout:       30 * time.Second,
}}

// OpenHTTP asks for the file's size, which is all it needs to start.
func OpenHTTP(ctx context.Context, url string, header http.Header) (*HTTPFile, error) {
	f := &HTTPFile{url: url, client: httpClient, header: header}
	req, err := f.request(ctx, http.MethodHead, "")
	if err != nil {
		return nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if err := status(resp); err != nil {
		return nil, err
	}
	if resp.ContentLength < 0 {
		return nil, errors.New("the server does not say how big the file is")
	}
	f.size = resp.ContentLength
	return f, nil
}

func (f *HTTPFile) request(ctx context.Context, method, rng string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, f.url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range f.header {
		req.Header[k] = v
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	return req, nil
}

func status(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent:
		return nil
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone ||
		resp.StatusCode == http.StatusNotFound:
		return ErrExpired
	}
	return fmt.Errorf("the server answers %s", resp.Status)
}

func (f *HTTPFile) Size() int64 { return f.size }

func (f *HTTPFile) Read(p []byte) (int, error) {
	if f.pos >= f.size {
		return 0, io.EOF
	}
	if f.body == nil {
		if err := f.fetch(); err != nil {
			return 0, err
		}
	}
	if max := f.end - f.pos; int64(len(p)) > max {
		p = p[:max]
	}
	n, err := f.body.Read(p)
	f.pos += int64(n)
	if f.pos >= f.end || err != nil {
		f.body.Close()
		f.body = nil
		if errors.Is(err, io.EOF) && f.pos >= f.end {
			err = nil // the end of one request, not of the file
		}
	}
	return n, err
}

// fetch asks for the bytes from pos on, Chunk of them at most.
func (f *HTTPFile) fetch() error {
	end := f.size
	if f.Chunk > 0 && f.pos+f.Chunk < end {
		end = f.pos + f.Chunk
	}
	req, err := f.request(context.Background(), http.MethodGet,
		"bytes="+strconv.FormatInt(f.pos, 10)+"-"+strconv.FormatInt(end-1, 10))
	if err != nil {
		return err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	if err := status(resp); err != nil {
		resp.Body.Close()
		return err
	}
	if resp.StatusCode == http.StatusOK && f.pos > 0 {
		// The server ignored the range and sends the whole file: nothing
		// here could seek in it.
		resp.Body.Close()
		return errors.New("the server cannot send part of a file")
	}
	if resp.StatusCode == http.StatusPartialContent {
		if start, ok := rangeStart(resp.Header.Get("Content-Range")); !ok || start != f.pos {
			resp.Body.Close()
			return errors.New("the server sent another part of the file than asked for")
		}
	}
	f.body, f.end = resp.Body, end
	return nil
}

// rangeStart reads where a "bytes 100-199/1000" answer starts.
func rangeStart(cr string) (int64, bool) {
	rest, ok := strings.CutPrefix(cr, "bytes ")
	if !ok {
		return 0, false
	}
	first, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(first, 10, 64)
	return n, err == nil
}

func (f *HTTPFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += f.size
	}
	if offset < 0 {
		return f.pos, errors.New("seek before the start")
	}
	if offset != f.pos && f.body != nil {
		f.body.Close()
		f.body = nil
	}
	f.pos = offset
	return offset, nil
}

func (f *HTTPFile) Close() error {
	if f.body != nil {
		f.body.Close()
		f.body = nil
	}
	return nil
}
