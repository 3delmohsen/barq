package manager

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"barq/internal/sites"
	"barq/internal/testsrv"
)

// TestToolInItsFolder: the unpacked edition has a folder of its own. A single
// file next to the program is taken only if it is newer.
func TestToolInItsFolder(t *testing.T) { // not parallel: others look there too
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	near := filepath.Dir(exe)
	one, folder := filepath.Join(near, "yt-dlp.exe"), filepath.Join(near, "yt-dlp", "yt-dlp.exe")
	_ = os.Mkdir(filepath.Dir(folder), 0o700)
	defer os.RemoveAll(filepath.Dir(folder))
	defer os.Remove(one)
	// Two programs of Windows with different versions play yt-dlp.
	// Copies, because Windows does not tell every program the true version of
	// its own files.
	sys, copies := filepath.Join(os.Getenv("SystemRoot"), "System32"), t.TempDir()
	low, high := filepath.Join(copies, "where.exe"), filepath.Join(copies, "curl.exe")
	for _, p := range []string{low, high} {
		b, err := os.ReadFile(filepath.Join(sys, filepath.Base(p)))
		if err == nil {
			err = os.WriteFile(p, b, 0o700)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if fileVersion(low) > fileVersion(high) {
		low, high = high, low
	}
	if fileVersion(low) == 0 || fileVersion(low) == fileVersion(high) {
		t.Fatalf("no two versions to compare: %x %x", fileVersion(low), fileVersion(high))
	}
	for _, c := range []struct{ name, one, folder, want string }{
		{"only the folder", "", low, folder},
		{"only the file", low, "", one},
		{"the same version", low, low, folder},
		{"an old file is left over", low, high, folder},
		{"a newer file", high, low, one},
		{"no version in the file", os.DevNull, low, folder},
	} {
		for to, from := range map[string]string{one: c.one, folder: c.folder} {
			_ = os.Remove(to)
			if from == "" {
				continue
			}
			b, err := os.ReadFile(from)
			if err == nil {
				err = os.WriteFile(to, b, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if got := findTool(t.TempDir()).Exe; got != c.want {
			t.Errorf("%s: found %q, want %q", c.name, got, c.want)
		}
	}
}

// The test program plays yt-dlp: it prints what the "page" at the link says.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--ignore-config" {
		resp, err := http.Get(os.Args[len(os.Args)-1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", err)
			os.Exit(1)
		}
		_, _ = io.Copy(os.Stdout, resp.Body)
		return
	}
	os.Exit(m.Run())
}

type obj = map[string]any

// tube is a small video site. Its addresses stop working when a new one is
// given out, like those of the real ones do after some hours.
type tube struct {
	*httptest.Server
	mu    sync.Mutex
	key   int
	reads int
	files map[string][]byte
	got   map[string]int64 // bytes sent of each file
	die   int64            // the current address dies after this many bytes, once
	dead  string           // that address; what is being sent from it breaks off
	infos func(at func(string) string) any
}

func newTube(t *testing.T) *tube {
	s := &tube{files: map[string][]byte{}, got: map[string]int64{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, isFile := strings.CutPrefix(r.URL.Path, "/file/")
		s.mu.Lock()
		if !isFile {
			s.key++
			s.reads++
			key := s.key
			s.mu.Unlock()
			_ = json.NewEncoder(w).Encode(s.infos(func(f string) string { return fmt.Sprintf("%s/file/%s?key=%d", s.URL, f, key) }))
			return
		}
		data, old := s.files[name], r.URL.Query().Get("key") != fmt.Sprint(s.key)
		s.mu.Unlock()
		if old || r.Header.Get("X-From") != "page" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.ServeContent(counter{w, s, name, r.URL.Query().Get("key")}, r, "", time.Unix(1e9, 0), bytes.NewReader(data))
	}))
	t.Cleanup(s.Close)
	return s
}

type counter struct {
	http.ResponseWriter
	s    *tube
	name string
	key  string
}

func (c counter) Write(p []byte) (int, error) {
	c.s.mu.Lock()
	c.s.got[c.name] += int64(len(p))
	if c.s.die > 0 && c.s.got[c.name] > c.s.die {
		c.s.die, c.s.dead = 0, c.key
		c.s.key++
	}
	cut := c.key == c.s.dead
	c.s.mu.Unlock()
	if cut {
		panic(http.ErrAbortHandler)
	}
	return c.ResponseWriter.Write(p)
}

func watch(t *testing.T, m *Manager) {
	t.Helper()
	m.mu.Lock()
	m.tool = func() sites.Tool { return sites.Tool{Exe: os.Args[0]} }
	m.mu.Unlock()
}

func pageFormat(id, link string, more obj) obj {
	f := obj{"format_id": id, "url": link, "protocol": "https", "ext": "mp4", "http_headers": obj{"X-From": "page"}}
	for k, v := range more {
		f[k] = v
	}
	return f
}

func TestSiteVideo(t *testing.T) {
	t.Parallel()
	s := newTube(t)
	s.files["big"], s.files["small"], s.files["sound"] = testsrv.Data(41<<20, 1), testsrv.Data(3<<20, 2), testsrv.Data(5<<20, 3)
	s.infos = func(at func(string) string) any {
		return obj{"id": "1", "title": "درس: الجزء 1/2", "extractor_key": "Tube", "duration": 60, "formats": []obj{
			pageFormat("big", at("big"), obj{"height": 2160, "vcodec": "vp9", "acodec": "opus", "filesize": 41 << 20}),
			pageFormat("small", at("small"), obj{"height": 720, "vcodec": "avc1", "acodec": "mp4a", "filesize": 3 << 20}),
			pageFormat("snd", at("sound"), obj{"vcodec": "none", "acodec": "mp4a.40.2", "ext": "m4a", "filesize": 5 << 20}),
		}}
	}
	dir := t.TempDir()
	m := open(t, dir)
	watch(t, m)
	link := s.URL + "/watch?v=1"
	r, err := m.Look(t.Context(), link)
	if err != nil || r.Site != "Tube" || len(r.Variants) != 3 || r.Variants[0].Height != 2160 || !r.Variants[2].Sound || r.Name != "درس_ الجزء 1_2.mp4" && !strings.HasPrefix(r.Name, "درس") {
		t.Fatalf("%+v %v", r, err)
	}
	pick := func(i int) *Stream {
		v := r.Variants[i]
		return &Stream{URL: link, Site: true, Height: v.Height, Pick: v.Pick, Sound: v.Sound, Ext: v.Ext}
	}

	// The address dies in the middle. The page gives a new one, and what is on
	// the disk already is kept.
	s.mu.Lock()
	s.die = 20 << 20
	s.mu.Unlock()
	id := add(t, m, AddRequest{URL: link, Stream: pick(0)})
	v := wait(t, m, id, is(Done))
	same(t, v.Path, s.files["big"])
	s.mu.Lock()
	if s.got["big"] > 41<<20+12*(8<<20) || s.reads < 2 {
		t.Errorf("sent %d bytes, read the page %d times", s.got["big"], s.reads)
	}
	reads := s.reads
	s.mu.Unlock()
	if v.Height != 2160 || !v.Video || v.Size != 41<<20 || filepath.Base(filepath.Dir(v.Path)) != "Video" {
		t.Errorf("%+v", v)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(v.Path), "*parts*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	// Sound only, with a page read a moment ago.
	id = add(t, m, AddRequest{URL: link, Stream: pick(2), Again: true, Name: "صوت.mp4"})
	v = wait(t, m, id, is(Done))
	same(t, v.Path, s.files["sound"])
	if v.Name != "صوت.m4a" || v.Category != "Music" || filepath.Base(filepath.Dir(v.Path)) != "Music" {
		t.Errorf("%+v", v)
	}
	s.mu.Lock()
	if s.reads != reads {
		t.Error("read the page again after a moment")
	}
	s.mu.Unlock()

	// One of a list, of which only the sound is wanted.
	id = add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Best: true, Sound: true}, Again: true, Name: "من قائمة"})
	v = wait(t, m, id, is(Done))
	same(t, v.Path, s.files["sound"])
	if v.Name != "من قائمة.m4a" || v.Category != "Music" || filepath.Base(filepath.Dir(v.Path)) != "Music" {
		t.Errorf("%+v", v)
	}
	// Or a better quality than usual.
	id = add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Best: true, Height: 2160}, Again: true, Name: "كبير"})
	v = wait(t, m, id, is(Done))
	if v.Name != "كبير.mp4" || v.Height != 2160 {
		t.Errorf("%+v", v)
	}

	// Nobody chose: not the huge one.
	id = add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Best: true}, Again: true})
	v = wait(t, m, id, is(Done))
	same(t, v.Path, s.files["small"])
	if v.Height != 720 || !strings.HasPrefix(v.Name, "درس") {
		t.Errorf("%+v", v)
	}
}

