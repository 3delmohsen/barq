package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"barq/internal/engine"
	"barq/internal/hls"
	"barq/internal/manager"
)

// The button that the extension puts on a video lets people choose the quality
// right there, in the page. The program finds the qualities ("look"), and then
// starts the one that was chosen ("take"). Its own window stays where it is.

const (
	// lookTime ends before barq-host stops waiting for the answer.
	lookTime = 35 * time.Second
	// offerTime is how long a page can still choose from what was found.
	offerTime = 30 * time.Minute
	maxOffers = 50
)

// offer is a video whose qualities a page is showing. The addresses and the
// cookies stay here; the page gets to know only what it has to show.
type offer struct {
	req   manager.AddRequest
	found manager.ProbeResult
	at    time.Time
}

// choice is one line of the list in the page.
type choice struct {
	Height int   `json:"height,omitempty"`
	FPS    int   `json:"fps,omitempty"`
	Size   int64 `json:"size,omitempty"`
	Rate   int   `json:"rate,omitempty"` // bits per second, if the size is not known
	Sound  bool  `json:"sound,omitempty"`
}

var (
	errGone    = &engine.Error{Code: "gone", Err: errors.New("this list of qualities is too old")}
	errAlready = &engine.Error{Code: "already", Err: errors.New("this download is in the list already")}
)

// look finds the qualities of a video for a page.
func (a *App) look(ctx context.Context, r manager.AddRequest) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	p, err := a.m.Probe(ctx, r.URL, r.Headers)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, &engine.Error{Code: engine.CodeNetwork, Err: err}
	case err != nil:
		return nil, err
	case p.Page:
		return nil, &engine.Error{Code: engine.CodeDifferent, Err: errors.New("got a web page instead of the video")}
	case p.List != nil || p.Torrent != nil:
		return map[string]any{"many": true}, nil // there is more to choose than a quality
	}
	list := make([]choice, 0, len(p.Variants))
	for _, v := range p.Variants {
		list = append(list, choice{v.Height, v.FPS, v.Size, v.Bandwidth, v.Sound})
	}
	if len(list) == 0 {
		list = append(list, choice{Size: max(p.Size, 0)}) // a file like any other
	}
	// Better qualities may exist: the window tells what is missing for them.
	_, script := a.m.VideoTool()
	less := len(p.Variants) > 0 && (a.m.FFmpeg() == "" || p.Site == "Youtube" && !script)
	token := rand.Text()
	a.mu.Lock()
	defer a.mu.Unlock()
	for t, o := range a.offers {
		if time.Since(o.at) > offerTime {
			delete(a.offers, t)
		}
	}
	for len(a.offers) >= maxOffers {
		oldest := ""
		for t, o := range a.offers {
			if oldest == "" || o.at.Before(a.offers[oldest].at) {
				oldest = t
			}
		}
		delete(a.offers, oldest)
	}
	a.offers[token] = offer{r, p, time.Now()}
	return map[string]any{"token": token, "choices": list, "less": less}, nil
}

// take starts the quality that was chosen in the page.
func (a *App) take(ctx context.Context, token string, n int) (manager.View, error) {
	a.mu.Lock()
	o, ok := a.offers[token]
	a.mu.Unlock()
	if !ok || time.Since(o.at) > offerTime {
		return manager.View{}, errGone
	}
	r, title := o.req, o.req.Name
	if len(o.found.Variants) == 0 {
		if n != 0 {
			return manager.View{}, errGone
		}
		if a.busyWith(r.URL, func(manager.View) bool { return true }) {
			return manager.View{}, errAlready
		}
		r.Size, r.Name = max(o.found.Size, 0), o.found.Name
		if ext := cmp.Or(filepath.Ext(o.found.Name), ".mp4"); title != "" {
			r.Name = title
			if !strings.EqualFold(filepath.Ext(title), ext) {
				r.Name += ext
			}
		}
		return a.m.TakeOver(ctx, r)
	}
	if n < 0 || n >= len(o.found.Variants) {
		return manager.View{}, errGone
	}
	v := o.found.Variants[n]
	named := v.Height > 0 || v.Sound || len(o.found.Variants) == 1 // otherwise one cannot be told from the next
	if named && a.busyWith(r.URL, func(x manager.View) bool { return x.Height == v.Height && (x.Category == "Music") == v.Sound }) {
		return manager.View{}, errAlready
	}
	r.Stream, r.Again = streamOf(v, o.found.Site != ""), true
	if o.found.Site != "" || title == "" {
		r.Name = o.found.Name // the title that the site gives
	}
	res, err := a.m.Add(r)
	if err != nil {
		return manager.View{}, err
	}
	got, _ := a.m.Get(res.ID)
	return got, nil
}

func streamOf(v hls.Variant, site bool) *manager.Stream {
	return &manager.Stream{URL: v.URL, Audio: v.Audio, Height: v.Height, Site: site, Pick: v.Pick, Sound: v.Sound, Ext: v.Ext}
}

// busyWith reports whether such a download of this link is in the list and not
// finished yet.
func (a *App) busyWith(link string, such func(manager.View) bool) bool {
	return slices.ContainsFunc(a.m.List(), func(v manager.View) bool {
		return v.URL == link && v.Status != manager.Done && v.Status != manager.Failed && such(v)
	})
}
