package manager

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/engine"
	"barq/internal/testsrv"
)

const mb = 1 << 20

func open(t *testing.T, dir string) *Manager {
	t.Helper()
	m, err := New(dir, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	s := m.Settings()
	s.Dir = filepath.Join(dir, "تنزيلات")
	s.Proxy.Mode = "none"
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	return m
}

func add(t *testing.T, m *Manager, r AddRequest) string {
	t.Helper()
	a, err := m.Add(r)
	if err != nil || a.ID == "" {
		t.Fatalf("add: %+v %v", a, err)
	}
	return a.ID
}

func wait(t *testing.T, m *Manager, id string, ok func(View) bool) View {
	t.Helper()
	var v View
	for range 1500 {
		v, _ = m.Get(id)
		if ok(v) {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out, item is %+v", v)
	return v
}

func is(s string) func(View) bool { return func(v View) bool { return v.Status == s } }

func same(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("wrong content (%d bytes, %v)", len(got), err)
	}
}

func TestQueueLimitAndCategories(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(3*mb, 1)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: mb / 2})
	defer s.Close()
	m := open(t, t.TempDir())
	var ids []string
	for _, n := range []string{"a.mp4", "b.zip", "c.pdf", "d.xyz"} {
		ids = append(ids, add(t, m, AddRequest{URL: s.URL + "/" + n}))
	}
	most := 0
	for len(m.IDs(Done)) < 4 {
		most = max(most, len(m.IDs(Running)))
		if len(m.IDs(Failed)) > 0 {
			t.Fatal("a download failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if most != 3 {
		t.Fatalf("%d ran at once, want 3", most)
	}
	for i, folder := range []string{"Video", "Compressed", "Documents", "تنزيلات"} {
		v, _ := m.Get(ids[i])
		if filepath.Base(v.Dir) != folder {
			t.Errorf("%s went to %s", v.Name, v.Dir)
		}
		same(t, v.Path, d)
	}
}

func TestSurvivesRestartAndKeepsSecrets(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(24*mb, 2)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 2 * mb, ETag: `"x"`})
	defer s.Close()
	dir := t.TempDir()
	m := open(t, dir)
	id := add(t, m, AddRequest{URL: s.URL + "/big.iso", Headers: map[string]string{"Cookie": "session=TOPSECRET", "X-Other": "dropped"}})
	wait(t, m, id, func(v View) bool { return v.Bytes > 5*mb })
	m.Close()
	raw, err := os.ReadFile(filepath.Join(dir, "barq.json"))
	if err != nil || bytes.Contains(raw, []byte("TOPSECRET")) {
		t.Fatalf("cookies are stored in plain text (%v)", err)
	}
	before := s.Sent.Load()
	m2, err := New(dir, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.mu.Lock()
	h := m2.headers(m2.items[id])
	m2.mu.Unlock()
	if h.Get("Cookie") != "session=TOPSECRET" || h.Get("X-Other") != "" {
		t.Fatalf("headers after restart: %v", h)
	}
	v := wait(t, m2, id, is(Done))
	same(t, v.Path, d)
	if again := s.Sent.Load() - before; again > 21*mb {
		t.Fatalf("downloaded %d MB again after restart", again/mb)
	}
}

// The window may be waiting for Close while the news about a download waits
// for the window.
func TestCloseEndsWhenNobodyListens(t *testing.T) {
	old := closeWait
	closeWait = 300 * time.Millisecond
	defer func() { closeWait = old }()
	s := testsrv.New(testsrv.Options{Data: testsrv.Data(24*mb, 3), ConnRate: mb})
	defer s.Close()
	dir, stuck := t.TempDir(), make(chan struct{})
	defer time.Sleep(300 * time.Millisecond) // it still writes its last lines
	defer close(stuck)
	var busy, waiting atomic.Bool
	m, err := New(dir, func(Event) {
		if busy.Load() {
			waiting.Store(true)
			<-stuck
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	set := m.Settings()
	set.Dir, set.Proxy.Mode = dir, "none"
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	id := add(t, m, AddRequest{URL: s.URL + "/a.zip"})
	wait(t, m, id, func(v View) bool { return v.Bytes > mb })
	busy.Store(true)
	for i := 0; !waiting.Load(); i++ {
		if i > 500 {
			t.Fatal("no news about a running download")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ended := make(chan struct{})
	go func() { m.Close(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waits for ever")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "barq.json"))
	if !bytes.Contains(raw, []byte(id)) {
		t.Fatal("the list was not saved")
	}
}
func TestPauseResumeRemoveUndo(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(16*mb, 3)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: mb})
	defer s.Close()
	m := open(t, t.TempDir())
	id := add(t, m, AddRequest{URL: s.URL + "/f.bin"})
	wait(t, m, id, func(v View) bool { return v.Bytes > 2*mb })
	m.Pause(id)
	v := wait(t, m, id, is(Paused))
	part := filepath.Join(v.Dir, v.Name+engine.PartSuffix)
	m.Remove(false, id)
	if _, ok := m.Get(id); ok {
		t.Fatal("still listed after removal")
	}
	if !exists(part) {
		t.Fatal("partial file deleted before the undo window passed")
	}
	if m.Undo(id) != 1 {
		t.Fatal("undo failed")
	}
	m.Resume(false, id)
	same(t, wait(t, m, id, is(Done)).Path, d)

	if a, err := m.Add(AddRequest{URL: s.URL + "/f.bin"}); err != nil || a.Duplicate != id {
		t.Fatalf("duplicate not noticed: %+v %v", a, err)
	}
	id2 := add(t, m, AddRequest{URL: s.URL + "/f.bin", Again: true})
	if v := wait(t, m, id2, is(Done)); v.Name != "f (1).bin" {
		t.Fatalf("second copy is called %q", v.Name)
	}
}

func TestReviveWithNewLink(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(16*mb, 4)
	o := testsrv.Options{Data: d, ConnRate: mb, Name: "movie.mkv"}
	s := testsrv.New(o)
	defer s.Close()
	m := open(t, t.TempDir())
	id := add(t, m, AddRequest{URL: s.URL + "/dl?token=old"})
	wait(t, m, id, func(v View) bool { return v.Bytes > 3*mb })
	m.Pause(id)
	wait(t, m, id, is(Paused))
	s.Expired.Store(true)
	m.Resume(false, id)
	if v := wait(t, m, id, is(Failed)); v.Err != "link_expired" {
		t.Fatalf("error is %q", v.Err)
	}
	fresh := testsrv.New(o)
	defer fresh.Close()
	got, ok := m.Revive(context.Background(), AddRequest{URL: fresh.URL + "/dl?token=new", Name: "movie.mkv", Size: int64(len(d))})
	if !ok || got != id {
		t.Fatal("the new link did not revive the old download")
	}
	same(t, wait(t, m, id, is(Done)).Path, d)
	if fresh.Sent.Load() > 14*mb {
		t.Fatal("started from the beginning")
	}
}

func TestSchedule(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s) // 2026-12-20 is a Sunday
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	night := Schedule{On: true, From: "22:00", To: "06:00", Days: []int{0}}
	for when, want := range map[string]bool{
		"2026-12-20 21:59": false, "2026-12-20 22:00": true, "2026-12-21 05:59": true,
		"2026-12-21 06:00": false, "2026-12-21 23:00": false, "2026-12-20 03:00": false,
	} {
		if night.Open(at(when)) != want {
			t.Errorf("%s: want %v", when, want)
		}
	}
}

func TestScheduleHoldsQueue(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(mb, 5)
	s := testsrv.New(testsrv.Options{Data: d})
	defer s.Close()
	m := open(t, t.TempDir())
	set := m.Settings()
	set.Schedule = Schedule{On: true, From: "02:00", To: "03:00", Days: []int{}}
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	id := add(t, m, AddRequest{URL: s.URL + "/f.bin"})
	time.Sleep(700 * time.Millisecond)
	if v, _ := m.Get(id); v.Status != Queued {
		t.Fatalf("ran outside the schedule: %s", v.Status)
	}
	m.Resume(true, id) // "start now" ignores the schedule
	wait(t, m, id, is(Done))
}

func TestExpand(t *testing.T) {
	got, err := Expand("https://a.com/f[08-11].zip\nnot a link\nhttps://a.com/f08.zip https://b.com/x ftp://c.com/y.zip file:///c:/z")
	want := "https://a.com/f08.zip https://a.com/f09.zip https://a.com/f10.zip https://a.com/f11.zip https://b.com/x ftp://c.com/y.zip"
	if err != nil || strings.Join(got, " ") != want {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := Expand("https://a.com/[1-999999999]"); err == nil {
		t.Fatal("accepted a huge range")
	}
}

func TestPickProxy(t *testing.T) {
	for _, c := range []struct{ server, skip, u, want string }{
		{"10.0.0.1:8080", "", "https://x.com/", "http://10.0.0.1:8080"},
		{"http=a:1;https=b:2", "", "https://x.com/", "http://b:2"},
		{"socks=c:3", "", "http://x.com/", "socks5://c:3"},
		{"10.0.0.1:8080", "*.local;<local>", "http://nas/", ""},
		{"10.0.0.1:8080", "*.x.com", "http://a.x.com/", ""},
		{"10.0.0.1:8080", "", "http://127.0.0.1/", ""},
	} {
		u, _ := url.Parse(c.u)
		p, err := pickProxy(c.server, c.skip, u)
		got := ""
		if p != nil {
			got = p.String()
		}
		if err != nil || got != c.want {
			t.Errorf("%+v: got %q %v", c, got, err)
		}
	}
}

func TestDamagedList(t *testing.T) {
	dir := t.TempDir()
	good := storeFile{Version: 1, Settings: defaults(), Items: []*Item{{ID: "1", Status: Done, Name: "x"}}}
	if err := writeAtomic(filepath.Join(dir, "barq.json"), good); err != nil {
		t.Fatal(err)
	}
	load(dir) // makes the backup
	if err := os.WriteFile(filepath.Join(dir, "barq.json"), []byte(`{"items":[{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := load(dir); len(s.Items) != 1 {
		t.Fatal("the list was lost")
	}
}

// Two videos whose pages have the same title must not share a folder.
func TestSameVideoTitle(t *testing.T) {
	t.Parallel()
	m := open(t, t.TempDir())
	names := map[string]bool{}
	for i, title := range []string{"فيلم", "فيلم", "فيلم.mp4", strings.Repeat("ط", 300), strings.Repeat("ط", 300)} {
		link := "http://127.0.0.1:1/" + string(rune('a'+i)) + ".m3u8"
		id := add(t, m, AddRequest{URL: link, Name: title, Later: true, Stream: &Stream{URL: link}})
		v, _ := m.Get(id)
		names[strings.ToLower(videoJob("d", v.Name).WorkDir())] = true
	}
	if len(names) != 5 {
		t.Fatalf("names clash: %v", names)
	}
}

func TestTakeOver(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(2*mb, 9)
	s := testsrv.New(testsrv.Options{Data: d})
	defer s.Close()
	page := testsrv.New(testsrv.Options{Data: []byte("<html>please sign in</html>"), Type: "text/html; charset=utf-8", NoLength: true})
	defer page.Close()
	gone := testsrv.New(testsrv.Options{Data: d})
	gone.Expired.Store(true)
	defer gone.Close()

	dir := t.TempDir()
	var complaints atomic.Int32
	m, err := New(dir, func(e Event) {
		if e.Failed != nil {
			complaints.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	set := m.Settings()
	set.Dir, set.Proxy.Mode = filepath.Join(dir, "d"), "none"
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	v, err := m.TakeOver(ctx, AddRequest{URL: s.URL + "/x?id=1", Name: "report.zip", Size: int64(len(d)), Mime: "application/zip"})
	if err != nil {
		t.Fatal(err)
	}
	v = wait(t, m, v.ID, is(Done))
	if v.Name != "report.zip" {
		t.Errorf("saved as %q", v.Name)
	}
	same(t, v.Path, d)

	for name, r := range map[string]AddRequest{
		"refused":    {URL: gone.URL + "/f.zip", Name: "f.zip", Size: int64(len(d))},
		"wrong size": {URL: s.URL + "/f.zip", Name: "f.zip", Size: 12345},
		"login page": {URL: page.URL + "/f.zip", Name: "f.zip", Size: -1, Mime: "application/zip"},
	} {
		if v, err := m.TakeOver(ctx, r); err == nil {
			t.Errorf("%s: taken over as %+v", name, v)
		}
	}
	if n := len(m.List()); n != 1 {
		t.Errorf("%d items in the list, want only the good one", n)
	}
	if n := complaints.Load(); n != 0 {
		t.Errorf("the user was told about %d failures the browser takes care of", n)
	}

	// A full queue is no reason to give the download back.
	set.MaxActive = 1
	if err := m.SetSettings(set); err != nil {
		t.Fatal(err)
	}
	slow := testsrv.New(testsrv.Options{Data: d, ConnRate: 64 << 10})
	defer slow.Close()
	add(t, m, AddRequest{URL: slow.URL + "/slow.bin"})
	wait(t, m, m.List()[1].ID, is(Running))
	if v, err = m.TakeOver(ctx, AddRequest{URL: s.URL + "/next.zip", Name: "next.zip", Size: int64(len(d))}); err != nil || v.Status != Queued {
		t.Errorf("queued hand-over: %+v %v", v, err)
	}
}
