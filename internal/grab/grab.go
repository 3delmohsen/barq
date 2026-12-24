// Package grab walks through the pages of a web site and collects the links
// to files.
package grab

import (
	"context"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"barq/internal/engine"
)

const (
	MaxPages = 500
	MaxFiles = 5000
	workers  = 4 // a site should hardly notice the visit
	pageSize = 4 << 20
)

type Options struct {
	URL   string
	Depth int      // links to follow from the first page, 0 = this page only
	Kinds []string // wanted categories, empty = all
	Below bool     // stay below the folder of the first page

	Category func(name string) string // "Other" for unknown types
}

type Status struct {
	Pages int `json:"pages"`
	Files int `json:"files"`
	Left  int `json:"left"` // pages waiting
}

type walk struct {
	o     Options
	c     *http.Client
	start *url.URL
	tell  func(Status)

	mu    sync.Mutex
	seen  map[string]bool
	files []string
	pages int
	left  int
}

// Run returns the addresses of the files. When ctx is cancelled it returns
// what was found so far. Only a problem with the first page is an error.
func Run(ctx context.Context, c *http.Client, o Options, tell func(Status)) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(o.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, &engine.Error{Code: engine.CodeBadLink, Err: errors.New("not a web page")}
	}
	u.Fragment = ""
	w := &walk{o: o, c: c, start: u, tell: tell, seen: map[string]bool{u.String(): true}}
	level := []*url.URL{u}
	for depth := 0; len(level) > 0 && depth <= o.Depth && ctx.Err() == nil; depth++ {
		var next []*url.URL
		var firstErr error
		w.mu.Lock()
		if room := MaxPages - w.pages; len(level) > room {
			level = level[:max(room, 0)]
		}
		w.left = len(level)
		w.mu.Unlock()
		todo := make(chan *url.URL)
		var wg sync.WaitGroup
		for range min(workers, len(level)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range todo {
					found, err := w.visit(ctx, p, depth < o.Depth)
					w.mu.Lock()
					w.pages++
					w.left--
					next = append(next, found...)
					if err != nil && depth == 0 {
						firstErr = err
					}
					w.tell(Status{w.pages, len(w.files), w.left})
					w.mu.Unlock()
				}
			}()
		}
	feed:
		for _, p := range level {
			select {
			case todo <- p:
			case <-ctx.Done():
				break feed
			}
		}
		close(todo)
		wg.Wait()
		if firstErr != nil && ctx.Err() == nil {
			return nil, firstErr
		}
		level = next
	}
	return w.files, nil
}

// visit reads a page and returns the pages it links to.
func (w *walk) visit(ctx context.Context, p *url.URL, follow bool) ([]*url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", engine.DefaultUserAgent)
	req.Header.Set("Accept", "text/html,*/*;q=0.5")
	resp, err := w.c.Do(req)
	if err != nil {
		return nil, &engine.Error{Code: engine.CodeNetwork, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, engine.Refused(resp)
	}
	at := resp.Request.URL // where redirects led
	kind := strings.ToLower(resp.Header.Get("Content-Type"))
	if kind != "" && !strings.Contains(kind, "html") {
		// Not a page after all, for example /download?id=7.
		if w.wanted(engine.NameFrom(resp.Header, at)) {
			w.add(p)
		}
		return nil, nil
	}
	if !w.inside(at) {
		return nil, nil // sent away to another site
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, pageSize))
	if err != nil {
		return nil, &engine.Error{Code: engine.CodeNetwork, Err: err}
	}
	var next []*url.URL
	for _, l := range Links(string(body), at) {
		switch {
		case w.file(l):
			if w.wanted(path.Base(l.Path)) {
				w.add(l)
			}
		case follow && w.inside(l) && !risky.MatchString(l.Path+"?"+l.RawQuery):
			if w.first(l) {
				next = append(next, l)
			}
		}
	}
	return next, nil
}