func TestSiteList(t *testing.T) {
	t.Parallel()
	s := newTube(t)
	s.files["a"] = testsrv.Data(1<<20, 1)
	s.infos = func(at func(string) string) any {
		s.mu.Lock()
		first := s.reads == 1
		s.mu.Unlock()
		if first {
			return obj{"_type": "playlist", "title": "all", "entries": []obj{{"url": s.URL + "/one", "title": "x"}, {"url": s.URL + "/two"}, {"url": s.URL + "/one"}}}
		}
		return obj{"title": "same title", "formats": []obj{pageFormat("a", at("a"), nil)}}
	}
	m := open(t, t.TempDir())
	watch(t, m)
	link := s.URL + "/list"
	if r, err := m.Look(t.Context(), link); err != nil || len(r.List) != 3 || r.List[0].Title != "x" {
		t.Fatalf("%+v %v", r, err)
	}
	set := m.Settings()
	set.MaxActive = 1 // the little site accepts only its newest address
	_ = m.SetSettings(set)
	id := add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Best: true}, Limit: 5 << 20})
	for range 1000 {
		if len(m.IDs(Done)) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	l := m.List()
	if _, still := m.Get(id); still || len(l) != 2 || l[0].Name == l[1].Name || l[0].Limit != 5<<20 || l[0].Page != link {
		t.Fatalf("%+v", l)
	}
	for _, v := range l {
		same(t, v.Path, s.files["a"])
	}
}

