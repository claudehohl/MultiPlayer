// Package update finds out whether a newer Android package is published.
//
// tools/release.sh puts the APK and a small MultiPlayer.json next to each
// other into a GitHub release. The app reads MultiPlayer.json of the latest
// release on start and when it comes to the front, and compares build
// numbers. On a phone, Install downloads the package itself and hands it
// to the system installer (install_android.go): the browser, its download
// and the file left in Downloads are no longer the user's business.
package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Base is where the packages are published: the files of the latest GitHub
// release, which GitHub redirects to its download servers (http.Client
// follows).
const Base = "https://github.com/claudehohl/MultiPlayer/releases/latest/download/"

// Index names the newest package.
const Index = "MultiPlayer.json"

// Info is the content of Index.
type Info struct {
	Version string `json:"version"`
	Build   int    `json:"build"`
	APK     string `json:"apk"` // file name, relative to the base
}

var client = &http.Client{Timeout: 20 * time.Second}

// Latest reads Index from base.
func Latest(ctx context.Context, base string) (Info, error) {
	var info Info
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(base, "/")+"/"+Index, nil)
	if err != nil {
		return info, err
	}
	// The server or a proxy may keep an old copy; the check is rare and
	// the file small.
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("%s: %s", Index, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&info); err != nil {
		return info, fmt.Errorf("%s: %w", Index, err)
	}
	if info.Build <= 0 || info.APK == "" {
		return info, fmt.Errorf("%s: no build or apk", Index)
	}
	return info, nil
}

// URL is where the APK of info is. The build number in the query makes
// every version a new address, so no cache hands out an old package.
func (info Info) URL(base string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSuffix(base, "/") + "/" + url.PathEscape(info.APK))
	if err != nil {
		return nil, err
	}
	u.RawQuery = "b=" + strconv.Itoa(info.Build)
	return u, nil
}

// Download writes the package at u to w. progress, if not nil, hears the
// bytes written so far and the total (-1 when the server does not say).
//
// A server answers a missing file with an HTML page more often than with
// an error; the check for the zip signature keeps such a page from going
// to the installer, which would only say "parse error".
func Download(ctx context.Context, u string, w io.Writer, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	// No overall timeout as in client: 40 MB over a slow mobile network
	// take longer than 20 s. The caller's context bounds it instead.
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("package: %s", resp.Status)
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		return fmt.Errorf("package: %w", err)
	}
	if !bytes.Equal(head, []byte("PK\x03\x04")) {
		return errors.New("package: not an Android package")
	}
	pw := &progressWriter{w: w, total: resp.ContentLength, report: progress}
	if _, err := pw.Write(head); err != nil {
		return err
	}
	if _, err := io.Copy(pw, resp.Body); err != nil {
		return err
	}
	if resp.ContentLength > 0 && pw.done != resp.ContentLength {
		return fmt.Errorf("package incomplete: %d of %d bytes", pw.done, resp.ContentLength)
	}
	return nil
}

type progressWriter struct {
	w           io.Writer
	done, total int64
	report      func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.report != nil {
		p.report(p.done, p.total)
	}
	return n, err
}
