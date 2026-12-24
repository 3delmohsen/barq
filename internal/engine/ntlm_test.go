package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/testsrv"
)

const ntlmUser, ntlmPass = "مستخدم", "سر:Pässword 1"

func ntlmServer(t *testing.T, o testsrv.Options, secure bool) (*testsrv.NTLM, *testsrv.Server) {
	files := testsrv.New(o)
	s := testsrv.NewNTLM(ntlmUser, ntlmPass, files.Config.Handler, secure)
	t.Cleanup(func() { s.Close(); files.Close() })
	return s, files
}

func ntlmClient(s *testsrv.NTLM, user, pass string) *http.Client {
	o := ClientOptions{Login: func(u *url.URL) (string, string, bool) { return user, pass, SiteOf(u) == s.URL }}
	if c := s.Certificate(); c != nil {
		o.Roots = x509.NewCertPool()
		o.Roots.AddCert(c)
	}
	return NewClientWith(o)
}

// TestNTLMServerIsReal shows that the test server agrees with the client that
// Windows brings along, which knows nothing of this program.
func TestNTLMServerIsReal(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		word   string
		secure bool // and then with "Extended Protection"
		bare   bool // the certificate is not named, which must not be enough
	}{
		"NTLM": {word: "NTLM"}, "NTLM, https": {word: "NTLM", secure: true}, "NTLM, certificate not named": {word: "NTLM", secure: true, bare: true},
		"Negotiate": {word: "Negotiate"}, "Negotiate, https": {word: "Negotiate", secure: true}, "Negotiate, certificate not named": {word: "Negotiate", secure: true, bare: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := ntlmServer(t, testsrv.Options{Data: []byte("hello")}, c.secure)
			s.Negotiate.Store(c.word == "Negotiate")
			s.Bound.Store(c.secure)
			ask := func(pass string) string {
				script := `$ProgressPreference='SilentlyContinue'; Add-Type 'public class Any { public static void Trust() { System.Net.ServicePointManager.ServerCertificateValidationCallback = delegate { return true; }; } }'; [Any]::Trust()
					$c=New-Object Net.WebClient; $c.Proxy=$null; $k=New-Object Net.CredentialCache; $k.Add([uri]$env:T_URL,$env:T_WORD,(New-Object Net.NetworkCredential($env:T_USER,$env:T_PASS,'CORP'))); $c.Credentials=$k; try { $c.DownloadString($env:T_URL) } catch { "$($_.Exception.InnerException.Response.StatusCode)" }`
				cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
				cmd.Env = append(cmd.Environ(), "T_USER="+ntlmUser, "T_PASS="+pass, "T_URL="+s.URL+"/a.txt", "T_WORD="+c.word)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(out))
			}
			if c.bare {
				l := newLanes(&http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, c.word, nil, func() (*sspi, error) { return typedLogin(c.word, "127.0.0.1", ntlmUser, ntlmPass) })
				defer l.close()
				l.unbound = true
				req, _ := http.NewRequest(http.MethodGet, s.URL+"/a.txt", nil)
				if resp, err := l.roundTrip(req, func() bool { return false }, func(*http.Response) {}); err != nil || resp.StatusCode != http.StatusUnauthorized || s.Good.Load() != 0 || s.Bad.Load() == 0 {
					t.Errorf("%v %v, %d signed in, %d refused", resp, err, s.Good.Load(), s.Bad.Load())
				}
				return
			}
			if got := ask(ntlmPass); got != "hello" || s.Good.Load() != 1 {
				t.Errorf("right password: %q, %d signed in", got, s.Good.Load())
			}
			if got := ask("wrong"); got != "Unauthorized" || s.Good.Load() != 1 || s.Bad.Load() == 0 {
				t.Errorf("wrong password: %q, %d signed in, %d refused", got, s.Good.Load(), s.Bad.Load())
			}
			if l := s.Tried(); len(l) == 0 || l[0] != `CORP\`+ntlmUser {
				t.Errorf("names %q", l)
			}
		})
	}
}

func TestNTLM(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		secure, every  bool
		negotiate, epa bool
		drop           int64
		user           string
		odd            testsrv.Options
	}{
		"Negotiate":                           {user: `CORP\` + ntlmUser, negotiate: true},
		"Negotiate for every request":         {user: ntlmUser, negotiate: true, every: true},
		"Negotiate, extended protection":      {user: ntlmUser, negotiate: true, secure: true, epa: true},
		"Negotiate ends the first connection": {user: ntlmUser, negotiate: true, drop: 1},
		"Negotiate cuts connections":          {user: ntlmUser, negotiate: true, odd: testsrv.Options{DropAfter: 700 << 10, DropTimes: 6}},
		"https, extended protection":          {user: ntlmUser, secure: true, epa: true},
		"http":                                {user: `CORP\` + ntlmUser},
		"https":                               {user: ntlmUser, secure: true},
		"signs in for every request":          {user: ntlmUser, every: true},
		"ends the first connection":           {user: ntlmUser, drop: 1},
		"cuts connections":                    {user: ntlmUser, odd: testsrv.Options{DropAfter: 700 << 10, DropTimes: 6}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := testsrv.Data(16*mb, 31)
			o := c.odd
			o.Data, o.ConnRate, o.ETag = d, 2*mb, `"v"`
			s, _ := ntlmServer(t, o, c.secure)
			s.Every.Store(c.every)
			s.Drop.Store(c.drop)
			s.Negotiate.Store(c.negotiate)
			s.Bound.Store(c.epa)
			client := ntlmClient(s, c.user, ntlmPass)
			defer client.CloseIdleConnections()
			cfg := config(t.TempDir(), s.URL+"/f.bin")
			cfg.Client, cfg.MaxConns = client, 8
			at := time.Now()
			p, err := run(t, cfg)
			check(t, p, err, d)
			t.Logf("%v, %d connections, signed in %d times, %d requests", time.Since(at).Round(time.Millisecond), s.Conns(), s.Good.Load(), s.Requests.Load())
			if s.Bad.Load() != 0 {
				t.Errorf("%d refused: %q", s.Bad.Load(), s.Tried())
			}
			if s.Conns() < 6 {
				t.Errorf("only %d connections", s.Conns())
			}
			if !c.every && c.odd.DropTimes == 0 && s.Good.Load() > int64(s.Conns())+2 {
				t.Errorf("%d connections signed in %d times", s.Conns(), s.Good.Load())
			}
			want, _, _ := strings.Cut(c.user, `\`)
			if got := s.Tried()[0]; c.user != ntlmUser && got != want+`\`+ntlmUser {
				t.Errorf("signed in as %q", got)
			}
		})
	}
}

// A wrong password must not be tried again and again: that locks accounts.
func TestNTLMWrongPassword(t *testing.T) {
	t.Parallel()
	for _, word := range []string{"NTLM", "Negotiate"} {
		for _, secure := range []bool{false, true} {
			t.Run(fmt.Sprint(word, " ", secure), func(t *testing.T) { t.Parallel(); wrongPassword(t, word, secure) })
		}
	}
}

func wrongPassword(t *testing.T, word string, secure bool) {
	s, _ := ntlmServer(t, testsrv.Options{Data: testsrv.Data(mb, 1)}, secure)
	s.Negotiate.Store(word == "Negotiate")
	client := ntlmClient(s, ntlmUser, "wrong")
	var all sync.WaitGroup
	for range 16 {
		all.Go(func() {
			if _, err := Probe(context.Background(), client, s.URL+"/f.bin", nil); CodeOf(err) != CodeLogin {
				t.Errorf("%v", err)
			}
		})
	}
	all.Wait()
	if n := s.Bad.Load(); n != 1 {
		t.Errorf("a wrong password was sent %d times", n)
	}
	// The refusal is known before the next one may try, however long that takes.
	var known atomic.Bool
	before := s.Bad.Load()
	l := newLanes(&http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, word, nil, func() (*sspi, error) { return typedLogin(word, "127.0.0.1", ntlmUser, "wrong") })
	defer l.close()
	for range 8 {
		all.Go(func() {
			req, _ := http.NewRequest(http.MethodGet, s.URL+"/f.bin", nil)
			resp, err := l.roundTrip(req, known.Load, func(*http.Response) { time.Sleep(100 * time.Millisecond); known.Store(true) })
			if err != nil || resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%v %v", resp, err)
				return
			}
			resp.Body.Close()
		})
	}
	all.Wait()
	if n := s.Bad.Load() - before; n != 1 {
		t.Errorf("a wrong password was sent %d times at once", n)
	}
	// Then the right one is typed.
	if _, err := Probe(context.Background(), ntlmClient(s, ntlmUser, ntlmPass), s.URL+"/f.bin", nil); err != nil {
		t.Error(err)
	}
}

// Nothing goes to a server that the user has not signed in to, and never the
// login of Windows itself.
func TestNTLMOnlyWhenTyped(t *testing.T) {
	t.Parallel()
	for _, negotiate := range []bool{false, true} {
		s, _ := ntlmServer(t, testsrv.Options{Data: []byte("x")}, false)
		s.Negotiate.Store(negotiate)
		for name, c := range map[string]*http.Client{
			"no logins":            NewClient(nil),
			"a login for another":  NewClientWithLogins(nil, func(u *url.URL) (string, string, bool) { return "a", "b", SiteOf(u) == "http://other.test" }),
			"an empty name for it": ntlmClient(s, "", ""),
		} {
			if _, err := Probe(context.Background(), c, s.URL+"/f.bin", nil); err == nil {
				t.Error(name, "was let in")
			}
		}
		if l := s.Tried(); len(l) != 0 {
			t.Errorf("somebody signed in: %q", l)
		}
	}
}

// Kerberos needs a domain, which no test here has. This stands in for the way
// it goes: the first message is enough, or the domain itself has said no.
func TestNegotiateInOneStep(t *testing.T) {
	t.Parallel()
	var asked, greeted atomic.Int64
	good := true
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if strings.HasPrefix(r.Header.Get("Authorization"), "Negotiate ") {
			greeted.Add(1)
			if good {
				w.Header().Set("WWW-Authenticate", "Negotiate oRQwEqADCgEAoQsGCSqGSIb3EgECAg==")
				_, _ = w.Write([]byte("in"))
				return
			}
		}
		w.Header().Set("WWW-Authenticate", "Negotiate")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer s.Close()
	l := newLanes(&http.Transport{}, "Negotiate", nil, func() (*sspi, error) { return typedLogin("Negotiate", "127.0.0.1", ntlmUser, ntlmPass) })
	defer l.close()
	refused := 0
	get := func() int {
		req, _ := http.NewRequest(http.MethodGet, s.URL, nil)
		resp, err := l.roundTrip(req, func() bool { return false }, func(*http.Response) { refused++ })
		if err != nil {
			t.Fatal(err)
		}
		finish(resp)
		return resp.StatusCode
	}
	if c := get(); c != 200 || greeted.Load() != 1 || asked.Load() != 1 || !l.isGood() {
		t.Errorf("status %d, %d logins in %d requests", c, greeted.Load(), asked.Load())
	}
	// This server asks every time: the next request takes two turns, not more.
	if c := get(); c != 200 || greeted.Load() != 2 || asked.Load() != 3 {
		t.Errorf("status %d, %d logins in %d requests", c, greeted.Load(), asked.Load())
	}
	good = false
	if c := get(); c != 401 || greeted.Load() != 3 || refused != 1 || l.isGood() {
		t.Errorf("status %d, %d logins, refused %d times", c, greeted.Load(), refused)
	}
	l.start = func() (*sspi, error) { return &sspi{denied: true}, nil }
	if c := get(); c != 401 || greeted.Load() != 3 || refused != 2 {
		t.Errorf("the domain says no: status %d, %d logins, refused %d times", c, greeted.Load(), refused)
	}
}

// TestNTLMWindowsServer uses the web server that is part of Windows. It knows
// only real accounts, so this test, unlike the program, signs in with the one
// that runs it. Nothing leaves this computer.
func TestNTLMWindowsServer(t *testing.T) {
	t.Parallel()
	type one struct {
		word string
		keep bool // whether a connection stays signed in
	}
	for _, x := range []one{{"NTLM", true}, {"NTLM", false}, {"Negotiate", true}, {"Negotiate", false}} {
		t.Run(fmt.Sprint(x.word, " ", x.keep), func(t *testing.T) {
			t.Parallel()
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			link := fmt.Sprintf("http://localhost:%d/", l.Addr().(*net.TCPAddr).Port)
			l.Close()
			const requests = 12
			script := fmt.Sprintf(`$l=New-Object Net.HttpListener; $l.AuthenticationSchemes='%s'; $l.UnsafeConnectionNtlmAuthentication=$%v; $l.Prefixes.Add('%s'); $l.Start(); 'ready'
				for ($i=0; $i -lt %d; $i++) { $c=$l.GetContext(); $b=[Text.Encoding]::UTF8.GetBytes("$($c.User.Identity.AuthenticationType) $($c.User.Identity.IsAuthenticated) $($c.Request.RawUrl)"); $c.Response.ContentLength64=$b.Length; $c.Response.OutputStream.Write($b,0,$b.Length); $c.Response.Close() }; $l.Stop()`, x.word, x.keep, link, requests)
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); _ = cmd.Wait() }()
			if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
				t.Fatalf("the server did not start: %q %v", line, err)
			}
			s := newLanes(&http.Transport{}, x.word, nil, func() (*sspi, error) { return acquire(x.word, "localhost", nil) })
			defer s.close()
			get := func(n int) error {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s%d", link, n), nil)
				refused := false
				resp, err := s.roundTrip(req, func() bool { return false }, func(*http.Response) { refused = true })
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				b, err := io.ReadAll(resp.Body)
				if want := fmt.Sprintf("NTLM True /%d", n); refused || err != nil || string(b) != want {
					return fmt.Errorf("status %d %q %v", resp.StatusCode, b, err)
				}
				return nil
			}
			for n := range 4 { // over one connection
				if err := get(n); err != nil {
					t.Fatal(err)
				}
			}
			if n := len(s.idle); n != 1 {
				t.Errorf("%d connections for requests one after another", n)
			}
			var all sync.WaitGroup
			for n := range requests - 4 { // and at the same time
				all.Go(func() {
					if err := get(n + 4); err != nil {
						t.Error(err)
					}
				})
			}
			all.Wait()
		})
	}
}