// TestSiteAfterRestart: the choice is kept, the addresses are not.
func TestSiteAfterRestart(t *testing.T) {
	t.Parallel()
	s := newTube(t)
	s.files["v"], s.files["w"] = testsrv.Data(30<<20, 1), testsrv.Data(1000, 1)
	s.infos = func(at func(string) string) any {
		return obj{"title": "t", "formats": []obj{pageFormat("v", at("v"), obj{"height": 720}), pageFormat("w", at("w"), obj{"height": 1080})}}
	}
	dir := t.TempDir()
	m := open(t, dir)
	watch(t, m)
	link := s.URL + "/watch"
	id := add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Pick: "v", Height: 720}, Limit: 12 << 20})
	wait(t, m, id, func(v View) bool { return v.Bytes > 17<<20 })
	m.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "barq.json"))
	if bytes.Contains(raw, []byte("key=")) {
		t.Error("a short-lived address was saved")
	}
	s.mu.Lock()
	before := s.got["v"]
	s.mu.Unlock()
	m2 := open(t, dir)
	watch(t, m2)
	m2.SetItemLimit(id, 0)
	v := wait(t, m2, id, is(Done))
	same(t, v.Path, s.files["v"])
	s.mu.Lock()
	defer s.mu.Unlock()
	if again := s.got["v"] - before; again > 30<<20-(8<<20) {
		t.Errorf("downloaded %d bytes again", again)
	}
}

// TestSiteRealVideo joins a real picture and a real sound.
func TestSiteRealVideo(t *testing.T) {
	ff := findFFmpeg("")
	if ff == "" {
		t.Skip("no ffmpeg here")
	}
	t.Parallel()
	dir := t.TempDir()
	make := func(name string, args ...string) []byte {
		p := filepath.Join(dir, name)
		if b, err := exec.Command(ff, append(append([]string{"-loglevel", "error", "-f", "lavfi", "-i"}, args...), p)...).CombinedOutput(); err != nil {
			t.Skipf("cannot make a sample: %v %s", err, b)
		}
		b, _ := os.ReadFile(p)
		return b
	}
	s := newTube(t)
	s.files["v"] = make("v.mp4", "testsrc=s=640x360:d=3", "-pix_fmt", "yuv420p", "-c:v", "libx264")
	s.files["a"] = make("a.m4a", "sine=d=3", "-c:a", "aac")
	s.infos = func(at func(string) string) any {
		return obj{"title": "joined", "formats": []obj{
			pageFormat("v", at("v"), obj{"height": 360, "vcodec": "avc1", "acodec": "none"}),
			pageFormat("a", at("a"), obj{"vcodec": "none", "acodec": "mp4a.40.2", "ext": "m4a"})}}
	}
	m := open(t, t.TempDir())
	watch(t, m)
	link := s.URL + "/watch"
	id := add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Best: true}})
	v := wait(t, m, id, is(Done))
	out, _ := exec.Command(ff, "-i", v.Path).CombinedOutput()
	if !strings.Contains(string(out), "Video: h264") || !strings.Contains(string(out), "Audio: aac") || !strings.HasSuffix(v.Path, "joined.mp4") {
		t.Fatalf("%s\n%s", v.Path, out)
	}
	id = add(t, m, AddRequest{URL: link, Stream: &Stream{URL: link, Site: true, Pick: "a", Sound: true, Ext: ".m4a"}, Again: true})
	v = wait(t, m, id, is(Done))
	out, _ = exec.Command(ff, "-i", v.Path).CombinedOutput()
	if strings.Contains(string(out), "Video:") || !strings.Contains(string(out), "Audio: aac") || !strings.HasSuffix(v.Path, "joined.m4a") {
		t.Fatalf("%s\n%s", v.Path, out)
	}
}

func TestToolProxy(t *testing.T) {
	t.Parallel()
	seen := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.URL.String()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	exe := os.Getenv("BARQ_REAL_YTDLP")
	if exe == "" {
		t.Skip("BARQ_REAL_YTDLP is not set")
	}
	m := open(t, t.TempDir())
	m.mu.Lock()
	m.tool = func() sites.Tool { return sites.Tool{Exe: exe} }
	m.mu.Unlock()
	u, _ := url.Parse(proxy.URL)
	for _, login := range []*url.Userinfo{nil, url.UserPassword("me", `p"a s`)} {
		u.User = login
		set := m.Settings()
		set.Proxy = Proxy{Mode: "manual", URL: u.String()}
		if err := m.SetSettings(set); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Look(t.Context(), "http://video.test/page"); err == nil {
			t.Fatal("no error")
		}
		select {
		case got := <-seen:
			if got != "http://video.test/page" {
				t.Fatal(got)
			}
		default:
			t.Fatalf("yt-dlp went around the proxy (%v)", login)
		}
		for len(seen) > 0 {
			<-seen
		}
	}
}
