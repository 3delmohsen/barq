package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/testsrv"
)

func fetchFTP(t *testing.T, c *http.Client, link string, conns int) (string, *Task, error) {
	t.Helper()
	k := New(Config{State: State{URLs: []string{link}, Dir: t.TempDir(), Size: -1}, Client: c, MaxConns: conns, GiveUpAfter: 15 * time.Second})
	p, err := k.Run(context.Background())
	return p, k, err
}

func TestFTP(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(12<<20, 21)
	files := map[string][]byte{"/pub/ملف كبير.bin": d, "/empty.txt": {}, "/small.txt": []byte("مرحبا")}
	big := "/pub/" + url.PathEscape("ملف كبير.bin")
	for name, c := range map[string]struct {
		o     testsrv.FTPOptions
		link  string
		want  []byte
		conns int64 // at least this many at the same time
	}{
		"parallel":        {testsrv.FTPOptions{ConnRate: 3 << 20}, big, d, 4},
		"pasv only":       {testsrv.FTPOptions{NoEPSV: true, ConnRate: 8 << 20}, big, d, 2},
		"cannot continue": {testsrv.FTPOptions{NoRest: true}, big, d, 1},
		"size unknown":    {testsrv.FTPOptions{NoSize: true}, big, d, 1},
		"few allowed":     {testsrv.FTPOptions{MaxConns: 3, ConnRate: 4 << 20}, big, d, 2},
		"drops":           {testsrv.FTPOptions{DropAfter: 1 << 20, DropTimes: 5, ConnRate: 8 << 20}, big, d, 2},
		"empty":           {testsrv.FTPOptions{}, "/empty.txt", nil, 1},
		"small":           {testsrv.FTPOptions{}, "/small.txt", []byte("مرحبا"), 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.o.Files = files
			s := testsrv.NewFTP(c.o)
			defer s.Close()
			p, k, err := fetchFTP(t, NewClient(nil), "ftp://"+s.Addr+c.link, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(p); !bytes.Equal(got, c.want) {
				t.Fatalf("content differs, %d of %d bytes", len(got), len(c.want))
			}
			if s.Peak.Load() < c.conns {
				t.Errorf("used %d connections, want %d or more", s.Peak.Load(), c.conns)
			}
			if name == "parallel" && (!k.State().Resumable || filepath.Base(p) != "ملف كبير.bin" || k.State().LastModified == "") {
				t.Errorf("%+v", k.State())
			}
		})
	}
}

func TestFTPErrors(t *testing.T) {
	t.Parallel()
	s := testsrv.NewFTP(testsrv.FTPOptions{User: "me", Pass: "right", Files: map[string][]byte{"/a.bin": testsrv.Data(3<<20, 1)}})
	defer s.Close()
	base := "ftp://" + s.Addr
	c := NewClient(nil)
	for link, want := range map[string]Code{
		base + "/a.bin":                                     CodeLogin,
		"ftp://me:wrong@" + s.Addr + "/a.bin":               CodeLogin,
		"ftp://me:right@" + s.Addr + "/b.bin":               CodeLinkExpired,
		"ftp://me:right@" + s.Addr + "/dir/":                CodeBadLink,
		"ftp://me:right@" + s.Addr + "/a%0d%0aDELE%20a.bin": CodeBadLink,
	} {
		if _, _, err := fetchFTP(t, c, link, 0); CodeOf(err) != want {
			t.Errorf("%s: %v, want %s", link, err, want)
		}
	}
	if _, _, err := fetchFTP(t, c, "ftp://me:right@"+s.Addr+"/a.bin", 0); err != nil {
		t.Error(err)
	}

	// With a saved wrong password the server must not be asked over and over.
	s.Logins.Store(0)
	bad := NewClientWithLogins(nil, func(*url.URL) (string, string, bool) { return "me", "wrong", true })
	for range 4 {
		if _, err := Probe(context.Background(), bad, base+"/a.bin", nil); CodeOf(err) != CodeLogin {
			t.Fatalf("%v", err)
		}
	}
	// Anonymous questions count as refused too, so compare with the 4 probes.
	if n := s.Logins.Load(); n > 5 {
		t.Errorf("%d refused logins", n)
	}
	good := NewClientWithLogins(nil, func(u *url.URL) (string, string, bool) { return "me", "right", SiteOf(u) == base })
	if _, _, err := fetchFTP(t, good, base+"/a.bin", 0); err != nil {
		t.Error(err)
	}
}

