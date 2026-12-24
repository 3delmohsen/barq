package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Barq/0.5"

// NewClient builds the shared client. It speaks HTTP/1.1 only, on purpose:
// over HTTP/2 every range request would share one TCP connection, and the
// whole point of segments is to have several. It also understands ftp:// links.
func NewClient(proxy func(*http.Request) (*url.URL, error)) *http.Client {
	return NewClientWithLogins(proxy, nil)
}

// NewClientWithLogins is NewClient for sites that ask for a password.
func NewClientWithLogins(proxy func(*http.Request) (*url.URL, error), login LoginFunc) *http.Client {
	return NewClientWith(ClientOptions{Proxy: proxy, Login: login})
}

type ClientOptions struct {
	Proxy func(*http.Request) (*url.URL, error)
	Login LoginFunc
	HTTP3 func() bool    // asked before every request, nil = never
	Roots *x509.CertPool // for tests, nil = those of Windows
}

func NewClientWith(o ClientOptions) *http.Client {
	proxy := o.Proxy
	p := new(http.Protocols)
	p.SetHTTP1(true)
	d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err == nil {
			widen(c)
		}
		return c, err
	}
	tcp := &http.Transport{
		Proxy:                 proxy,
		DialContext:           dial,
		Protocols:             p,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConnsPerHost:   64,
		ReadBufferSize:        64 << 10,
		DisableCompression:    true,
	}
	if o.Roots != nil {
		tcp.TLSClientConfig = &tls.Config{RootCAs: o.Roots}
	}
	t := &transport{
		login: o.Login, known: map[string]*challenge{}, rejected: map[string]rejection{},
		ftp: &ftpTransport{dial: dial, proxy: proxy}, web: tcp, tcp: tcp, signed: map[string]*lanes{},
	}
	if o.HTTP3 != nil {
		t.web = &h3Transport{next: tcp, proxy: proxy, on: o.HTTP3, roots: o.Roots, hosts: map[string]*h3Host{}}
	}
	return &http.Client{Transport: t}
}

// widen gives connections inside this computer or the local network (often a
// proxy program) a large receive window. Windows starts them with a tiny one
// that fills up during every write to the disk, and the sender then pauses
// for milliseconds. Distant servers are left alone: a fixed size would switch
// off the automatic tuning that long routes need.
func widen(c net.Conn) {
	t, ok := c.(*net.TCPConn)
	if !ok {
		return
	}
	if a, ok := t.RemoteAddr().(*net.TCPAddr); ok && (a.IP.IsLoopback() || a.IP.IsPrivate()) {
		_ = t.SetReadBuffer(4 << 20)
	}
}

// Meta is what the server says about a file.
type Meta struct {
	Name         string
	Size         int64 // -1 when unknown
	Resumable    bool
	ETag         string
	LastModified string
	ContentType  string
	FinalURL     string
}

func validURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fatal(CodeBadLink, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp") || u.Host == "" {
		return nil, fatal(CodeBadLink, fmt.Errorf("unsupported link %q", u.Scheme))
	}
	return u, nil
}

// request sends a GET for [from, to). to < 0 means "until the end";
// from < 0 means no Range header at all.
func request(ctx context.Context, c *http.Client, raw, origin string, hdr http.Header, from, to int64, ifRange string) (*http.Response, error) {
	u, err := validURL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fatal(CodeBadLink, err)
	}
	for k, v := range hdr {
		req.Header[http.CanonicalHeaderKey(k)] = v
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", DefaultUserAgent)
	}
	if origin != "" && !sameSite(origin, u) {
		// The address came from a redirect: do not leak logins to it.
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Del("If-Range")
	req.Header.Del("Range")
	if from >= 0 {
		r := "bytes=" + strconv.FormatInt(from, 10) + "-"
		if to > 0 {
			r += strconv.FormatInt(to-1, 10)
		}
		req.Header.Set("Range", r)
		if ifRange != "" {
			req.Header.Set("If-Range", ifRange)
		}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		ra := parseRetryAfter(resp.Header.Get("Retry-After"))
		resp.Body.Close()
		return nil, &statusError{status: resp.StatusCode, code: refusal(resp.StatusCode, resp.Header), retryAfter: ra}
	}
	return resp, nil
}

