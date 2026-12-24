package manager

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"barq/internal/engine"
	"barq/internal/hls"
	"barq/internal/sites"
)

// AutoHeight is the quality taken when nobody was asked, for example for the
// many videos of a list. Above it files get very large and the format is one
// that not every player knows.
const AutoHeight = 1080

// lookedUp is a page that was read a moment ago. People read a page in the
// dialog and start the download right after it.
type lookedUp struct {
	video *sites.Video
	list  []sites.Entry
	proxy string
	at    time.Time
}

const lookFresh = 10 * time.Minute

// findTool looks for yt-dlp next to our program, then where Windows looks.
func findTool(dir string) sites.Tool {
	t := sites.Tool{Cache: filepath.Join(dir, "yt-dlp")}
	near := ""
	if exe, err := os.Executable(); err == nil {
		near = filepath.Dir(exe)
	}
	find := func(name string, more ...string) string {
		for _, p := range append([]string{filepath.Join(near, name)}, more...) {
			if exists(p) {
				return p
			}
		}
		if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
			return p
		}
		return ""
	}
	// The unpacked edition lies in a folder of its own and starts faster. A
	// single file next to our program goes first only if it is newer: older
	// versions of Barq came with one, and people renew yt-dlp that way.
	one, folder := filepath.Join(near, "yt-dlp.exe"), filepath.Join(near, "yt-dlp", "yt-dlp.exe")
	if exists(folder) && (!exists(one) || fileVersion(one) <= fileVersion(folder)) {
		t.Exe = folder
	} else {
		t.Exe = find("yt-dlp.exe")
	}
	// YouTube hides most qualities from programs that cannot run JavaScript.
	if p := find("deno.exe"); p != "" {
		t.JS = append(t.JS, "deno:"+p)
	}
	if p := find("node.exe", filepath.Join(os.Getenv("ProgramFiles"), "nodejs", "node.exe")); p != "" {
		t.JS = append(t.JS, "node:"+p)
	}
	return t
}

// VideoTool reports whether videos on web pages can be found, and whether
// there is a program that runs JavaScript for YouTube.
func (m *Manager) VideoTool() (found, script bool) {
	t := m.tool()
	return t.Exe != "", len(t.JS) > 0
}

// readPage finds the video of a page, or the videos of a list.
func (m *Manager) readPage(ctx context.Context, link string) (*sites.Video, []sites.Entry, error) {
	req, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		return nil, nil, &engine.Error{Code: engine.CodeBadLink, Err: err}
	}
	p, err := m.proxy(req)
	if err != nil {
		return nil, nil, &engine.Error{Code: engine.CodeNetwork, Err: err}
	}
	proxy := ""
	if p != nil {
		q := *p
		if q.Scheme == "socks5" {
			q.Scheme = "socks5h" // names are looked up on the other side, as we do
		}
		proxy = q.String()
	}
	m.mu.Lock()
	old, ok := m.looked[link]
	m.mu.Unlock()
	if ok && old.proxy == proxy && time.Since(old.at) < lookFresh {
		return old.video, old.list, nil
	}
	v, list, err := m.tool().Read(ctx, link, proxy, m.FFmpeg() != "")
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	for k, o := range m.looked {
		if time.Since(o.at) > lookFresh {
			delete(m.looked, k)
		}
	}
	m.looked[link] = lookedUp{v, list, proxy, time.Now()}
	m.mu.Unlock()
	return v, list, nil
}

