package engine

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// LoginFunc returns the saved name and password for an address, if any.
type LoginFunc func(u *url.URL) (user, pass string, ok bool)

// SiteOf is the scope of a login: the same scheme, host and port.
func SiteOf(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" && port != map[string]string{"http": "80", "https": "443", "ftp": "21"}[u.Scheme] {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// transport sends http(s) and ftp requests and signs in where a login is
// known. A login is only ever sent to the site it was saved for, so redirects
// to other servers never see it.
type transport struct {
	web, ftp http.RoundTripper
	tcp      *http.Transport // what web uses in the end
	login    LoginFunc

	mu       sync.Mutex
	known    map[string]*challenge
	rejected map[string]rejection
	signed   map[string]*lanes
}

type rejection struct {
	login string
	until time.Time
}

func (t *transport) CloseIdleConnections() {
	if c, ok := t.web.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, s := range t.signed {
		s.close()
		delete(t.signed, k)
	}
}

// isRejected: the server just refused this login. Trying it again with every
// connection could lock the account.
func (t *transport) isRejected(site, login string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	no := t.rejected[site]
	return no.login == login && time.Now().Before(no.until)
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	next := t.web
	if req.URL.Scheme == "ftp" {
		next = t.ftp
	}
	var user, pass string
	ok := false
	if t.login != nil {
		user, pass, ok = t.login(req.URL)
	}
	if !ok {
		return next.RoundTrip(req)
	}
	site, login := SiteOf(req.URL), user+"\x00"+pass
	t.mu.Lock()
	c := t.known[site]
	t.mu.Unlock()
	if t.isRejected(site, login) {
		return next.RoundTrip(req)
	}
	if c != nil && c.overLane() {
		return t.overLane(req, c, site, user, pass)
	}
	if c == nil && req.URL.Scheme == "ftp" {
		c = &challenge{scheme: "basic"}
	}
	signed := false
	try := req
	if c != nil && req.Header.Get("Authorization") == "" {
		try, signed = c.sign(req, user, pass), true
	}
	resp, err := next.RoundTrip(try)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	fresh := parseChallenge(resp.Header)
	if fresh == nil {
		return resp, nil
	}
	if !signed || (fresh.scheme == "digest" && c.nonce != fresh.nonce) {
		finish(resp)
		fresh.bind = binding(resp.TLS)
		t.mu.Lock()
		t.known[site] = fresh
		t.mu.Unlock()
		if fresh.overLane() {
			return t.overLane(req, fresh, site, user, pass)
		}
		if resp, err = next.RoundTrip(fresh.sign(req, user, pass)); err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
	}
	t.mu.Lock()
	t.rejected[site] = rejection{login, time.Now().Add(time.Minute)}
	t.mu.Unlock()
	return resp, nil
}

// challenge is how a server wants to be greeted.
type challenge struct {
	scheme string // basic, digest, ntlm, negotiate
	realm  string
	nonce  string
	opaque string
	algo   string // as the server wrote it
	qop    bool
	bind   []byte // see binding

	mu    sync.Mutex
	count int
}

// overLane reports a method that signs in connections and not requests.
func (c *challenge) overLane() bool { return c.scheme == "ntlm" || c.scheme == "negotiate" }

// parseChallenge picks the best method the server offers and we know.
func parseChallenge(h http.Header) *challenge {
	var best *challenge
	rank := 0
	for _, v := range h.Values("WWW-Authenticate") {
		for _, o := range offers(v) {
			c, r := &challenge{scheme: o.scheme, realm: o.p["realm"], nonce: o.p["nonce"], opaque: o.p["opaque"], algo: o.p["algorithm"]}, 0
			switch o.scheme {
			case "negotiate":
				r = 1 // Windows may ask the domain first, which can take long
			case "ntlm":
				r = 2 // the others do not depend on the connection
			case "basic":
				r = 3
			case "digest":
				q, has := o.p["qop"]
				for _, x := range strings.Split(q, ",") {
					c.qop = c.qop || strings.EqualFold(strings.TrimSpace(x), "auth")
				}
				if has && !c.qop {
					continue // only auth-int
				}
				switch strings.TrimSuffix(strings.ToUpper(c.algo), "-SESS") {
				case "", "MD5":
					r = 4
				case "SHA-256":
					r = 5
				}
			}
			if r > rank {
				best, rank = c, r
			}
		}
	}
	return best
}

type offer struct {
	scheme string
	p      map[string]string
}

// offers splits a WWW-Authenticate value. Several methods may share one line,
// and commas also separate the parameters of a single method.
func offers(v string) []offer {
	var out []offer
	for {
		v = strings.TrimLeft(v, " \t,")
		if v == "" {
			return out
		}
		n := strings.IndexAny(v, " \t,=")
		if n < 0 {
			n = len(v)
		}
		word, rest := v[:n], strings.TrimLeft(v[n:], " \t")
		if !strings.HasPrefix(rest, "=") || len(out) == 0 {
			if n == 0 {
				return out
			}
			out = append(out, offer{strings.ToLower(word), map[string]string{}})
			v = v[n:]
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t")
		var val strings.Builder
		if strings.HasPrefix(rest, `"`) {
			i := 1
			for ; i < len(rest) && rest[i] != '"'; i++ {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
				}
				val.WriteByte(rest[i])
			}
			rest = rest[min(i+1, len(rest)):]
		} else {
			e := strings.IndexAny(rest, ", \t")
			if e < 0 {
				e = len(rest)
			}
			val.WriteString(rest[:e])
			rest = rest[e:]
		}
		out[len(out)-1].p[strings.ToLower(word)] = val.String()
		v = rest
	}
}

func (c *challenge) sign(req *http.Request, user, pass string) *http.Request {
	r := req.Clone(req.Context())
	if c.scheme == "basic" {
		r.SetBasicAuth(user, pass)
		return r
	}
	c.mu.Lock()
	c.count++
	nc := fmt.Sprintf("%08x", c.count)
	c.mu.Unlock()
	var hash func() hash.Hash = md5.New
	if strings.HasPrefix(strings.ToUpper(c.algo), "SHA-256") {
		hash = sha256.New
	}
	sum := func(parts ...string) string {
		h := hash()
		_, _ = io.WriteString(h, strings.Join(parts, ":"))
		return hex.EncodeToString(h.Sum(nil))
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	cnonce, uri := hex.EncodeToString(raw), r.URL.RequestURI()
	a1 := sum(user, c.realm, pass)
	if strings.HasSuffix(strings.ToUpper(c.algo), "-SESS") {
		a1 = sum(a1, c.nonce, cnonce)
	}
	a2 := sum(r.Method, uri)
	quote := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
	v := "Digest username=" + quote(user) + ", realm=" + quote(c.realm) + ", nonce=" + quote(c.nonce) + ", uri=" + quote(uri)
	if c.qop {
		v += `, qop=auth, nc=` + nc + `, cnonce="` + cnonce + `", response="` + sum(a1, c.nonce, nc, cnonce, "auth", a2) + `"`
	} else {
		v += `, response="` + sum(a1, c.nonce, a2) + `"`
	}
	if c.algo != "" {
		v += ", algorithm=" + c.algo
	}
	if c.opaque != "" {
		v += ", opaque=" + quote(c.opaque)
	}
	r.Header.Set("Authorization", v)
	return r
}

// refusal names the reason behind a status that is not success.
func refusal(status int, h http.Header) Code {
	switch status {
	case http.StatusUnauthorized:
		if parseChallenge(h) != nil {
			return CodeLogin
		}
		return CodeLinkExpired
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return CodeLinkExpired
	}
	return CodeHTTP
}

// Refused describes an answer that is not success as an Error.
func Refused(resp *http.Response) *Error {
	return &Error{Code: refusal(resp.StatusCode, resp.Header), Status: resp.StatusCode}
}