// sameSite reports whether u may receive credentials meant for origin.
func sameSite(origin string, u *url.URL) bool {
	o, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if o.Scheme == "https" && u.Scheme != "https" {
		return false
	}
	a, b := strings.ToLower(o.Hostname()), strings.ToLower(u.Hostname())
	return a == b && o.Port() == u.Port() || strings.HasSuffix(b, "."+a)
}

type contentRange struct{ start, end, total int64 } // end exclusive, total -1 if unknown

func parseContentRange(v string) (contentRange, error) {
	bad := fmt.Errorf("bad Content-Range %q", v)
	rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(v)), "bytes")
	if !ok {
		return contentRange{}, bad
	}
	span, total, ok := strings.Cut(strings.TrimSpace(rest), "/")
	a, b, ok2 := strings.Cut(span, "-")
	if !ok || !ok2 {
		return contentRange{}, bad
	}
	s, e1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	e, e2 := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	r := contentRange{s, e + 1, -1}
	var e3 error
	if total = strings.TrimSpace(total); total != "*" {
		r.total, e3 = strconv.ParseInt(total, 10, 64)
	}
	if errors.Join(e1, e2, e3) != nil || s < 0 || e < s {
		return contentRange{}, bad
	}
	return r, nil
}

// strongETag returns the tag only if it may be used for byte-exact checks.
func strongETag(h http.Header) string {
	if t := h.Get("ETag"); strings.HasPrefix(t, `"`) {
		return t
	}
	return ""
}

func metaOf(resp *http.Response) (Meta, error) {
	m := Meta{
		Size:         -1,
		ETag:         strongETag(resp.Header),
		LastModified: resp.Header.Get("Last-Modified"),
		ContentType:  resp.Header.Get("Content-Type"),
		FinalURL:     resp.Request.URL.String(),
		Name:         NameFrom(resp.Header, resp.Request.URL),
	}
	if resp.StatusCode == http.StatusPartialContent {
		cr, err := parseContentRange(resp.Header.Get("Content-Range"))
		if err != nil || cr.start != 0 {
			return m, errors.Join(errValidator, err)
		}
		m.Size = cr.total
		m.Resumable = cr.total > 0
		return m, nil
	}
	m.Size = resp.ContentLength
	return m, nil
}

// openFirst sends the first request. Its body is real data, so nothing is
// wasted on a separate probe.
func openFirst(ctx context.Context, c *http.Client, raw string, hdr http.Header) (*http.Response, Meta, error) {
	resp, err := request(ctx, c, raw, "", hdr, 0, -1, "")
	var se *statusError
	if errors.As(err, &se) && se.status == http.StatusRequestedRangeNotSatisfiable {
		resp, err = request(ctx, c, raw, "", hdr, -1, -1, "") // empty files
	}
	if err != nil {
		return nil, Meta{}, err
	}
	m, err := metaOf(resp)
	if err != nil {
		resp.Body.Close()
		return nil, m, err
	}
	if !m.Resumable && m.Size > 1 && strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes") {
		// Some servers answer 200 to "bytes=0-" yet do support ranges.
		if r2, err := request(ctx, c, m.FinalURL, raw, hdr, 1, 2, ""); err == nil {
			if cr, e := parseContentRange(r2.Header.Get("Content-Range")); e == nil && r2.StatusCode == http.StatusPartialContent && cr.start == 1 && cr.total == m.Size {
				m.Resumable = true
			}
			r2.Body.Close()
		}
	}
	return resp, m, nil
}

// Probe asks about a link without downloading it.
func Probe(ctx context.Context, c *http.Client, raw string, hdr http.Header) (Meta, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, m, err := openFirst(ctx, c, raw, hdr)
	if err != nil {
		return m, classify(err)
	}
	cancel()
	resp.Body.Close()
	return m, nil
}

// classify turns a transport error into one the UI can explain.
func classify(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return err
	}
	var se *statusError
	if errors.As(err, &se) {
		return &Error{Code: se.code, Status: se.status}
	}
	if errors.Is(err, errValidator) {
		return fatal(CodeChanged, err)
	}
	return fatal(CodeNetwork, err)
}
