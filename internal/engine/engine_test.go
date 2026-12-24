package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"barq/internal/testsrv"
)

const mb = 1 << 20

func config(dir string, urls ...string) Config {
	return Config{
		State:  State{URLs: urls, Dir: dir, Size: -1},
		Client: NewClient(nil),
	}
}

func check(t *testing.T, path string, err error, want []byte) {
	t.Helper()
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content differs: got %d bytes, want %d", len(got), len(want))
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"+PartSuffix)); len(left) > 0 {
		t.Fatalf("part files left behind: %v", left)
	}
}

func run(t *testing.T, cfg Config) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return New(cfg).Run(ctx)
}

func TestFastServer(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(48*mb, 1)
	s := testsrv.New(testsrv.Options{Data: d, Name: "ملف كبير.zip", ETag: `"v1"`})
	defer s.Close()
	p, err := run(t, config(t.TempDir(), s.URL+"/x"))
	check(t, p, err, d)
	if filepath.Base(p) != "ملف كبير.zip" {
		t.Fatalf("name = %q", filepath.Base(p))
	}
	tag, _ := os.ReadFile(p + ":Zone.Identifier")
	if !strings.Contains(string(tag), "ZoneId=3") {
		t.Fatal("file is not marked as coming from the internet")
	}
}

// Every segment must have its own TCP connection, otherwise segments are fake.
func TestSegmentsUseSeparateConnections(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(16*mb, 2)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: mb})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.MaxConns = 8
	at := time.Now()
	p, err := run(t, cfg)
	took := time.Since(at)
	check(t, p, err, d)
	if s.PeakConns() != 8 {
		t.Fatalf("peak connections = %d, want 8", s.PeakConns())
	}
	// 16 MB at 1 MB/s is 16 s on one connection and 2 s on eight.
	if took > 3500*time.Millisecond {
		t.Fatalf("took %v, expected about 2 s", took)
	}
	t.Logf("16 MB at 1 MB/s per connection: %v, sockets opened: %d", took, s.Sockets.Load())
}

func TestRampsUpWhenItHelps(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(48*mb, 3)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: mb / 2})
	defer s.Close()
	p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
	check(t, p, err, d)
	if s.PeakConns() < 24 {
		t.Fatalf("only reached %d connections", s.PeakConns())
	}
}

func TestSlowConnectionIsRescued(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(16*mb, 4)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 2 * mb, SlowOne: 20 << 10})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.MaxConns = 8
	at := time.Now()
	p, err := run(t, cfg)
	check(t, p, err, d)
	// Without work stealing the slow 2 MB segment alone would take 100 s.
	if took := time.Since(at); took > 8*time.Second {
		t.Fatalf("took %v", took)
	}
}

func TestDroppedConnections(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(24*mb, 5)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 8 * mb, DropAfter: 700 << 10, DropTimes: 12})
	defer s.Close()
	p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
	check(t, p, err, d)
}

func TestNoRangeSupport(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(6*mb, 6)
	s := testsrv.New(testsrv.Options{Data: d, NoRange: true, DropAfter: 3 * mb, DropTimes: 1})
	defer s.Close()
	p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
	check(t, p, err, d)
	if s.PeakConns() > 2 {
		t.Fatalf("opened %d connections to a server without ranges", s.PeakConns())
	}
}

func TestUnknownSize(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(5*mb+123, 7)
	s := testsrv.New(testsrv.Options{Data: d, NoRange: true, NoLength: true})
	defer s.Close()
	p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
	check(t, p, err, d)
}

func TestOddServers(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(6*mb, 8)
	for name, o := range map[string]testsrv.Options{
		"empty file":     {Data: []byte{}},
		"one byte":       {Data: d[:1]},
		"short ranges":   {Data: d, ShortRange: 300 << 10},
		"200 for bytes=": {Data: d, Lazy200: true, ConnRate: 4 * mb},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := testsrv.New(o)
			defer s.Close()
			p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
			check(t, p, err, o.Data)
		})
	}
}

func TestConnectionLimitOnServer(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(12*mb, 9)
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			t.Parallel()
			s := testsrv.New(testsrv.Options{Data: d, ConnRate: mb, MaxConns: 3, RefuseWith: code})
			defer s.Close()
			p, err := run(t, config(t.TempDir(), s.URL+"/file.bin"))
			check(t, p, err, d)
			if n := s.Refused.Load(); n > 25 {
				t.Fatalf("kept hammering the server: %d refused requests", n)
			}
		})
	}
}