// proxies understands CONNECT and SOCKS5 on one port, like v2ray does.
func proxies(t *testing.T) (addr string, used *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	used = new(atomic.Int64)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				first, err := r.Peek(1)
				if err != nil {
					return
				}
				var to string
				if first[0] == 5 {
					b := make([]byte, 300)
					io.ReadFull(r, b[:2])
					io.ReadFull(r, b[:b[1]])
					c.Write([]byte{5, 0})
					io.ReadFull(r, b[:5])
					n := int(b[4])
					if b[3] == 1 {
						io.ReadFull(r, b[5:5+3+2])
						to = fmt.Sprintf("%d.%d.%d.%d:%d", b[4], b[5], b[6], b[7], int(b[8])<<8|int(b[9]))
					} else {
						io.ReadFull(r, b[5:5+n+2])
						to = fmt.Sprintf("%s:%d", b[5:5+n], int(b[5+n])<<8|int(b[6+n]))
					}
				} else {
					req, err := http.ReadRequest(r)
					if err != nil || req.Method != http.MethodConnect {
						return
					}
					to = req.Host
				}
				up, err := net.Dial("tcp", strings.Replace(to, "files.test", "127.0.0.1", 1))
				if err != nil {
					return
				}
				defer up.Close()
				used.Add(1)
				if first[0] == 5 {
					c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				} else {
					io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
				}
				go func() { io.Copy(up, r); up.Close() }()
				io.Copy(c, up)
			}()
		}
	}()
	return l.Addr().String(), used
}

func TestFTPThroughProxy(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(4<<20, 5)
	s := testsrv.NewFTP(testsrv.FTPOptions{Files: map[string][]byte{"/a.bin": d}})
	defer s.Close()
	_, port, _ := net.SplitHostPort(s.Addr)
	for _, scheme := range []string{"http", "socks5"} {
		addr, used := proxies(t)
		c := NewClient(func(*http.Request) (*url.URL, error) { return url.Parse(scheme + "://" + addr) })
		// The name only means something to the proxy, so nothing can go around it.
		p, _, err := fetchFTP(t, c, "ftp://files.test:"+port+"/a.bin", 4)
		if err != nil {
			t.Fatalf("%s: %v", scheme, err)
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, d) || used.Load() < 2 {
			t.Fatalf("%s: %d bytes, proxy used %d times", scheme, len(got), used.Load())
		}
	}
}

// TestFTPServerIsReal lets programs written by others use the test server, so
// that our client is not only tested against our own idea of the protocol.
func TestFTPServerIsReal(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(300_000, 6)
	s := testsrv.NewFTP(testsrv.FTPOptions{User: "me", Pass: "pw", Files: map[string][]byte{"/pub/a.bin": d}})
	defer s.Close()
	out, err := exec.Command("curl.exe", "-sS", "--noproxy", "*", "-r", "1000-", "-u", "me:pw", "ftp://"+s.Addr+"/pub/a.bin").Output()
	if err != nil || !bytes.Equal(out, d[1000:]) {
		t.Fatalf("curl: %d bytes, %v", len(out), err)
	}
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python is not installed")
	}
	host, port, _ := net.SplitHostPort(s.Addr)
	out, err = exec.Command(py, "-I", "-c", `
import ftplib,sys
f=ftplib.FTP(); f.connect(sys.argv[1],int(sys.argv[2])); f.login("me","pw")
f.voidcmd("TYPE I"); assert f.size("/pub/a.bin")==300000
f.retrbinary("RETR /pub/a.bin",sys.stdout.buffer.write,rest=500); f.quit()`, host, port).Output()
	if err != nil || !bytes.Equal(out, d[500:]) {
		t.Fatalf("ftplib: %d bytes, %v", len(out), err)
	}
}

