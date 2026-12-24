package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func keys(t *testing.T) (string, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pub), priv
}

func release(version string, body []byte) Release {
	h := sha256.Sum256(body)
	return Release{Version: version, File: "Barq-" + version + ".zip", Size: int64(len(body)), SHA256: hex.EncodeToString(h[:]), Notes: map[string]string{"ar": "جديد"}}
}

func serve(t *testing.T, pages map[string]http.HandlerFunc) string {
	m := http.NewServeMux()
	for p, h := range pages {
		m.HandleFunc(p, h)
	}
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)
	return s.URL
}

func give(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}
}

func TestCheck(t *testing.T) {
	pub, priv := keys(t)
	otherPub, otherPriv := keys(t)
	sign := func(r Release, k ed25519.PrivateKey) []byte {
		b, err := Sign(r, k)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	good := sign(release("0.10.0", []byte("x")), priv)
	raw := func(data string) []byte { // signed, but not made by Sign
		b, _ := json.Marshal(envelope{Data: data, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(purpose+data)))})
		return b
	}
	bare := func(data string) []byte { // signed for another purpose
		b, _ := json.Marshal(envelope{Data: data, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(data)))})
		return b
	}
	info, _ := json.Marshal(release("0.10.0", []byte("x")))
	bad := func(change func(*Release)) []byte {
		r := release("0.10.0", []byte("x"))
		change(&r)
		b, _ := json.Marshal(r)
		return raw(string(b))
	}
	for name, c := range map[string]struct {
		body    []byte
		key     string
		current string
		found   bool
		err     error
	}{
		"newer":               {good, pub, "0.9.9", true, nil},
		"same":                {good, pub, "0.10.0", false, nil},
		"older":               {good, pub, "0.11.0", false, nil},
		"signed by another":   {sign(release("0.10.0", []byte("x")), otherPriv), pub, "0.9.9", false, ErrSignature},
		"changed":             {bytes.Replace(good, []byte("0.10.0"), []byte("0.20.0"), 1), pub, "0.9.9", false, ErrSignature},
		"no signature":        {[]byte(`{"data":"{}","sig":""}`), pub, "0.9.9", false, ErrSignature},
		"not even an answer":  {[]byte(`<html>`), pub, "0.9.9", false, ErrSignature},
		"another purpose":     {bare(string(info)), pub, "0.9.9", false, ErrSignature},
		"no key":              {good, "", "0.9.9", false, ErrOff},
		"half a key":          {good, "AAAA", "0.9.9", false, ErrOff},
		"key of another":      {good, otherPub, "0.9.9", false, ErrSignature},
		"file somewhere else": {bad(func(r *Release) { r.File = "../x.zip" }), pub, "0.9.9", false, ErrPackage},
		"file on another web": {bad(func(r *Release) { r.File = "https://x.example/x.zip" }), pub, "0.9.9", false, ErrPackage},
		"no size":             {bad(func(r *Release) { r.Size = 0 }), pub, "0.9.9", false, ErrPackage},
		"no checksum":         {bad(func(r *Release) { r.SHA256 = "" }), pub, "0.9.9", false, ErrPackage},
		"strange version":     {bad(func(r *Release) { r.Version = "9.9.9-x" }), pub, "0.9.9", false, ErrPackage},
	} {
		t.Run(name, func(t *testing.T) {
			s := Source{Base: serve(t, map[string]http.HandlerFunc{"/files/update.json": give(c.body)}) + "/files", Key: c.key, Client: http.DefaultClient, Local: true}
			r, err := s.Check(context.Background(), c.current)
			if !errors.Is(err, c.err) || (r != nil) != c.found {
				t.Fatalf("got %+v, %v", r, err)
			}
		})
	}
}

