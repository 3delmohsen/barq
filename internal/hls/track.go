package hls

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"barq/internal/engine"
)

// Track is a stream whose address somebody else has found, such as yt-dlp. It
// is a whole file, a playlist, or a list of pieces.
type Track struct {
	ID      string // the same for the same content, even when the address changes
	URL     string
	List    bool     // URL is a playlist
	Parts   []string // the pieces, when they are known already
	Size    int64    // expected size, -1 when unknown
	Chunk   int64    // the largest part the server gives at once, 0 = no limit
	Ext     string   // such as ".mp4"
	Headers http.Header
}

// from returns the headers for an address. Cookies stay with the site they
// belong to.
func (t *Track) from(raw string) http.Header {
	h := t.Headers.Clone()
	if h == nil {
		h = http.Header{}
	}
	for _, k := range []string{"Accept-Encoding", "Range", "Host", "Content-Length"} {
		h.Del(k)
	}
	a, e1 := url.Parse(t.URL)
	b, e2 := url.Parse(raw)
	if e1 != nil || e2 != nil || a.Host != b.Host || a.Scheme != b.Scheme {
		h.Del("Cookie")
		h.Del("Authorization")
	}
	return h
}

// media finds out where the pieces of a track are.
func (t *Track) media(ctx context.Context, j *Job) (*media, error) {
	if t.List {
		m, err := j.playlist(ctx, t.URL, t.from)
		if err == nil && m.init == nil && m.ext == "" && t.Ext != "" && t.Ext != ".mp4" {
			m.ext = t.Ext
		}
		return m, err
	}
	m := &media{ended: true, ext: t.Ext, hdr: t.from, size: -1}
	if len(t.Parts) > 0 {
		for _, p := range t.Parts {
			m.parts = append(m.parts, part{uri: p})
		}
		return m, nil
	}
	size, err := t.measure(ctx, j.Client)
	if err != nil {
		return nil, err
	}
	if size < 0 {
		m.parts = []part{{uri: t.URL}} // no resuming here
		return m, nil
	}
	m.size = size
	step := int64(bigPiece)
	if t.Chunk > 0 {
		step = min(step, t.Chunk)
	}
	for at := int64(0); at < size; at += step {
		m.parts = append(m.parts, part{uri: t.URL, rng: &byteRange{at, min(step, size-at)}, exact: true})
	}
	return m, nil
}

// measure asks for two bytes. The answer tells the real size and whether the
// file can be taken in parts; if it cannot, the size is -1.
func (t *Track) measure(ctx context.Context, c *http.Client) (int64, error) {
	resp, err := get(ctx, c, t.URL, t.from(t.URL), &byteRange{0, 2})
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return -1, nil
	}
	_, total, _ := strings.Cut(resp.Header.Get("Content-Range"), "/")
	n, err := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
	if err != nil || n <= 0 {
		return -1, nil
	}
	return n, nil
}

// open prepares a track and drops pieces that belong to something else, which
// happens when the site has replaced the file since the last run.
func (j *Job) open(ctx context.Context, t *Track, prefix string) (*media, error) {
	m, err := t.media(ctx, j)
	if err != nil {
		return nil, err
	}
	if len(m.parts) == 0 {
		return nil, errors.New("the video has no pieces")
	}
	step := int64(0)
	if r := m.parts[0].rng; r != nil {
		step = r.n
	}
	mark := filepath.Join(j.WorkDir(), "what-"+prefix)
	now := fmt.Sprintf("%s\n%d\n%d\n%d", t.ID, len(m.parts), m.size, step)
	if old, err := os.ReadFile(mark); err != nil || string(old) != now {
		files, _ := filepath.Glob(filepath.Join(globSafe(j.WorkDir()), prefix+"-*"))
		for _, f := range files {
			if err := os.Remove(f); err != nil {
				return nil, &engine.Error{Code: engine.CodeFile, Err: err}
			}
		}
		if err := os.WriteFile(mark, []byte(now), 0o644); err != nil {
			return nil, &engine.Error{Code: engine.CodeFile, Err: err}
		}
	}
	return m, nil
}