// Look finds out which video a web page holds.
func (m *Manager) Look(ctx context.Context, raw string) (ProbeResult, error) {
	u, err := checkURL(raw)
	if err != nil {
		return ProbeResult{}, err
	}
	link := u.String()
	v, list, err := m.readPage(ctx, link)
	if err != nil {
		return ProbeResult{}, err
	}
	if v == nil {
		r := ProbeResult{Size: -1, List: make([]ListEntry, 0, len(list)), Dir: m.folder("Video"), SoundDir: m.folder("Music")}
		for _, e := range list {
			r.List = append(r.List, ListEntry(e))
		}
		return r, nil
	}
	r := ProbeResult{Name: engine.SafeName(v.Title) + ".mp4", Size: -1, Resumable: true, Category: "Video", Site: cmp.Or(v.Site, strings.TrimPrefix(u.Hostname(), "www.")), Seconds: int(v.Seconds)}
	for _, q := range v.Qualities {
		x := hls.Variant{URL: link, Height: q.Height, Bandwidth: q.Rate, Size: q.Size, FPS: q.FPS, Pick: q.Pick, Sound: q.Sound}
		if q.Sound {
			x.Ext = q.SoundExt()
		}
		r.Variants = append(r.Variants, x)
	}
	if r.Variants[0].Sound {
		r.Name, r.Category = engine.SafeName(v.Title)+r.Variants[0].Ext, "Music"
	}
	r.Dir, r.SoundDir = m.folder(r.Category), m.folder("Music")
	return r, nil
}

// ListEntry is one video of a list on a site.
type ListEntry struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// findVideo gets the current addresses of a video from its page. They expire,
// so this happens at every start. It reports true when the page was a list and
// the item has been replaced by the videos of that list.
func (m *Manager) findVideo(ctx context.Context, it *Item, j *job) (bool, error) {
	j.preparing.Store(true)
	defer j.preparing.Store(false)
	m.mu.Lock()
	s := *it.Stream
	m.mu.Unlock()
	v, list, err := m.readPage(ctx, s.URL)
	if err != nil {
		return false, err
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if v == nil {
		return true, m.unfold(it, list)
	}
	var q sites.Quality
	switch {
	case s.Best && s.Sound:
		q = v.SoundOnly()
	case s.Best:
		q = v.Best(cmp.Or(s.Height, AutoHeight))
	default:
		q = v.Find(s.Pick, s.Height)
	}
	s.Best, s.Pick, s.Height, s.Sound, s.Ext = false, q.Pick, q.Height, q.Sound, ""
	if q.Sound {
		s.Ext = q.SoundExt()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	it.Stream = &s
	if !it.Named {
		title := v.Title
		if title == "" {
			title = strings.TrimSpace(v.Site + " " + v.ID)
		}
		it.Name, it.Named = m.freeVideoName(it.State.Dir, engine.SafeName(title)+s.ext(), it), true
	} else if want := s.ext(); !strings.EqualFold(filepath.Ext(it.Name), want) {
		it.Name = stem(it.Name) + want // the kind of sound was not known before
	}
	it.Category = CategoryOf(it.Name)
	if q.Size > 0 {
		it.Size = q.Size
	}
	m.changed(it)
	j.hls.Name, j.hls.Ext = stem(it.Name), s.ext()
	j.hls.Video, j.hls.Sound = track(q.Video), track(q.Audio)
	return false, nil
}

func track(t *sites.Track) *hls.Track {
	if t == nil {
		return nil
	}
	h := http.Header{}
	for k, v := range t.Headers {
		h.Set(k, v)
	}
	return &hls.Track{ID: t.ID, URL: t.URL, List: t.List, Parts: t.Parts, Size: t.Size, Chunk: t.Chunk, Ext: "." + strings.TrimPrefix(t.Ext, "."), Headers: h}
}

// unfold puts the videos of a list in place of the item that named the list.
func (m *Manager) unfold(it *Item, list []sites.Entry) error {
	m.mu.Lock()
	r := AddRequest{Dir: it.State.Dir, Page: it.Stream.URL, Conns: it.Conns, Limit: it.Limit}
	m.mu.Unlock()
	n := 0
	for _, e := range list {
		r.URL, r.Stream = e.URL, &Stream{URL: e.URL, Site: true, Best: true}
		if _, err := m.add(r, false); err == nil {
			n++
		}
	}
	if n == 0 {
		return &engine.Error{Code: sites.CodeNoVideo, Err: errors.New("the list has no videos")}
	}
	return nil
}

// stem is a video's name without its type.
func stem(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4a", ".opus", ".mp3":
		return name[:len(name)-len(filepath.Ext(name))]
	}
	return name
}

func (s *Stream) ext() string {
	if s.Sound && s.Ext != "" {
		return s.Ext
	}
	return ".mp4"
}

// forgetPage makes the next start read the page again.
func (m *Manager) forgetPage(link string) { delete(m.looked, link) }