// risky matches links that do something when they are opened. The walk must
// not sign the user out or delete anything on a site it has a login for.
var risky = regexp.MustCompile(`(?i)log-?out|sign-?out|log-?off|delete|remove|unsubscribe`)

var pageExt = map[string]bool{
	"": true, ".html": true, ".htm": true, ".xhtml": true, ".shtml": true, ".php": true, ".asp": true, ".aspx": true, ".jsp": true, ".cgi": true, ".do": true,
}

// file reports whether a link leads to a file rather than to a page.
func (w *walk) file(u *url.URL) bool {
	if u.Scheme == "ftp" {
		return !strings.HasSuffix(u.Path, "/")
	}
	ext := strings.ToLower(path.Ext(u.Path))
	return !pageExt[ext] && w.o.Category(path.Base(u.Path)) != "Other"
}

func (w *walk) wanted(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".m3u8", ".mpd", ".ts": // lists and pieces of videos, not videos
		return false
	}
	if len(w.o.Kinds) == 0 {
		return true
	}
	c := w.o.Category(name)
	for _, k := range w.o.Kinds {
		if k == c {
			return true
		}
	}
	return false
}

func (w *walk) inside(u *url.URL) bool {
	bare := func(u *url.URL) string { return strings.TrimPrefix(strings.ToLower(u.Host), "www.") }
	if (u.Scheme != "http" && u.Scheme != "https") || bare(u) != bare(w.start) {
		return false
	}
	folder := w.start.Path[:strings.LastIndex(w.start.Path, "/")+1]
	return !w.o.Below || strings.HasPrefix(u.Path, folder) || u.Path+"/" == folder
}

func (w *walk) first(u *url.URL) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := u.String()
	if w.seen[s] {
		return false
	}
	w.seen[s] = true
	return true
}

func (w *walk) add(u *url.URL) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := "file " + u.String(); !w.seen[s] && len(w.files) < MaxFiles {
		w.seen[s] = true
		w.files = append(w.files, u.String())
	}
}

var (
	silent = regexp.MustCompile(`(?is)<!--.*?-->|<script\b[^>]*>.*?</script\s*>|<style\b[^>]*>.*?</style\s*>`)
	tags   = regexp.MustCompile(`(?is)<([a-z][a-z0-9]*)\b((?:[^>"']|"[^"]*"|'[^']*')*)>`)
	attr   = regexp.MustCompile(`(?is)([a-z][a-z0-9:-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

// Links returns the addresses a page points to, without repeats.
func Links(page string, base *url.URL) []*url.URL {
	page = silent.ReplaceAllString(page, "")
	var out []*url.URL
	seen := map[string]bool{}
	add := func(ref string) {
		ref = strings.TrimSpace(html.UnescapeString(ref))
		if ref == "" || strings.HasPrefix(ref, "#") {
			return
		}
		u, err := base.Parse(ref)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp") || u.Host == "" {
			return
		}
		u.Fragment = ""
		if s := u.String(); !seen[s] {
			seen[s] = true
			out = append(out, u)
		}
	}
	moved := false
	for _, t := range tags.FindAllStringSubmatch(page, -1) {
		tag := strings.ToLower(t[1])
		for _, a := range attr.FindAllStringSubmatch(t[2], -1) {
			v := a[2] + a[3] + a[4]
			switch name := strings.ToLower(a[1]); {
			case tag == "base" && name == "href":
				if b, err := base.Parse(strings.TrimSpace(html.UnescapeString(v))); err == nil && !moved {
					base, moved = b, true
				}
			case tag == "link", tag == "script", tag == "form":
				// style sheets and the like
			case name == "href", name == "src", name == "poster", name == "data-src", name == "data-href", tag == "object" && name == "data":
				add(v)
			case name == "srcset", name == "data-srcset":
				for _, s := range strings.Split(v, ",") {
					ref, _, _ := strings.Cut(strings.TrimSpace(s), " ")
					add(ref)
				}
			}
		}
	}
	return out
}