// Everything must come over https, on every step of the way.
func TestOnlyHTTPS(t *testing.T) {
	pub, priv := keys(t)
	good, _ := Sign(release("9.0.0", []byte("x")), priv)
	plain := serve(t, map[string]http.HandlerFunc{"/update.json": give(good)})
	safe := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/down/") {
			http.Redirect(w, r, plain+"/update.json", http.StatusFound)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/latest/") { // as GitHub does it
			http.Redirect(w, r, "/files/update.json", http.StatusFound)
			return
		}
		_, _ = w.Write(good)
	}))
	defer safe.Close()
	for base, want := range map[string]error{plain: ErrUnsafe, safe.URL + "/down": ErrUnsafe, safe.URL + "/latest": nil, "file:///c:/x": ErrUnsafe} {
		s := Source{Base: base, Key: pub, Client: safe.Client()}
		if r, err := s.Check(context.Background(), "1.0.0"); !errors.Is(err, want) || (want == nil) != (r != nil) {
			t.Errorf("%s: %+v, %v", base, r, err)
		}
	}
	// Tests may use http, but not leave this computer.
	if (Source{Local: true}).safe(mustParse(t, "http://192.168.1.5/x")) {
		t.Error("http to another computer")
	}
}

// GitHub answers with its own address for the version, and that one with the
// address of another server, which has the files. A download that breaks is
// taken up again through both.
func TestFilesOnAnotherServer(t *testing.T) {
	pause = 10 * time.Millisecond
	defer func() { pause = 2 * time.Second }()
	pub, priv := keys(t)
	body := make([]byte, 700<<10)
	_, _ = rand.Read(body)
	want := release("9.0.0", body)
	info, _ := Sign(want, priv)
	var ranges []string
	files := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.URL.Query().Get("ticket") != "1" {
			t.Errorf("asked for %s%s", r.Host, r.URL)
		}
		if strings.HasSuffix(r.URL.Path, "/update.json") {
			_, _ = w.Write(info)
			return
		}
		ranges = append(ranges, r.Header.Get("Range"))
		if len(ranges) == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body[:200<<10])
			panic(http.ErrAbortHandler)
		}
		give(body)(w, r)
	}))
	defer files.Close()
	page := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/barq/releases/latest/download/"); ok {
			http.Redirect(w, r, "/barq/releases/download/v9.0.0/"+name, http.StatusFound)
			return
		}
		http.Redirect(w, r, "https://example.com"+strings.TrimPrefix(r.URL.Path, "/barq")+"?ticket=1", http.StatusFound)
	}))
	defer page.Close()
	way := page.Client().Transport.(*http.Transport).Clone() // the certificate is for example.com too
	way.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "example.com:") {
			addr = files.Listener.Addr().String()
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	defer way.CloseIdleConnections()
	s := Source{Base: page.URL + "/barq/releases/latest/download", Key: pub, Client: &http.Client{Transport: way}}
	r, err := s.Check(context.Background(), "1.0.0")
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	to := filepath.Join(t.TempDir(), "x.zip")
	if err := s.Download(context.Background(), *r, to, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(to); !bytes.Equal(got, body) || len(ranges) != 2 || !strings.HasPrefix(ranges[1], "bytes=") {
		t.Fatalf("%d bytes, asked for %q", len(got), ranges)
	}
}

func TestDownload(t *testing.T) {
	pause, patience = 10*time.Millisecond, 400*time.Millisecond
	defer func() { pause, patience = 2*time.Second, time.Minute }()
	body := make([]byte, 900<<10)
	_, _ = rand.Read(body)
	r := release("1.0.0", body)
	calls := 0
	breaks := func(w http.ResponseWriter, q *http.Request) { // gives a third and hangs up
		calls++
		from := 0
		if s, ok := strings.CutPrefix(q.Header.Get("Range"), "bytes="); ok {
			from, _ = strconv.Atoi(strings.TrimSuffix(s, "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		_, _ = w.Write(body[from:min(from+300<<10, len(body))])
		if from+300<<10 < len(body) {
			panic(http.ErrAbortHandler)
		}
	}
	first := true
	for name, c := range map[string]struct {
		h   http.HandlerFunc
		err error
	}{
		"plain":  {give(body), nil},
		"breaks": {breaks, nil},
		"does not know ranges": {func(w http.ResponseWriter, q *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			if first {
				first = false
				_, _ = w.Write(body[:100<<10])
				panic(http.ErrAbortHandler)
			}
			_, _ = w.Write(body)
		}, nil},
		"falls silent once": {func() http.HandlerFunc {
			n := 0
			return func(w http.ResponseWriter, q *http.Request) {
				if n++; n == 1 {
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
					_, _ = w.Write(body[:100<<10])
					w.(http.Flusher).Flush()
					<-q.Context().Done()
					return
				}
				give(body)(w, q)
			}
		}(), nil},
		"another file":    {give(bytes.Repeat([]byte("x"), len(body))), ErrPackage},
		"longer":          {give(append([]byte("x"), body...)), ErrPackage},
		"not there":       {http.NotFound, statusError(404)},
		"always hangs up": {func(w http.ResponseWriter, q *http.Request) { panic(http.ErrAbortHandler) }, errAny},
	} {
		t.Run(name, func(t *testing.T) {
			s := Source{Base: serve(t, map[string]http.HandlerFunc{"/" + r.File: c.h}), Key: "x", Client: http.DefaultClient, Local: true}
			to := filepath.Join(t.TempDir(), "x.zip")
			last := int64(0)
			err := s.Download(context.Background(), r, to, func(n int64) { last = n })
			if c.err == errAny && err != nil {
				return
			}
			if !errors.Is(err, c.err) {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(to); c.err == nil && (!bytes.Equal(got, body) || last != r.Size) {
				t.Fatalf("%d bytes, last news %d", len(got), last)
			}
		})
	}
	if calls != 3 {
		t.Errorf("%d requests for a file that came in three pieces", calls)
	}
}

var errAny = errors.New("any")

func pack(t *testing.T, files map[string]string) string {
	p := filepath.Join(t.TempDir(), "p.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, s := range files {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(s))
	}
	if err := errors.Join(z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return p
}

func fill(t *testing.T, dir string, files map[string]string) {
	for n, s := range files {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(s), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, dir string) map[string]string {
	m := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		m[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func same(a, b map[string]string) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestUnpackRefuses(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"outside":             {"Barq/Barq.exe": "x", "Barq/../../evil.exe": "x"},
		"another folder":      {"Barq/Barq.exe": "x", "Other/x": "x"},
		"backslash":           {"Barq/Barq.exe": "x", `Barq/..\evil.exe`: "x"},
		"drive":               {"Barq/Barq.exe": "x", "Barq/C:/evil.exe": "x"},
		"stream":              {"Barq/Barq.exe": "x", "Barq/Barq.exe:hidden": "x"},
		"device":              {"Barq/Barq.exe": "x", "Barq/NUL": "x"},
		"our own names":       {"Barq/Barq.exe": "x", "Barq/.barq-old/x": "x"},
		"no program":          {"Barq/README.txt": "x"},
		"program is a folder": {"Barq/Barq.exe/x": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			app := filepath.Join(root, "app")
			fill(t, app, map[string]string{"Barq.exe": "old"})
			if err := Unpack(pack(t, files), app); !errors.Is(err, ErrPackage) {
				t.Fatal(err)
			}
			if got := read(t, root); !same(got, map[string]string{"app/Barq.exe": "old"}) {
				t.Fatal(got)
			}
		})
	}
	app := t.TempDir()
	if err := os.WriteFile(filepath.Join(app, "x.zip"), []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(filepath.Join(app, "x.zip"), app); !errors.Is(err, ErrPackage) {
		t.Fatal(err)
	}
}

var (
	before = map[string]string{"Barq.exe": "old", "barq-host.exe": "old host", "extension/manifest.json": "old m", "extension/gone.js": "old g", "README.txt": "old r", "yt-dlp.exe": "the user's", "mine.txt": "the user's"}
	pkg    = map[string]string{"Barq/Barq.exe": "new", "Barq/barq-host.exe": "new host", "Barq/extension/manifest.json": "new m", "Barq/README.txt": "new r", "Barq/yt-dlp/yt-dlp.exe": "new tool", "Barq/yt-dlp/_internal/a.dll": "new a"}
	after  = map[string]string{"Barq.exe": "new", "barq-host.exe": "new host", "extension/manifest.json": "new m", "README.txt": "new r", "yt-dlp.exe": "the user's", "mine.txt": "the user's", "yt-dlp/yt-dlp.exe": "new tool", "yt-dlp/_internal/a.dll": "new a"}
)

var errPower = errors.New("the power fails")

// The power may fail before any change on the disk. There must always be a
// Barq.exe that starts, and after its start one version is there as a whole.
func TestPowerFails(t *testing.T) {
	defer func() { step = func(string) error { return nil } }()
	for stop := 0; ; stop++ {
		app := t.TempDir()
		fill(t, app, before)
		if err := Unpack(pack(t, pkg), app); err != nil {
			t.Fatal(err)
		}
		n, at := 0, ""
		step = func(s string) error {
			if n == stop {
				at = s
				return errPower
			}
			n++
			return nil
		}
		err := exchange(app)
		if b, _ := os.ReadFile(filepath.Join(app, program)); string(b) != "old" && string(b) != "new" {
			t.Fatalf("stopped at %q: no program", at)
		}
		if err == nil {
			if stop < 9 {
				t.Fatalf("only %d steps", stop)
			}
			if err := Recover(app); err != nil || !same(read(t, app), after) {
				t.Fatalf("at the end: %v %v", err, read(t, app))
			}
			return
		}
		if !errors.Is(err, errPower) {
			t.Fatal(err)
		}
		if stop%2 == 1 { // and it fails again on the way back
			_ = os.Rename(filepath.Join(app, oldDir, "README.txt"), filepath.Join(app, "README.txt"))
		}
		if err := Recover(app); err != nil || !same(read(t, app), before) {
			t.Fatalf("stopped at %q: %v %v", at, err, read(t, app))
		}
	}
}

// A file that something holds open keeps the update from happening, not half
// of it.
func TestFileInUse(t *testing.T) {
	stubborn = 300 * time.Millisecond
	defer func() { stubborn = 15 * time.Second }()
	app := t.TempDir()
	fill(t, app, before)
	if err := Unpack(pack(t, pkg), app); err != nil {
		t.Fatal(err)
	}
	p, _ := windows.UTF16PtrFromString(filepath.Join(app, "extension", "manifest.json"))
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = exchange(app)
	_ = windows.CloseHandle(h)
	if err == nil {
		t.Fatal("exchanged a folder with an open file")
	}
	if err := Recover(app); err != nil || !same(read(t, app), before) {
		t.Fatalf("%v %v", err, read(t, app))
	}
}

// TestStepAside: the setup replaces a helper that a browser keeps running.
func TestStepAside(t *testing.T) {
	app := t.TempDir()
	p := filepath.Join(app, "barq-host.exe")
	if err := StepAside(app, "barq-host.exe"); err != nil {
		t.Fatal("nothing was there:", err)
	}
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StepAside(app, "barq-host.exe"); err != nil || !exists(p) || exists(filepath.Join(app, oldDir)) {
		t.Fatal("moved without need", err)
	}
	name, _ := windows.UTF16PtrFromString(p)
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0) // as a program that runs
	if err != nil {
		t.Fatal(err)
	}
	if err := StepAside(app, "barq-host.exe"); err != nil || exists(p) {
		t.Fatal("still in the way", err)
	}
	_ = windows.CloseHandle(h)
	if err := Recover(app); err != nil || exists(filepath.Join(app, oldDir)) {
		t.Fatal("not tidied up", err)
	}
}

func TestLock(t *testing.T) {
	app := t.TempDir()
	if Busy(app) {
		t.Fatal("busy without a lock")
	}
	h, err := lock(app)
	if err != nil {
		t.Fatal(err)
	}
	if !Busy(app) {
		t.Fatal("not busy")
	}
	if _, err := lock(app); err == nil {
		t.Fatal("locked twice")
	}
	_ = windows.CloseHandle(h)
	if Busy(app) || len(read(t, app)) != 0 {
		t.Fatal("something is left")
	}
}

func mustParse(t *testing.T, s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
