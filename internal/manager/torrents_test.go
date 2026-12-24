package manager

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"barq/internal/bt"
	"barq/internal/engine"
	"barq/internal/testsrv"
)

func init() { LocalTorrents = true }

func seed(t *testing.T, name string, files ...testsrv.SeedFile) *testsrv.Seeder {
	t.Helper()
	s, err := testsrv.Seed(t.TempDir(), name, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func dirList(dir string) string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if rel, _ := filepath.Rel(dir, p); d != nil && !d.IsDir() {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return strings.Join(out, " | ")
}

// TestTorrentDialog goes the way of the dialog: look inside, choose, add.
func TestTorrentDialog(t *testing.T) {
	t.Parallel()
	a, b := testsrv.Data(4*mb, 1), testsrv.Data(3*mb+7, 2)
	s := seed(t, "دورة", testsrv.SeedFile{Path: []string{"one.mkv"}, Data: a}, testsrv.SeedFile{Path: []string{"extra", "two.zip"}, Data: b})
	m := open(t, t.TempDir())
	r, err := m.Probe(t.Context(), s.Magnet, nil)
	if err != nil || r.Torrent == nil || len(r.Torrent.Files) != 2 || !r.Torrent.Folder || r.Name != "دورة" || r.Category != "Video" || r.Size != 7*mb+7 {
		t.Fatalf("%+v %v", r, err)
	}
	id := add(t, m, AddRequest{URL: r.Torrent.Link, Files: []int{1}})
	if v, _ := m.Get(id); v.Size != 3*mb+7 || v.Category != "Compressed" || !v.Torrent || v.Host != "torrent" {
		t.Errorf("%+v", v)
	}
	if x, err := m.Add(AddRequest{URL: s.Magnet}); err != nil || x.Duplicate != id {
		t.Errorf("%+v %v", x, err)
	}
	if _, err := m.Add(AddRequest{URL: s.Magnet, Again: true}); engine.CodeOf(err) != CodeTwice && m.IDs(Done) == nil {
		t.Error(err)
	}
	v := wait(t, m, id, is(Done))
	same(t, filepath.Join(v.Path, "extra", "two.zip"), b)
	if v.Name != "دورة" || filepath.Base(filepath.Dir(v.Path)) != "Compressed" || v.Bytes != v.Size || v.Size != 3*mb+7 {
		t.Errorf("%+v", v)
	}
	if l := dirList(m.Settings().Dir); l != "Compressed/دورة/extra/two.zip" {
		t.Error(l)
	}
	// Everything this time: another folder next to the first one.
	id2 := add(t, m, AddRequest{URL: s.Magnet, Dir: filepath.Dir(v.Path)})
	w := wait(t, m, id2, is(Done))
	same(t, filepath.Join(w.Path, "one.mkv"), a)
	if filepath.Base(w.Path) != "دورة (2)" {
		t.Error(w.Path)
	}
	if len(m.IDs(Failed)) > 0 {
		t.Error("something failed")
	}
}

// TestTorrentLife pauses, restarts the program, starts over and removes.
func TestTorrentLife(t *testing.T) {
	t.Parallel()
	data := testsrv.Data(12*mb, 3)
	s := seed(t, "film.mkv", testsrv.SeedFile{Data: data})
	dir := t.TempDir()
	m := open(t, dir)
	id := add(t, m, AddRequest{URL: s.Magnet, Limit: 5 * mb})
	half := func(v View) bool { return v.Bytes > 7*mb }
	wait(t, m, id, half)
	m.Pause(id)
	v := wait(t, m, id, is(Paused))
	if v.Name != "film.mkv" || v.Size != 12*mb || !v.Started {
		t.Errorf("%+v", v)
	}
	m.Resume(false, id)
	time.Sleep(200 * time.Millisecond)
	m.Close()

	m = open(t, dir) // goes on by itself
	part := filepath.Join(m.Settings().Dir, "Video", "film.mkv.part")
	if _, err := os.Stat(part); err != nil {
		t.Fatal(err)
	}
	m.Pause(id)
	wait(t, m, id, is(Paused))
	if err := m.Restart(id); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.Get(id); v.Bytes != 0 {
		t.Errorf("%+v", v)
	}
	m.SetItemLimit(id, 0)
	v = wait(t, m, id, is(Done))
	same(t, v.Path, data)
	if l := dirList(m.Settings().Dir); l != "Video/film.mkv" {
		t.Error(l)
	}

	again := add(t, m, AddRequest{URL: s.Magnet, Again: true, Limit: 2 * mb})
	wait(t, m, again, func(v View) bool { return v.Bytes > mb })
	m.Remove(true, again)
	m.Close() // ends the time in which it can be undone
	if l := dirList(m.Settings().Dir); l != "Video/film.mkv" {
		t.Error("left behind: ", l)
	}
	if l := dirList(filepath.Join(dir, "torrents")); !strings.Contains(l, bt.HashOf(s.Magnet)) {
		t.Error("the finished one has lost its torrent: ", l)
	}
}

// TestTorrentFile: a link to a .torrent file, with and without the dialog.
func TestTorrentFile(t *testing.T) {
	t.Parallel()
	s := seed(t, "pack", testsrv.SeedFile{Path: []string{"a.pdf"}, Data: testsrv.Data(mb, 1)})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "bad") {
			_, _ = w.Write([]byte("this is not a torrent"))
			return
		}
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(s.File)
	}))
	defer web.Close()
	m := open(t, t.TempDir())
	r, err := m.Probe(t.Context(), web.URL+"/get?id=7", nil)
	if err != nil || r.Torrent == nil || bt.HashOf(r.Torrent.Link) != bt.HashOf(s.Magnet) || r.Category != "Documents" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err = m.Probe(t.Context(), web.URL+"/bad.torrent", nil); err != nil || r.Torrent != nil || r.Name != "bad.torrent" {
		t.Fatalf("%+v %v", r, err)
	}
	id := add(t, m, AddRequest{URL: web.URL + "/x.torrent"})
	v := wait(t, m, id, is(Done))
	if r, err = m.ReadTorrentFile(v.Path); err != nil || r.Torrent == nil || len(r.Torrent.Files) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = m.ReadTorrentFile(m.Settings().Dir); engine.CodeOf(err) != bt.CodeBad {
		t.Error(err)
	}
}

