package grab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/engine"
)

func category(n string) string {
	switch path.Ext(n) {
	case ".zip":
		return "Compressed"
	case ".pdf":
		return "Documents"
	case ".jpg":
		return "Images"
	}
	return "Other"
}

func TestWalk(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	asked := map[string]int{}
	pages := map[string]string{
		"/docs/": `<!-- <a href="hidden.zip"> --><script>var x = '<a href="no.zip">'</script><style>a{}</style>
			<A HREF=one.zip>1</A> <a class='x' href='sub/'>s</a> <a href="/other/">up</a> <a href="?page=2&amp;x=1">2</a>
			<img src="p.jpg" srcset="p-2.jpg 2x, p-3.jpg 3x"> <a href="//cdn.test/far.zip#top">far</a> <a href="mailto:x@y.z">m</a>
			<a href="http://elsewhere.test/page">away</a> <a href="logout.php">bye</a> <a href="get?id=7">g</a> <a href="ftp://f.test/a.zip">f</a> <a href="live.ts">t</a>`,
		"/docs/sub/":      `<base href="/docs/deep/"><a href="two.pdf">2</a> <a href="/docs/">again</a> <a href="next">n</a>`,
		"/docs/deep/next": `<a href="three.zip">3</a>`,
		"/other/":         `<a href="four.zip">4</a>`,
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.RequestURI()]++
		mu.Unlock()
		switch {
		case r.URL.Path == "/docs/get":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="r.pdf"`)
		case r.URL.RawQuery != "":
			fmt.Fprint(w, `<html><a href="five.zip">5</a>`)
		case pages[r.URL.Path] != "":
			fmt.Fprint(w, "<html>"+pages[r.URL.Path])
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	run := func(o Options) string {
		o.Category, o.URL = category, s.URL+"/docs/"
		got, err := Run(context.Background(), engine.NewClient(nil), o, func(Status) {})
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], s.URL)
		}
		sort.Strings(got)
		return strings.Join(got, " ")
	}
	page := "/docs/one.zip /docs/p-2.jpg /docs/p-3.jpg /docs/p.jpg ftp://f.test/a.zip http://cdn.test/far.zip"
	if got := run(Options{}); got != page {
		t.Errorf("one page:\n%s", got)
	}
	if got, want := run(Options{Depth: 1, Below: true, Kinds: []string{"Compressed", "Documents"}}),
		"/docs/deep/two.pdf /docs/five.zip /docs/get?id=7 /docs/one.zip ftp://f.test/a.zip http://cdn.test/far.zip"; got != want {
		t.Errorf("one step:\n%s", got)
	}
	if got, want := run(Options{Depth: 3, Kinds: []string{"Compressed"}}),
		"/docs/deep/three.zip /docs/five.zip /docs/one.zip /other/four.zip ftp://f.test/a.zip http://cdn.test/far.zip"; got != want {
		t.Errorf("everything:\n%s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if asked["/docs/logout.php"] > 0 || asked["/docs/one.zip"] > 0 || asked["/docs/"] != 3 {
		t.Errorf("asked for %v", asked)
	}
}

func TestEndlessSiteAndStop(t *testing.T) {
	t.Parallel()
	var count atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow/" {
			time.Sleep(50 * time.Millisecond)
		}
		n := count.Add(3)
		fmt.Fprintf(w, `<html><a href="?n=%d">a</a><a href="?n=%d">b</a><a href="?n=%d">c</a><a href="%d.zip">f</a>`, n, n+1, n+2, n)
	}))
	defer s.Close()
	var last Status
	got, err := Run(context.Background(), engine.NewClient(nil), Options{URL: s.URL + "/", Depth: 50, Category: category}, func(st Status) { last = st })
	if err != nil || last.Pages > MaxPages || len(got) < 400 {
		t.Fatalf("%+v, %d files, %v", last, len(got), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	began := time.Now()
	got, err = Run(ctx, engine.NewClient(nil), Options{URL: s.URL + "/slow/", Depth: 50, Category: category}, func(Status) {})
	if err != nil || len(got) == 0 || time.Since(began) > 2*time.Second {
		t.Fatalf("stopping: %d files, %v, %v", len(got), err, time.Since(began))
	}
	if _, err := Run(context.Background(), engine.NewClient(nil), Options{URL: "http://127.0.0.1:1/", Category: category}, func(Status) {}); engine.CodeOf(err) != engine.CodeNetwork || err == nil {
		t.Fatalf("no server: %v", err)
	}
}

func TestLinksOnOddPages(t *testing.T) {
	base, _ := url.Parse("https://a.test/x/")
	for page, want := range map[string]string{
		`<a title="a > b" href="1.zip">`:            "https://a.test/x/1.zip",
		`<a href="1.zip"`:                           "",
		`<a href="java` + `script:alert(1)">`:       "",
		`<a href="file:///C:/x.zip">`:               "",
		`<a href=" ../%D9%85.zip ">`:                "https://a.test/%D9%85.zip",
		`<a href="http://[bad">x</a><a href=2.zip>`: "https://a.test/x/2.zip",
	} {
		got := ""
		for _, l := range Links(page, base) {
			got += l.String()
		}
		if got != want {
			t.Errorf("%s: %q", page, got)
		}
	}
}
