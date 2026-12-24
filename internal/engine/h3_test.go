package engine

import (
	"crypto/x509"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"barq/internal/testsrv"
)

func h3Client(s *testsrv.Server, on func() bool, proxy func(*http.Request) (*url.URL, error)) *http.Client {
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return NewClientWith(ClientOptions{Proxy: proxy, HTTP3: on, Roots: roots})
}

func h3Get(t *testing.T, c *http.Client, s *testsrv.Server, limits ...*Limiter) (string, time.Duration) {
	t.Helper()
	at := time.Now()
	p, err := New(Config{State: State{URLs: []string{s.URL + "/file.bin"}, Dir: t.TempDir(), Size: -1}, Client: c, Limits: limits}).Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return p, time.Since(at)
}

func TestHTTP3(t *testing.T) {
	t.Parallel()
	data := testsrv.Data(48<<20, 1)
	s := testsrv.New(testsrv.Options{Data: data, ETag: `"a"`, H3: true})
	defer s.Close()
	var on atomic.Bool
	c := h3Client(s, on.Load, nil)
	defer c.CloseIdleConnections()
	check := func(p string) {
		t.Helper()
		if b, err := os.ReadFile(p); err != nil || testsrv.Sum(b) != testsrv.Sum(data) {
			t.Fatal("wrong content", err)
		}
	}
	p, _ := h3Get(t, c, s)
	check(p)
	if s.H3Requests.Load() != 0 {
		t.Fatal("used although it is off")
	}
	on.Store(true)
	p, _ = h3Get(t, c, s) // the first answer brings the offer
	check(p)
	if s.H3Requests.Load() == 0 {
		t.Fatal("never used")
	}

	// It stops working in the middle of a download.
	time.AfterFunc(300*time.Millisecond, s.StopH3)
	at := time.Now()
	p, _ = h3Get(t, c, s, NewLimiter(40<<20))
	check(p)
	if d := time.Since(at); d > 60*time.Second {
		t.Errorf("took %v", d)
	}
	n := s.H3Requests.Load()
	p, d := h3Get(t, c, s) // and is not tried again for now
	check(p)
	if s.H3Requests.Load() != n || d > 5*time.Second {
		t.Error("tried again at once", d)
	}
}

func TestHTTP3NotAroundProxy(t *testing.T) {
	t.Parallel()
	s := testsrv.New(testsrv.Options{Data: testsrv.Data(1<<20, 1), H3: true})
	defer s.Close()
	var through atomic.Bool
	c := h3Client(s, func() bool { return true }, func(*http.Request) (*url.URL, error) {
		if through.Load() {
			return url.Parse("http://127.0.0.1:9")
		}
		return nil, nil
	})
	h3Get(t, c, s)
	h3Get(t, c, s)
	n := s.H3Requests.Load()
	if n == 0 {
		t.Fatal("never used")
	}
	through.Store(true)
	c.CloseIdleConnections()
	if res, err := c.Get(s.URL); err == nil {
		res.Body.Close()
		t.Error("went around the proxy")
	}
	if s.H3Requests.Load() != n {
		t.Error("HTTP/3 went around the proxy")
	}
}
