package manager

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/testsrv"
)

// TestPower never reaches the real shutdown: the action is replaced first.
func TestPower(t *testing.T) {
	t.Parallel()
	s := testsrv.New(testsrv.Options{Data: testsrv.Data(1<<20, 1)})
	defer s.Close()
	m := open(t, t.TempDir())
	did := make(chan string, 9)
	m.mu.Lock()
	m.powerOff = func(a string) error { did <- a; return nil }
	m.powerWait = 1500 * time.Millisecond
	m.mu.Unlock()
	counting := func() bool { m.mu.Lock(); defer m.mu.Unlock(); return !m.powerAt.IsZero() }
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	quiet := func(why string) {
		t.Helper()
		select {
		case a := <-did:
			t.Fatalf("%s: did %q", why, a)
		case <-time.After(2200 * time.Millisecond):
		}
	}

	m.SetPower("shutdown")
	quiet("nothing was downloaded yet")

	add(t, m, AddRequest{URL: s.URL + "/a.bin"})
	until("no countdown", counting)
	m.SetPower("") // the user says no
	quiet("cancelled")

	m.SetPower("sleep")
	add(t, m, AddRequest{URL: s.URL + "/b.bin"})
	until("no countdown", counting)
	id := add(t, m, AddRequest{URL: "http://127.0.0.1:1/unreachable.bin"}) // more work arrives
	until("countdown went on", func() bool { return !counting() })
	quiet("a download is still waiting")
	m.Remove(false, id)
	select {
	case a := <-did:
		if a != "sleep" {
			t.Fatalf("did %q", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the action never came")
	}
	quiet("only once")
	if m.Power() != "" {
		t.Fatal("the choice is used once")
	}
}

func TestPAC(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(2<<20, 2)
	var used atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used.Add(1)
		if r.URL.Host != "files.test" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		http.ServeContent(w, r, "f.bin", time.Unix(1e9, 0), bytes.NewReader(d))
	}))
	defer proxy.Close()
	addr := strings.TrimPrefix(proxy.URL, "http://")
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		io.WriteString(w, `function FindProxyForURL(url, host) {
			if (dnsDomainIs(host, "files.test")) return "PROXY `+addr+`; DIRECT";
			if (host == "two.test") return "PROXY a.test:1; PROXY b.test:2";
			if (host == "socks.test") return "SOCKS5 c.test:3; SOCKS c.test:3";
			return "DIRECT"; }`)
	}))
	defer web.Close()
	script := web.URL + "/p.pac"
	for link, want := range map[string]string{
		"https://files.test/x?y=1": "http://" + addr, "ftp://files.test/x": "http://" + addr,
		"http://two.test/": "http://a.test:1", "http://other.test/": "", "http://localhost/": "",
		"http://socks.test/": "socks5://c.test:3",
	} {
		u, _ := url.Parse(link)
		p, err := pacProxy(script, u)
		got := ""
		if p != nil {
			got = p.String()
		}
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", link, got, err, want)
		}
	}

	m := open(t, t.TempDir())
	set := m.Settings()
	set.Proxy = Proxy{Mode: "pac", URL: script}
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	id := add(t, m, AddRequest{URL: "http://files.test/f.bin"})
	same(t, wait(t, m, id, is(Done)).Path, d)
	if used.Load() == 0 {
		t.Fatal("the proxy was not used")
	}
	set.Proxy.URL = "http://127.0.0.1:1/gone.pac"
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("http://files.test/other.bin")
	if p, err := m.proxy(&http.Request{URL: u}); err == nil {
		t.Fatalf("went around the proxy: %v", p)
	}
}

// TestVideoWithoutChoice: a video link from a list of links gets the best
// quality, not the small text file the link leads to.
func TestVideoWithoutChoice(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/a/master.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=9,RESOLUTION=640x360\nlow.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=90,RESOLUTION=1280x720\nhigh.m3u8\n")
		case "/a/low.m3u8", "/a/high.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\ngone.ts\n#EXT-X-ENDLIST\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	m := open(t, t.TempDir())
	id := add(t, m, AddRequest{URL: s.URL + "/a/master.m3u8"})
	if v := wait(t, m, id, func(v View) bool { return v.Height > 0 }); !v.Video || v.Height != 720 || v.Name != "master.mp4" {
		t.Errorf("%+v", v)
	}
	wait(t, m, id, func(View) bool { mu.Lock(); defer mu.Unlock(); return asked["/a/gone.ts"] > 0 })
	mu.Lock()
	defer mu.Unlock()
	if asked["/a/high.m3u8"] == 0 || asked["/a/low.m3u8"] > 0 {
		t.Errorf("asked for %v", asked)
	}
}
func TestLogin(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(3<<20, 3)
	s := testsrv.NewFTP(testsrv.FTPOptions{User: "me", Pass: "TOPSECRET", Files: map[string][]byte{"/a.bin": d, "/b.bin": d}})
	defer s.Close()
	dir := t.TempDir()
	m := open(t, dir)
	id := add(t, m, AddRequest{URL: "ftp://" + s.Addr + "/a.bin"})
	if v := wait(t, m, id, is(Failed)); v.Err != "login" {
		t.Fatalf("%+v", v)
	}
	if err := m.SetLogin("ftp://"+s.Addr+"/other/file", "me", "TOPSECRET"); err != nil {
		t.Fatal(err)
	}
	same(t, wait(t, m, id, is(Done)).Path, d) // goes on by itself
	if l := m.Logins(); len(l) != 1 || l[0].Site != "ftp://"+s.Addr || l[0].User != "me" {
		t.Fatalf("%+v", l)
	}
	m.ForgetLogin("ftp://" + s.Addr)

	// A company server, first with a mistake in the password.
	files := testsrv.New(testsrv.Options{Data: d})
	defer files.Close()
	corp := testsrv.NewNTLM("me", "right", files.Config.Handler, false)
	defer corp.Close()
	id = add(t, m, AddRequest{URL: corp.URL + "/c.bin"})
	if v := wait(t, m, id, is(Failed)); v.Err != "login" {
		t.Fatalf("%+v", v)
	}
	_ = m.SetLogin(corp.URL, `CORP\me`, "wrong")
	for end := time.Now().Add(5 * time.Second); corp.Bad.Load() == 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if v := wait(t, m, id, is(Failed)); v.Err != "login" {
		t.Fatalf("%+v", v)
	}
	_ = m.SetLogin(corp.URL, `CORP\me`, "right")
	same(t, wait(t, m, id, is(Done)).Path, d)
	if n := corp.Bad.Load(); n != 1 {
		t.Fatalf("a wrong password was sent %d times", n)
	}
	m.ForgetLogin(corp.URL)

	// A password written inside a link must not stay there.
	id = add(t, m, AddRequest{URL: "ftp://me:TOPSECRET@" + s.Addr + "/b.bin"})
	v := wait(t, m, id, is(Done))
	if strings.Contains(v.URL, "SECRET") {
		t.Fatalf("shown in the list: %s", v.URL)
	}
	m.Close()
	raw, err := os.ReadFile(filepath.Join(dir, "barq.json"))
	if err != nil || bytes.Contains(raw, []byte("TOPSECRET")) {
		t.Fatalf("stored as plain text (%v)", err)
	}
	m2, err := New(dir, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	if u, _ := url.Parse("ftp://" + s.Addr + "/x"); true {
		if name, pass, ok := m2.login(u); !ok || name != "me" || pass != "TOPSECRET" {
			t.Fatal("the login was lost after a restart")
		}
	}
}