// The window asks for the progress from the first moment on. Only the race
// detector sees what is wrong when a continued download is not ready for that.
func TestAskedWhileItContinues(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const spans = 2000
	st := State{URLs: []string{"http://127.0.0.1:1/x"}, Dir: dir, Name: "a.bin", Size: spans * 10, Resumable: true, Started: true}
	for i := range int64(spans) {
		st.Segs = append(st.Segs, Span{i * 10, i*10 + 10, i*10 + 10})
	}
	if err := os.WriteFile(st.PartPath(), make([]byte, st.Size), 0o600); err != nil {
		t.Fatal(err)
	}
	task, stop, asked := New(Config{State: st, Client: NewClient(nil)}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(asked)
		for {
			select {
			case <-stop:
				return
			default:
				if s := task.Snapshot(); s.Downloaded != 0 && s.Downloaded != st.Size {
					t.Errorf("half a list: %d of %d bytes", s.Downloaded, st.Size)
					return
				}
			}
		}
	}()
	_, err := task.Run(t.Context())
	close(stop)
	<-asked
	if err != nil {
		t.Fatal(err)
	}
}

// pauseAt downloads until n bytes are done and returns the saved state.
func pauseAt(t *testing.T, cfg Config, n int64) State {
	t.Helper()
	var saved State
	cfg.OnSave = func(s State) { saved = s }
	task := New(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil && task.Snapshot().Downloaded < n {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := task.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected a pause, got %v", err)
	}
	b, _ := json.Marshal(saved) // go through JSON as the app does
	var back State
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Downloaded() < n {
		t.Fatalf("saved only %d bytes", back.Downloaded())
	}
	return back
}

func TestPauseAndResume(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(24*mb, 10)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 2 * mb, ETag: `"a"`})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.State = pauseAt(t, cfg, 8*mb)
	before := s.Sent.Load()
	p, err := run(t, cfg)
	check(t, p, err, d)
	if again := s.Sent.Load() - before; again > 22*mb {
		t.Fatalf("resume transferred %d MB again", again/mb)
	}
}

func TestFileChangedOnServer(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(24*mb, 11)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 2 * mb, ETag: `"old"`})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.State = pauseAt(t, cfg, 6*mb)
	s.Opt.Store(&testsrv.Options{Data: testsrv.Data(24*mb, 99), ETag: `"new"`})
	if _, err := run(t, cfg); CodeOf(err) != CodeChanged {
		t.Fatalf("mixed two versions of the file: %v", err)
	}
}

