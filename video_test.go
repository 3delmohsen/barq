package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"barq/internal/manager"
)

const master = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2800000,RESOLUTION=1280x720\n720.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360\n360.m3u8\n"

// A page chooses a quality without the window: an App that has none.
func TestChosenInThePage(t *testing.T) {
	hold := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			if r.Header.Get("Cookie") != "sid=1" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte(master))
		case "/720.m3u8", "/360.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\ns.ts\n#EXT-X-ENDLIST\n"))
		case "/s.ts":
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		case "/clip.webm":
			w.Header().Set("Content-Type", "video/webm")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(strings.Repeat("x", 5000)))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>sign in"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()
	defer close(hold)
	m, err := manager.New(t.TempDir(), func(manager.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	set := m.Settings()
	set.Dir, set.Ask = t.TempDir(), true // choosing in the page is the question already
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	a, ctx := &App{m: m, offers: map[string]offer{}}, t.Context()
	look := func(r manager.AddRequest) (string, []choice) {
		t.Helper()
		got, err := a.look(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return got["token"].(string), got["choices"].([]choice)
	}
	code := func(err error) string {
		if err == nil {
			return ""
		}
		return codeOf(err)
	}

	film := manager.AddRequest{URL: s.URL + "/master.m3u8", Name: "درس 1.5", Headers: map[string]string{"Cookie": "sid=1"}}
	token, list := look(film)
	if len(list) != 2 || list[0].Height != 720 || list[1].Height != 360 || list[1].Rate != 900000 {
		t.Fatalf("qualities: %+v", list)
	}
	v, err := a.take(ctx, token, 1)
	if err != nil || v.Height != 360 || v.Name != "درس 1.5.mp4" || !v.Video {
		t.Fatalf("%+v, %v", v, err)
	}
	if _, err := a.take(ctx, token, 1); code(err) != "already" {
		t.Errorf("the same once more: %v", err)
	}
	if v, err := a.take(ctx, token, 0); err != nil || v.Height != 720 {
		t.Errorf("another quality of it: %+v, %v", v, err)
	}
	for _, n := range []int{-1, 2} {
		if _, err := a.take(ctx, token, n); code(err) != "gone" {
			t.Errorf("choice %d: %v", n, err)
		}
	}
	if _, err := a.take(ctx, "?", 0); code(err) != "gone" {
		t.Errorf("unknown list: %v", err)
	}
	a.offers[token] = offer{a.offers[token].req, a.offers[token].found, time.Now().Add(-offerTime - time.Second)}
	if _, err := a.take(ctx, token, 0); code(err) != "gone" {
		t.Errorf("old list: %v", err)
	}

	token, list = look(manager.AddRequest{URL: s.URL + "/clip.webm", Name: "مقطع: أول"})
	if len(list) != 1 || list[0].Size != 5000 {
		t.Fatalf("a file: %+v", list)
	}
	if _, old := a.offers["?"]; old || len(a.offers) != 1 {
		t.Errorf("%d lists are kept", len(a.offers))
	}
	v, err = a.take(ctx, token, 0)
	if err != nil || filepath.Ext(v.Name) != ".webm" || !strings.HasPrefix(v.Name, "مقطع") {
		t.Errorf("a file: %+v, %v", v, err)
	}
	for link, want := range map[string]string{"/page": "different_file", "/none": "link_expired", "/master.m3u8": "link_expired"} {
		if _, err := a.look(ctx, manager.AddRequest{URL: s.URL + link}); code(err) != want {
			t.Errorf("%s: %q, want %q", link, code(err), want)
		}
	}
	late, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.look(late, film); code(err) != "network" {
		t.Errorf("no answer in time: %v", err)
	}
	for range maxOffers + 5 {
		look(manager.AddRequest{URL: s.URL + "/clip.webm"})
	}
	if len(a.offers) != maxOffers {
		t.Errorf("%d lists are kept, want %d", len(a.offers), maxOffers)
	}
}