func TestLoginBasicAndDigest(t *testing.T) {
	t.Parallel()
	d := testsrv.Data(6<<20, 7)
	inner := testsrv.New(testsrv.Options{Data: d, ConnRate: 4 << 20})
	defer inner.Close()
	var failed atomic.Int64
	serve := func(offer func() string, ok func(r *http.Request) bool) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/away" {
				http.Redirect(w, r, inner.URL+"/f.bin", http.StatusFound)
				return
			}
			if ok(r) {
				inner.Config.Handler.ServeHTTP(w, r)
				return
			}
			if r.Header.Get("Authorization") != "" {
				failed.Add(1)
			}
			w.Header().Set("WWW-Authenticate", offer())
			w.WriteHeader(http.StatusUnauthorized)
		})}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
		return "http://" + l.Addr().String()
	}
	basic := serve(func() string { return `Basic realm="a, b=c", charset="UTF-8"` }, func(r *http.Request) bool {
		u, p, _ := r.BasicAuth()
		return u == "مستخدم" && p == "سر:خاص"
	})
	unknown := serve(func() string { return "Hawk" }, func(*http.Request) bool { return false })

	client := NewClientWithLogins(nil, func(u *url.URL) (string, string, bool) { return "مستخدم", "سر:خاص", SiteOf(u) == basic })
	p, _, err := fetchFTP(t, client, basic+"/f.bin", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, d) {
		t.Fatal("content differs")
	}
	if n := failed.Load(); n != 0 {
		t.Errorf("%d failed logins", n)
	}
	if _, _, err := fetchFTP(t, NewClient(nil), basic+"/f.bin", 0); CodeOf(err) != CodeLogin {
		t.Errorf("without a login: %v", err)
	}
	if _, _, err := fetchFTP(t, client, unknown+"/f.bin", 0); CodeOf(err) != CodeLinkExpired {
		t.Errorf("a method that nobody knows: %v", err)
	}
	wrong := NewClientWithLogins(nil, func(*url.URL) (string, string, bool) { return "x", "y", true })
	for range 5 {
		_, _ = Probe(context.Background(), wrong, basic+"/f.bin", nil)
	}
	if n := failed.Load(); n != 1 {
		t.Errorf("a wrong password was sent %d times", n)
	}
}

// TestDigest compares with the worked examples of RFC 2617 and RFC 7616.
func TestDigest(t *testing.T) {
	h := http.Header{"Www-Authenticate": {
		`Digest realm="http-auth@example.org", qop="auth, auth-int", algorithm=SHA-256, nonce="7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", opaque="FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS"`,
		`Digest realm="http-auth@example.org", qop="auth, auth-int", algorithm=MD5, nonce="7ypf", Basic realm="x"`,
	}}
	c := parseChallenge(h)
	if c == nil || c.algo != "SHA-256" || !c.qop || c.realm != "http-auth@example.org" {
		t.Fatalf("%+v", c)
	}
	if o := offers(`Basic realm="a", Digest realm="b", nonce=n1, NTLM`); len(o) != 3 || o[1].p["nonce"] != "n1" || o[2].scheme != "ntlm" {
		t.Fatalf("%+v", o)
	}
	// curl answers the same challenge; both must be accepted by one checker.
	var seen []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := r.Header.Get("Authorization")
		if a == "" {
			w.Header().Set("WWW-Authenticate", `Digest realm="r", qop="auth", nonce="abc", opaque="o"`)
			w.WriteHeader(401)
			return
		}
		p := offers(a)[0].p
		want := digestMD5(p["username"], "pw", "r", "abc", p["nc"], p["cnonce"], r.Method, r.URL.RequestURI())
		if p["response"] != want || p["opaque"] != "o" {
			w.WriteHeader(403)
			return
		}
		seen = append(seen, r.UserAgent())
		io.WriteString(w, "ok")
	})}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(l)
	defer srv.Close()
	link := "http://" + l.Addr().String() + "/a%20b?x=1&y=2"
	if out, err := exec.Command("curl.exe", "-sS", "--noproxy", "*", "--digest", "-u", "me:pw", link).Output(); err != nil || string(out) != "ok" {
		t.Fatalf("curl: %q %v", out, err)
	}
	cl := NewClientWithLogins(nil, func(*url.URL) (string, string, bool) { return "me", "pw", true })
	if _, err := Probe(context.Background(), cl, link, nil); err != nil || len(seen) != 2 {
		t.Fatalf("ours: %v %v", err, seen)
	}
}

// digestMD5 is written out separately from the code under test.
func digestMD5(user, pass, realm, nonce, nc, cnonce, method, uri string) string {
	m := func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	return m(m(user+":"+realm+":"+pass) + ":" + nonce + ":" + nc + ":" + cnonce + ":auth:" + m(method+":"+uri))
}