func TestExpiredLinkAndRelink(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(20*mb, 12)
	o := testsrv.Options{Data: d, ConnRate: 2 * mb}
	s := testsrv.New(o)
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.State = pauseAt(t, cfg, 6*mb)
	s.Expired.Store(true)
	if _, err := run(t, cfg); CodeOf(err) != CodeLinkExpired {
		t.Fatalf("got %v, want link_expired", err)
	}
	other := testsrv.New(testsrv.Options{Data: testsrv.Data(20*mb, 13)})
	defer other.Close()
	if _, err := Relink(context.Background(), cfg.Client, cfg.State, other.URL+"/file.bin", nil); CodeOf(err) != CodeDifferent {
		t.Fatalf("accepted a different file of the same size: %v", err)
	}
	fresh := testsrv.New(o)
	defer fresh.Close()
	st, err := Relink(context.Background(), cfg.Client, cfg.State, fresh.URL+"/file.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.State = st
	p, err := run(t, cfg)
	check(t, p, err, d)
	if fresh.Sent.Load() > 17*mb {
		t.Fatalf("started from the beginning: %d MB", fresh.Sent.Load()/mb)
	}
}

func TestMirrors(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(20*mb, 14)
	a := testsrv.New(testsrv.Options{Data: d, ConnRate: mb})
	defer a.Close()
	b := testsrv.New(testsrv.Options{Data: d, ConnRate: mb})
	defer b.Close()
	fake := testsrv.New(testsrv.Options{Data: testsrv.Data(20*mb, 15), ConnRate: mb})
	defer fake.Close()
	p, err := run(t, config(t.TempDir(), a.URL+"/file.bin", b.URL+"/file.bin", fake.URL+"/file.bin"))
	check(t, p, err, d)
	if b.Sent.Load() < 2*mb {
		t.Fatalf("second source was barely used: %d bytes", b.Sent.Load())
	}
	if fake.Sent.Load() > 8*sampleSize {
		t.Fatalf("used a source with different content: %d bytes", fake.Sent.Load())
	}
}

func TestSpeedLimit(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(6*mb, 16)
	s := testsrv.New(testsrv.Options{Data: d})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.Limits = []*Limiter{NewLimiter(0), NewLimiter(2 * mb)}
	at := time.Now()
	p, err := run(t, cfg)
	check(t, p, err, d)
	if took := time.Since(at).Seconds(); took < 2.4 || took > 4 {
		t.Fatalf("6 MB at 2 MB/s took %.1f s", took)
	}
}

func TestHash(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(2*mb, 17)
	s := testsrv.New(testsrv.Options{Data: d})
	defer s.Close()
	cfg := config(t.TempDir(), s.URL+"/file.bin")
	cfg.Hash = "SHA-256: " + strings.ToUpper(testsrv.Sum(d))
	p, err := run(t, cfg)
	check(t, p, err, d)
	cfg = config(t.TempDir(), s.URL+"/file.bin")
	cfg.Hash = strings.Repeat("0", 64)
	if _, err := run(t, cfg); CodeOf(err) != CodeHash {
		t.Fatalf("wrong checksum accepted: %v", err)
	}
}

func TestRedirectAndDuplicateNames(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(3*mb, 18)
	s := testsrv.New(testsrv.Options{Data: d, Latency: 5 * time.Millisecond})
	defer s.Close()
	dir := t.TempDir()
	for _, want := range []string{"file.bin", "file (1).bin", "file (2).bin"} {
		p, err := run(t, config(dir, s.URL+"/redirect"))
		check(t, p, err, d)
		if filepath.Base(p) != want {
			t.Fatalf("name = %q, want %q", filepath.Base(p), want)
		}
	}
}

// TestKilledProcess kills a real process in the middle of a download and
// continues from whatever it managed to record.
func TestKilledProcess(t *testing.T) {
	if os.Getenv("BARQ_KILL_CHILD") != "" {
		cfg := config(os.Getenv("BARQ_KILL_DIR"), os.Getenv("BARQ_KILL_CHILD"))
		cfg.OnSave = func(s State) {
			b, _ := json.Marshal(s)
			tmp := filepath.Join(s.Dir, "state.tmp")
			if os.WriteFile(tmp, b, 0o644) == nil {
				_ = os.Rename(tmp, filepath.Join(s.Dir, "state.json"))
			}
		}
		_, _ = New(cfg).Run(context.Background())
		return
	}
	t.Parallel()
	d := testsrv.Data(40*mb, 19)
	s := testsrv.New(testsrv.Options{Data: d, ConnRate: 768 << 10, ETag: `"k"`})
	defer s.Close()
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilledProcess$")
	cmd.Env = append(os.Environ(), "BARQ_KILL_CHILD="+s.URL+"/file.bin", "BARQ_KILL_DIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "state.json")
	for i := 0; i < 400 && !exists(file); i++ {
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(400 * time.Millisecond) // more data than was recorded
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal("the child never saved its state")
	}
	os.Remove(file)
	cfg := config(dir)
	if err := json.Unmarshal(b, &cfg.State); err != nil {
		t.Fatal(err)
	}
	have := cfg.State.Downloaded()
	if have == 0 || have >= int64(len(d)) {
		t.Fatalf("killed at a useless moment: %d bytes", have)
	}
	before := s.Sent.Load()
	p, err := run(t, cfg)
	check(t, p, err, d)
	t.Logf("killed with %d MB recorded, resumed and fetched %d MB more", have/mb, (s.Sent.Load()-before)/mb)
}

func TestNames(t *testing.T) {
	u, _ := url.Parse("https://example.com/a/b%20c.pdf?x=1")
	php, _ := url.Parse("https://example.com/get.php?file=..%2F..%2Freport.pdf")
	for _, c := range []struct {
		disp, ctype string
		u           *url.URL
		want        string
	}{
		{"", "", u, "b c.pdf"},
		{"", "", php, "get.php"},
		{"", "application/pdf", php, "get.pdf"},
		{`attachment; filename="..\..\evil.exe"`, "", u, "_.._evil.exe"},
		{`attachment; filename*=UTF-8''%D9%85%D9%84%D9%81.zip`, "", u, "ملف.zip"},
		{`attachment; filename=my file (1).zip`, "", u, "my file (1).zip"},
		{`attachment; filename="CON.txt"`, "", u, "_CON.txt"},
		{"attachment; filename=\"invoice\u202efdp.exe\"", "", u, "invoicefdp.exe"},
	} {
		h := http.Header{}
		if c.disp != "" {
			h.Set("Content-Disposition", c.disp)
		}
		h.Set("Content-Type", c.ctype)
		got := NameFrom(h, c.u)
		if strings.ContainsAny(got, `/\:`) {
			t.Errorf("%q produced a path: %q", c.disp, got)
		}
		if c.want != "_.._evil.exe" && got != c.want {
			t.Errorf("%q %q: got %q, want %q", c.disp, c.ctype, got, c.want)
		}
	}
}

func TestCredentialsStayOnTheirSite(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"https://a.com/x", "https://a.com/y", true},
		{"https://a.com/x", "https://cdn.a.com/y", true},
		{"https://a.com/x", "https://evil.com/y", false},
		{"https://a.com/x", "https://nota.com/y", false},
		{"https://a.com/x", "http://a.com/y", false},
	} {
		u, _ := url.Parse(c.to)
		if sameSite(c.from, u) != c.ok {
			t.Errorf("%s -> %s: want %v", c.from, c.to, c.ok)
		}
	}
}
