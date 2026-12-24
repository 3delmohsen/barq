package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// h3Transport puts HTTP/3 in front of the ordinary transport. It is used only
// for servers that have offered it in an earlier answer, and never when a
// proxy is in the way. Whenever it fails, the server is left to the ordinary
// transport for a while.
//
// Every request gets its own QUIC connection, for the same reason that keeps
// us away from HTTP/2: segments are only worth having if each of them has its
// own share of the line.
type h3Transport struct {
	next  *http.Transport
	proxy func(*http.Request) (*url.URL, error)
	on    func() bool
	roots *x509.CertPool

	mu    sync.Mutex
	hosts map[string]*h3Host // by the "host:port" of the link
}

type h3Host struct {
	addr   string    // where it listens, "" = not offered
	until  time.Time // when the offer ends
	broken time.Time // not before this time
	idle   []*http3.Transport
}

const (
	h3Dial   = 4 * time.Second // some networks swallow UDP silently
	h3Answer = 30 * time.Second
	h3Pause  = 10 * time.Minute
	h3Idle   = 32
)

func (t *h3Transport) CloseIdleConnections() {
	t.next.CloseIdleConnections()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, h := range t.hosts {
		for _, c := range h.idle {
			go c.Close()
		}
		h.idle = nil
	}
}

func hostPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return net.JoinHostPort(u.Hostname(), p)
	}
	return net.JoinHostPort(u.Hostname(), "443")
}

func (t *h3Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.Method != http.MethodGet || !t.on() {
		return t.next.RoundTrip(req)
	}
	if t.proxy != nil {
		if p, err := t.proxy(req); p != nil || err != nil {
			return t.next.RoundTrip(req)
		}
	}
	key := hostPort(req.URL)
	if c, addr := t.take(key); c != nil {
		res, err := t.ask(req, key, addr, c)
		if err == nil {
			t.learn(req.URL, key, res.Header)
			return res, nil
		}
		go c.Close()
		if req.Context().Err() != nil {
			return nil, err
		}
		t.fail(key)
	}
	res, err := t.next.RoundTrip(req)
	if err == nil {
		t.learn(req.URL, key, res.Header)
	}
	return res, err
}

// learn remembers whether a server offers HTTP/3 (RFC 7838).
func (t *h3Transport) learn(u *url.URL, key string, h http.Header) {
	alt := strings.Join(h.Values("Alt-Svc"), ",")
	if alt == "" {
		return
	}
	port := ""
	for _, e := range strings.Split(alt, ",") {
		e, _, _ = strings.Cut(strings.TrimSpace(e), ";")
		if v, ok := strings.CutPrefix(e, "h3="); ok {
			host, p, err := net.SplitHostPort(strings.Trim(v, `"`))
			if err == nil && (host == "" || strings.EqualFold(host, u.Hostname())) {
				port = p
				break
			}
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	o := t.hosts[key]
	if o == nil {
		if port == "" {
			return
		}
		if len(t.hosts) > 500 {
			clear(t.hosts)
		}
		o = &h3Host{}
		t.hosts[key] = o
	}
	o.addr, o.until = "", time.Now().Add(24*time.Hour)
	if port != "" {
		o.addr = net.JoinHostPort(u.Hostname(), port)
	}
}

func (t *h3Transport) take(key string) (*http3.Transport, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, now := t.hosts[key], time.Now()
	if o == nil || o.addr == "" || now.After(o.until) || now.Before(o.broken) {
		return nil, ""
	}
	if n := len(o.idle); n > 0 {
		c := o.idle[n-1]
		o.idle = o.idle[:n-1]
		return c, o.addr
	}
	return &http3.Transport{
		TLSClientConfig: &tls.Config{RootCAs: t.roots}, DisableCompression: true,
		QUICConfig: &quic.Config{
			HandshakeIdleTimeout: h3Dial, MaxIdleTimeout: 45 * time.Second, KeepAlivePeriod: 15 * time.Second,
			InitialStreamReceiveWindow: 2 << 20, MaxStreamReceiveWindow: 16 << 20,
			InitialConnectionReceiveWindow: 3 << 20, MaxConnectionReceiveWindow: 24 << 20,
		},
	}, o.addr
}

func (t *h3Transport) give(key string, c *http3.Transport) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if o := t.hosts[key]; o != nil && len(o.idle) < h3Idle {
		o.idle = append(o.idle, c)
		return
	}
	go c.Close()
}

func (t *h3Transport) fail(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if o := t.hosts[key]; o != nil {
		o.broken = time.Now().Add(h3Pause)
		for _, c := range o.idle {
			go c.Close()
		}
		o.idle = nil
	}
}

var errNoAnswer = errors.New("no answer over HTTP/3")

func (t *h3Transport) ask(req *http.Request, key, addr string, c *http3.Transport) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(h3Answer, func() { cancel(errNoAnswer) })
	r := req.Clone(ctx)
	if addr != hostPort(req.URL) {
		// Another port, but still the same server to the certificate and to
		// the request itself.
		r.Host = req.Host
		if r.Host == "" {
			r.Host = req.URL.Host
		}
		r.URL.Host = addr
	}
	res, err := c.RoundTrip(r)
	if !timer.Stop() && err == nil {
		res.Body.Close()
		err = errNoAnswer
	}
	if err != nil {
		cancel(nil)
		return nil, err
	}
	res.Request = req
	res.Body = &h3Body{ReadCloser: res.Body, done: func(bad bool) {
		cancel(nil)
		if bad {
			t.fail(key)
			go c.Close()
			return
		}
		t.give(key, c)
	}, ctx: req.Context()}
	return res, nil
}

// h3Body returns its connection when it is closed.
type h3Body struct {
	io.ReadCloser
	ctx  context.Context
	once sync.Once
	bad  bool
	done func(bad bool)
}

func (b *h3Body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.ctx.Err() == nil {
		b.bad = true
	}
	return n, err
}

func (b *h3Body) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.done(b.bad) })
	return err
}
