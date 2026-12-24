package bt

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/dht/v2/krpc"
	peer_store "github.com/anacrolix/dht/v2/peer-store"
	"github.com/anacrolix/torrent/metainfo"

	"barq/internal/engine"
	"barq/internal/testsrv"
)

type src = testsrv.SeedFile

func seed(t *testing.T, name string, files ...src) *testsrv.Seeder {
	t.Helper()
	s, err := testsrv.Seed(t.TempDir(), name, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
func newEngine(t *testing.T, dir string) *Engine {
	e := New(Config{Dir: dir, Local: true, Upload: 1 << 20})
	t.Cleanup(e.Close)
	return e
}

func job(e *Engine, s *testsrv.Seeder, dir string, files ...int) *Job {
	return &Job{Engine: e, Magnet: s.Magnet, Files: files, Place: func(i *Info) (string, string) { return dir, i.Root() }}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	t.Cleanup(cancel)
	return c
}

func same(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s: %d bytes instead of %d (%v)", path, len(got), len(want), err)
	}
}

func tree(dir string) string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if rel, _ := filepath.Rel(dir, p); rel != "." && !d.IsDir() {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return strings.Join(out, " | ")
}

// TestFolder: from nothing but a magnet link to finished files. The names in
// it try to leave the folder and to use what Windows does not allow.
func TestFolder(t *testing.T) {
	t.Parallel()
	a, b, c, d := testsrv.Data(3<<20, 1), testsrv.Data(700_001, 2), testsrv.Data(5<<20, 3), testsrv.Data(900, 4)
	s := seed(t, `كورس: 1/2?`, src{Path: []string{"الدرس 1.mp4"}, Data: a}, src{Path: []string{"..", "..", "evil.exe"}, Data: b}, src{Path: []string{"sub", "CON.txt"}, Data: c}, src{Path: []string{"sub", "empty"}, Data: nil}, src{Path: []string{"a:b.txt"}, Data: d})
	e := newEngine(t, t.TempDir())
	i, err := e.Find(ctx(t), s.Magnet)
	if err != nil {
		t.Fatal(err)
	}
	if len(i.Files) != 5 || i.Size != int64(len(a)+len(b)+len(c)+len(d)) || i.Files[0].Path != "الدرس 1.mp4" || i.Largest(nil) != "sub/CON.txt" {
		t.Fatalf("%+v", i)
	}
	dir := t.TempDir()
	j := job(e, s, dir)
	p, err := j.Run(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != dir || strings.ContainsAny(filepath.Base(p), `:/?`) {
		t.Fatal(p)
	}
	same(t, filepath.Join(p, "الدرس 1.mp4"), a)
	list := tree(dir)
	if strings.Contains(list, ".part") || strings.Count(list, "|") != 4 && strings.Count(list, "|") != 3 {
		t.Fatal(list)
	}
	found := 0
	_ = filepath.WalkDir(p, func(f string, _ os.DirEntry, _ error) error {
		if b2, err := os.ReadFile(f); err == nil && (bytes.Equal(b2, b) || bytes.Equal(b2, c) || bytes.Equal(b2, d)) {
			found++
		}
		return nil
	})
	if found != 3 {
		t.Fatal(list)
	}
	if fi, _ := os.Stat(filepath.Join(p, "الدرس 1.mp4")); fi.Mode().Perm()&0o200 == 0 {
		t.Error("the file cannot be changed or deleted")
	}
	if g := j.Progress(); g.Bytes != i.Size || g.Size != i.Size || len(g.Segs) == 0 || g.Segs[0].Pos != g.Segs[0].End {
		t.Errorf("%+v", g)
	}
}

// TestChosen downloads one file in the middle. Its neighbours share pieces
// with it, and nothing of them may stay.
func TestChosen(t *testing.T) {
	t.Parallel()
	a, b, c := testsrv.Data(1_000_003, 1), testsrv.Data(2_000_005, 2), testsrv.Data(1_500_007, 3)
	s := seed(t, "pack", src{Path: []string{"one", "a.bin"}, Data: a}, src{Path: []string{"two", "b.bin"}, Data: b}, src{Path: []string{"three", "c.bin"}, Data: c})
	e := newEngine(t, t.TempDir())
	dir := t.TempDir()
	if _, err := e.Load(s.File); err != nil {
		t.Fatal(err)
	}
	p, err := job(e, s, dir, 1).Run(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	same(t, filepath.Join(p, "two", "b.bin"), b)
	if l := tree(dir); l != "pack/two/b.bin" {
		t.Fatal(l)
	}
	if _, err := os.Stat(filepath.Join(p, "one")); err == nil {
		t.Error("an empty folder is left")
	}
	if n := s.Given(); n > int64(len(b))+3*256<<10 {
		t.Errorf("received %d bytes for a file of %d", n, len(b))
	}
	if _, err := job(e, s, dir, 7).Run(ctx(t)); engine.CodeOf(err) != CodeBad {
		t.Error(err)
	}
}

// TestContinue stops in the middle and goes on with a new engine, as after a
// restart of the program. The speed limit is checked on the way.
func TestContinue(t *testing.T) {
	t.Parallel()
	data := testsrv.Data(24<<20, 5)
	s := seed(t, "big.iso", src{Path: nil, Data: data})
	store, dir := t.TempDir(), t.TempDir()
	e := New(Config{Dir: store, Local: true})
	t.Cleanup(e.Close)
	j := job(e, s, dir)
	j.Limits = []*engine.Limiter{engine.NewLimiter(0), engine.NewLimiter(6 << 20)}
	c, stop := context.WithCancel(ctx(t))
	done := make(chan error, 1)
	go func() { _, err := j.Run(c); done <- err }()
	for j.Progress().Bytes == 0 {
		time.Sleep(10 * time.Millisecond)
		if c.Err() != nil {
			t.Fatal("never started")
		}
	}
	began, from := time.Now(), j.Progress().Bytes
	for j.Progress().Bytes < 14<<20 && c.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if v := float64(j.Progress().Bytes-from) / time.Since(began).Seconds() / (1 << 20); v > 8.5 || v < 3.5 {
		t.Errorf("%.1f MB/s with a limit of 6", v)
	}
	at := time.Now()
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) || time.Since(at) > 8*time.Second { // a busy computer takes 3
		t.Fatalf("%v after %v", err, time.Since(at))
	}
	e.Close()
	if l := tree(dir); l != "big.iso.part" {
		t.Fatal(l)
	}
	before := s.Given()

	e = newEngine(t, store)
	j = job(e, s, dir)
	p, err := j.Run(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	same(t, p, data)
	// Pieces that were not whole yet are lost, everything else is kept.
	if again := s.Given() - before; again > 20<<20 {
		t.Errorf("received %d bytes again", again)
	}
}

func TestEraseIsCareful(t *testing.T) {
	t.Parallel()
	s := seed(t, "pack", src{Path: []string{"a.bin"}, Data: testsrv.Data(8<<20, 1)}, src{Path: []string{"in", "b.bin"}, Data: testsrv.Data(8<<20, 2)})
	e := newEngine(t, t.TempDir())
	dir := t.TempDir()
	j := job(e, s, dir)
	j.Limits = []*engine.Limiter{engine.NewLimiter(6 << 20)}
	c, stop := context.WithCancel(ctx(t))
	done := make(chan error, 1)
	go func() { _, err := j.Run(c); done <- err }()
	for j.Progress().Bytes < 9<<20 && c.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done
	mine := filepath.Join(dir, "pack", "in", "my notes.txt")
	_ = os.MkdirAll(filepath.Dir(mine), 0o755)
	_ = os.WriteFile(mine, []byte("x"), 0o600)
	other := filepath.Join(dir, "other.txt")
	_ = os.WriteFile(other, []byte("x"), 0o600)
	e.Erase(HashOf(s.Magnet), dir, "pack")
	if l := tree(dir); l != "other.txt | pack/in/my notes.txt" {
		t.Fatal(l)
	}
	e.Forget(HashOf(s.Magnet))
	if e.Known(HashOf(s.Magnet)) != nil {
		t.Error("still remembered")
	}
}

func TestOnlyWhenAllowed(t *testing.T) {
	t.Parallel()
	e := New(Config{Dir: t.TempDir(), Local: true, Direct: func() error { return &engine.Error{Code: CodeProxy, Err: errors.New("no")} }})
	defer e.Close()
	if _, err := e.Find(ctx(t), "magnet:?xt=urn:btih:"+strings.Repeat("ab", 20)); engine.CodeOf(err) != CodeProxy || e.Open() {
		t.Fatal(err)
	}
}

func TestNobody(t *testing.T) {
	t.Parallel()
	e := newEngine(t, t.TempDir())
	c, cancel := context.WithTimeout(t.Context(), 700*time.Millisecond)
	defer cancel()
	link := "magnet:?xt=urn:btih:" + strings.Repeat("cd", 20) + "&dn=x"
	if _, err := e.Find(c, link); engine.CodeOf(err) != CodeNobody {
		t.Fatal(err)
	}
	for _, a := range e.client.ListenAddrs() {
		if !strings.HasPrefix(a.String(), "127.0.0.1:") && !strings.HasPrefix(a.String(), "[::1]:") {
			t.Errorf("listens on %s during a test", a)
		}
	}
	// Asking again uses the search that is still going on.
	c2, cancel2 := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel2()
	if _, err := e.Find(c2, link); engine.CodeOf(err) != CodeNobody {
		t.Fatal(err)
	}
}

func TestLinksAndDamagedFiles(t *testing.T) {
	t.Parallel()
	h := strings.Repeat("0a", 20)
	for link, want := range map[string]string{
		"magnet:?xt=urn:btih:" + h:                              h,
		" MAGNET:?dn=x&xt=urn:btih:" + strings.ToUpper(h) + " ": h,
		"magnet:?xt=urn:btih:BIFAUCQKBIFAUCQKBIFAUCQKBIFAUCQK":  h, // the same in base32
		"magnet:?xt=urn:sha1:abc":                               "",
		"magnet:?dn=x":                                          "",
		"https://x/magnet:?xt=urn:btih:" + h:                    "",
		"":                                                      "",
	} {
		if got := HashOf(link); got != want {
			t.Errorf("%q: %q", link, got)
		}
	}
	good := seed(t, "x", src{Path: []string{"a"}, Data: testsrv.Data(600_000, 1)}).File
	if i, err := Read(good); err != nil || HashOf(i.Magnet) != i.Hash {
		t.Fatal(i, err)
	}
	for n := range good { // no damage may bring the program down
		b := bytes.Clone(good)
		b[n] ^= 0x15
		if i, err := Read(b); err == nil && i.Size <= 0 {
			t.Errorf("byte %d: %+v", n, i)
		}
		_, _ = Read(good[:n])
	}
	for _, raw := range []string{"", "d4:infod6:lengthi-5e4:name1:x12:piece lengthi1e6:pieces0:ee", "d4:infod6:lengthi5e4:name1:x12:piece lengthi0e6:pieces0:ee", "<html>"} {
		if i, err := Read([]byte(raw)); engine.CodeOf(err) != CodeBad || err == nil {
			t.Errorf("%q: %+v %v", raw, i, err)
		}
	}
}

// people remembers who has a torrent. The library's own list forgets the ports.
type people struct {
	mu  sync.Mutex
	all []krpc.NodeAddr
}

func (p *people) AddPeer(_ peer_store.InfoHash, who krpc.NodeAddr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all = append(p.all, who)
}

func (p *people) GetPeers(peer_store.InfoHash) []krpc.NodeAddr {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.all)
}

// TestPeopleAreFound: a magnet link that names nobody and no tracker. The only
// way is the distributed table, here a single node on this computer.
func TestPeopleAreFound(t *testing.T) {
	t.Parallel()
	want := testsrv.Data(3<<20, 5)
	s := seed(t, "alone.bin", src{Data: want})
	u, err := url.Parse(s.Magnet)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(u.Query().Get("x.pe"))
	num, _ := strconv.Atoi(port)
	node := func(store peer_store.Interface, known ...dht.Addr) *dht.Server {
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		c := dht.NewDefaultServerConfig()
		c.Conn, c.PeerStore = conn, store
		c.StartingNodes = func() ([]dht.Addr, error) { return known, nil }
		n, err := dht.NewServer(c)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.Close)
		return n
	}
	store := &people{}
	table := node(store)
	at := dht.NewAddr(table.Addr())
	hash := metainfo.NewHashFromHex(strings.TrimPrefix(u.Query().Get("xt"), "urn:btih:"))
	said, err := node(nil, at).AnnounceTraversal(hash, dht.AnnouncePeer(dht.AnnouncePeerOpts{Port: num}))
	if err != nil {
		t.Fatal(err)
	}
	defer said.Close()
	for range said.Peers { // it goes on only while somebody listens
	}
	if n := len(store.GetPeers(hash)); n != 1 {
		t.Fatal("the table knows", n, "people")
	}

	e := newEngine(t, t.TempDir())
	e.nodes = []dht.Addr{at}
	dir := t.TempDir()
	j := job(e, s, dir)
	j.Magnet = "magnet:?xt=urn:btih:" + hash.HexString()
	if _, err := j.Run(ctx(t)); err != nil {
		t.Fatal(err)
	}
	same(t, filepath.Join(dir, "alone.bin"), want)
}