func TestTorrentRules(t *testing.T) {
	t.Parallel()
	m := open(t, t.TempDir())
	link := "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20) + "&dn=Show+%5B01-12%5D"
	l, err := Expand(link + " " + link + "&tr=x http://a/[1-2].zip")
	if err != nil || len(l) != 3 || l[0] != link {
		t.Error(l, err)
	}
	s := m.Settings()
	if s.UploadKB != 256 {
		t.Error(s.UploadKB)
	}
	s.Proxy = Proxy{Mode: "manual", URL: "http://127.0.0.1:9"}
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Probe(t.Context(), link, nil); engine.CodeOf(err) != bt.CodeProxy {
		t.Error(err)
	}
	id := add(t, m, AddRequest{URL: link})
	v := wait(t, m, id, is(Failed))
	if v.Err != string(bt.CodeProxy) || v.Name != "Show [01-12]" || m.bt.Open() {
		t.Errorf("%+v", v)
	}
	if err := m.Relink(t.Context(), id, "http://127.0.0.1:9/x", nil); err == nil {
		t.Error("a torrent got a web link")
	}
}

// TestTorrentCopiesTogether removes two unfinished copies at the same moment
// and leaves the program open.
func TestTorrentCopiesTogether(t *testing.T) {
	t.Parallel()
	s := seed(t, "both.bin", testsrv.SeedFile{Data: testsrv.Data(12*mb, 11)})
	for range 4 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			m := open(t, dir)
			begin := func() string {
				id := add(t, m, AddRequest{URL: s.Magnet, Limit: 4 * mb})
				wait(t, m, id, func(v View) bool { return v.Bytes > mb })
				m.Pause(id)
				wait(t, m, id, is(Paused))
				return id
			}
			one := begin()
			m.Remove(false, one)
			two := begin()
			if m.Undo(one) != 1 {
				t.Fatal("not brought back")
			}
			m.Remove(true, one, two)
			time.Sleep(UndoWindow + 2*time.Second)
			if l := dirList(m.Settings().Dir); l != "" {
				t.Error("left behind: ", l)
			}
			if l := dirList(filepath.Join(dir, "torrents")); strings.Contains(l, bt.HashOf(s.Magnet)) {
				t.Error("still remembered: ", l)
			}
			if m.Undo(one, two) != 0 {
				t.Error("brought back without files")
			}
		})
	}
}

// TestTorrentCopies removes two unfinished copies of one torrent, and brings
// one back after the other has been downloading.
func TestTorrentCopies(t *testing.T) {
	t.Parallel()
	data := testsrv.Data(12*mb, 9)
	s := seed(t, "twice.bin", testsrv.SeedFile{Data: data})
	begin := func(m *Manager, enough int64) string {
		id := add(t, m, AddRequest{URL: s.Magnet, Limit: 4 * mb})
		wait(t, m, id, func(v View) bool { return v.Bytes > enough })
		m.Pause(id)
		wait(t, m, id, is(Paused))
		return id
	}
	for range 4 { // the order in which they are thrown away is random
		m := open(t, t.TempDir())
		m.Remove(true, begin(m, mb))
		m.Remove(true, begin(m, mb))
		m.Close()
		if l := dirList(m.Settings().Dir); l != "" {
			t.Fatal("left behind: ", l)
		}
	}

	m := open(t, t.TempDir())
	old := begin(m, mb)
	// On the internet the last piece may well come first, and the file has its
	// full length with holes in it.
	if v, _ := m.Get(old); os.Truncate(filepath.Join(v.Dir, v.Name+".part"), 12*mb) != nil {
		t.Fatal(v)
	}
	m.Remove(false, old)
	m.Remove(false, begin(m, 6*mb))
	if m.Undo(old) != 1 {
		t.Fatal("not brought back")
	}
	m.SetItemLimit(old, 0)
	m.Resume(true, old)
	v := wait(t, m, old, is(Done))
	same(t, v.Path, data)
}
