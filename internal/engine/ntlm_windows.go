package engine

import (
	"bytes"
	"crypto"
	_ "crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NTLM and Negotiate sign in a connection, not a request: the messages must
// travel on one connection, which then stays signed in. So every request that
// runs has a lane, a transport that never holds more than one connection, for
// itself. Negotiate is Kerberos where Windows finds the domain of the user, and
// NTLM in a wrapping elsewhere.
// The messages come from Windows, but only ever for the login that the user
// typed for this site, never for the one they started Windows with.

const maxLanes = 64 // that wait for work, per login

type lane struct {
	tr     *http.Transport
	signed bool // as far as we know
}

// lanes belong to one site, one method and one login.
type lanes struct {
	base  *http.Transport
	word  string // NTLM or Negotiate
	start func() (*sspi, error)

	// The first sign-in goes alone: a wrong password must reach the server
	// once and not with every connection, or the account gets locked.
	first chan struct{}

	mu    sync.Mutex
	good  bool
	bind  []byte // of the certificate that the site showed last
	idle  []*lane
	ended bool

	unbound bool // for tests: names no certificate
}

func newLanes(base *http.Transport, word string, bind []byte, start func() (*sspi, error)) *lanes {
	return &lanes{base: base, word: word, bind: bind, start: start, first: make(chan struct{}, 1)}
}

func (s *lanes) isGood() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.good
}

func (s *lanes) take() *lane {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.idle); n > 0 {
		l := s.idle[n-1]
		s.idle = s.idle[:n-1]
		return l
	}
	tr := s.base.Clone()
	tr.MaxIdleConnsPerHost = 1
	return &lane{tr: tr}
}

func (s *lanes) give(l *lane) {
	s.mu.Lock()
	keep := !s.ended && len(s.idle) < maxLanes
	if keep {
		s.idle = append(s.idle, l)
	}
	s.mu.Unlock()
	if !keep {
		l.tr.CloseIdleConnections()
	}
}

func (s *lanes) close() {
	s.mu.Lock()
	idle := s.idle
	s.idle, s.ended = nil, true
	s.mu.Unlock()
	for _, l := range idle {
		l.tr.CloseIdleConnections()
	}
}

// roundTrip sends a request over a signed-in connection. blocked is asked once
// more before the login is sent, and refused is told when the server did not
// accept it, before anybody else may try.
func (s *lanes) roundTrip(req *http.Request, blocked func() bool, refused func(*http.Response)) (*http.Response, error) {
	if !s.isGood() {
		select {
		case s.first <- struct{}{}:
			defer func() { <-s.first }()
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		if blocked() {
			return s.base.RoundTrip(req)
		}
	}
	l := s.take()
	resp, no, err := l.send(req, s)
	if err != nil {
		l.signed = false
		s.give(l)
		return nil, err
	}
	if no {
		refused(resp)
	}
	s.mu.Lock()
	if no {
		s.good = false
	} else if l.signed {
		s.good = true
	}
	s.mu.Unlock()
	resp.Request = req
	resp.Body = &laneBody{ReadCloser: resp.Body, done: func(whole bool) {
		l.signed = l.signed && whole // half-read answers end the connection
		s.give(l)
	}}
	return resp, nil
}

type laneBody struct {
	io.ReadCloser
	done  func(whole bool)
	whole atomic.Bool
	once  sync.Once
}

func (b *laneBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.whole.Store(true)
	}
	return n, err
}

func (b *laneBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.done(b.whole.Load()) })
	return err
}

func (l *lane) send(req *http.Request, s *lanes) (resp *http.Response, refused bool, err error) {
	if l.signed {
		resp, err := l.tr.RoundTrip(req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, false, err
		}
		finish(resp) // a new connection, or a server that asks every time
		l.signed = false
	}
	for range 2 {
		same := false
		if resp, same, err = l.handshake(req, s); err != nil {
			return nil, false, err
		}
		if resp.StatusCode != http.StatusUnauthorized {
			l.signed = same
			return resp, false, nil
		}
		if same {
			return resp, true, nil
		}
		finish(resp) // the connection ended in between, which says nothing about the login
	}
	return nil, false, errors.New("the server ends the connection while signing in")
}

// handshake exchanges the messages. same reports that the login itself was
// judged: all of it went over one connection.
func (l *lane) handshake(req *http.Request, s *lanes) (resp *http.Response, same bool, err error) {
	c, err := s.start()
	if err != nil {
		return nil, false, err
	}
	defer c.close()
	s.mu.Lock()
	c.bind = s.bind
	s.mu.Unlock()
	var on net.Conn
	var in []byte
	for step := range 6 { // NTLM takes two, Kerberos one or two, Negotiate up to three
		token, err := c.next(in)
		if errors.Is(err, errDenied) || err == nil && len(token) == 0 {
			// Windows has asked the domain itself and the answer was no, or it
			// has said all it can. Trying again would not help the account.
			resp, err := l.tr.RoundTrip(req)
			return resp, true, err
		}
		if err != nil {
			return nil, false, err
		}
		var now net.Conn
		if resp, err = l.tr.RoundTrip(greet(req, s.word, token, func(x net.Conn) { now = x })); err != nil {
			return nil, false, err
		}
		if step > 0 && now != on {
			return resp, false, nil
		}
		on = now
		if resp.StatusCode != http.StatusUnauthorized {
			// After the first message of NTLM this only means that it lets
			// everybody in now. The one of Kerberos holds the whole login.
			return resp, step > 0 || s.word == "Negotiate", nil
		}
		in = loginToken(resp.Header, s.word)
		if b := binding(resp.TLS); !s.unbound && !bytes.Equal(b, c.bind) {
			// The site has another certificate than the last time.
			s.mu.Lock()
			s.bind = b
			s.mu.Unlock()
			c.bind = b
			if step == 0 && in == nil && s.word == "Negotiate" {
				return resp, false, nil // that alone may be why it said no
			}
		}
		if in == nil {
			return resp, true, nil // it does not want to go on
		}
		finish(resp)
		if resp.Close {
			return resp, false, nil // the answer would arrive on another connection
		}
	}
	return nil, false, errors.New("signing in does not come to an end")
}

func greet(req *http.Request, word string, token []byte, conn func(net.Conn)) *http.Request {
	ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { conn(i.Conn) }})
	r := req.Clone(ctx)
	r.Header.Set("Authorization", word+" "+base64.StdEncoding.EncodeToString(token))
	return r
}

func loginToken(h http.Header, word string) []byte {
	for _, v := range h.Values("WWW-Authenticate") {
		if scheme, token, ok := strings.Cut(strings.TrimSpace(v), " "); ok && strings.EqualFold(scheme, word) {
			if b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(token)); err == nil && len(b) > 0 {
				return b
			}
		}
	}
	return nil
}

// binding ties a login to the encrypted connection it is sent over, so that a
// server in between cannot use it somewhere else. Servers with "Extended
// Protection" insist on it. RFC 5929, tls-server-end-point.
func binding(c *tls.ConnectionState) []byte {
	if c == nil || len(c.PeerCertificates) == 0 {
		return nil
	}
	hash := crypto.SHA256 // also in place of MD5 and SHA-1
	switch c.PeerCertificates[0].SignatureAlgorithm {
	case x509.SHA384WithRSA, x509.ECDSAWithSHA384, x509.SHA384WithRSAPSS:
		hash = crypto.SHA384
	case x509.SHA512WithRSA, x509.ECDSAWithSHA512, x509.SHA512WithRSAPSS:
		hash = crypto.SHA512
	}
	h := hash.New()
	h.Write(c.PeerCertificates[0].Raw)
	return h.Sum([]byte("tls-server-end-point:"))
}

// finish reads an answer to its end, so that its connection can be used again.
func finish(resp *http.Response) {
	_, _ = io.CopyN(io.Discard, resp.Body, 1<<20)
	resp.Body.Close()
}

// ---- the part of Windows that writes the messages --------------------------

var (
	secur32         = windows.NewLazySystemDLL("secur32.dll")
	acquireCred     = secur32.NewProc("AcquireCredentialsHandleW")
	freeCred        = secur32.NewProc("FreeCredentialsHandle")
	initContext     = secur32.NewProc("InitializeSecurityContextW")
	deleteContext   = secur32.NewProc("DeleteSecurityContext")
	errNoLoginGiven = errors.New("no login")
	errDenied       = errors.New("the login was not accepted")
)

type secHandle struct{ lower, upper uintptr }

type identity struct {
	user        *uint16
	userLen     uint32
	domain      *uint16
	domainLen   uint32
	password    *uint16
	passwordLen uint32
	flags       uint32
}

type secBuffer struct {
	size, kind uint32
	data       *byte
}

type secBuffers struct {
	version, count uint32
	list           *secBuffer
}

// sspi is one sign-in.
type sspi struct {
	cred, ctx secHandle
	begun     bool
	target    *uint16 // the service that a Kerberos ticket is for
	bind      []byte
	denied    bool // for tests: a domain that says no
}

// typedLogin prepares a sign-in with a typed name, which may be DOMAIN\name or
// name@domain.
func typedLogin(word, host, user, pass string) (*sspi, error) {
	if user == "" {
		return nil, errNoLoginGiven // Windows would take its own login instead
	}
	domain := ""
	if d, u, ok := strings.Cut(user, `\`); ok {
		domain, user = d, u
	}
	id := identity{flags: 2} // SEC_WINNT_AUTH_IDENTITY_UNICODE
	for _, x := range []struct {
		s string
		p **uint16
		n *uint32
	}{{user, &id.user, &id.userLen}, {domain, &id.domain, &id.domainLen}, {pass, &id.password, &id.passwordLen}} {
		w, err := windows.UTF16FromString(x.s)
		if err != nil {
			return nil, err
		}
		*x.p, *x.n = &w[0], uint32(len(w)-1)
	}
	return acquire(word, host, &id)
}

func acquire(word, host string, id *identity) (*sspi, error) {
	pkg, err := windows.UTF16PtrFromString(word)
	if err != nil {
		return nil, err
	}
	target, err := windows.UTF16PtrFromString("HTTP/" + host)
	if err != nil {
		return nil, err
	}
	c, until := &sspi{target: target}, int64(0)
	r, _, _ := acquireCred.Call(0, uintptr(unsafe.Pointer(pkg)), 2 /* SECPKG_CRED_OUTBOUND */, 0,
		uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&c.cred)), uintptr(unsafe.Pointer(&until)))
	if r != 0 {
		return nil, fmt.Errorf("sign-in is not possible: %#x", uint32(r))
	}
	return c, nil
}

// next returns the message that answers the one of the server.
func (c *sspi) next(in []byte) ([]byte, error) {
	if c.denied {
		return nil, errDenied
	}
	buf := make([]byte, 16<<10)
	out := secBuffer{uint32(len(buf)), 2 /* SECBUFFER_TOKEN */, &buf[0]}
	outs := secBuffers{0, 1, &out}
	var ctx, ins unsafe.Pointer
	var list []secBuffer
	if c.begun {
		if len(in) == 0 {
			return nil, errors.New("empty answer while signing in")
		}
		list = append(list, secBuffer{uint32(len(in)), 2, &in[0]})
		ctx = unsafe.Pointer(&c.ctx)
	}
	if len(c.bind) > 0 {
		const head = 32 // SEC_CHANNEL_BINDINGS: two empty addresses, then the size and place of the rest
		b := append(make([]byte, head), c.bind...)
		binary.LittleEndian.PutUint32(b[24:], uint32(len(c.bind)))
		binary.LittleEndian.PutUint32(b[28:], head)
		list = append(list, secBuffer{uint32(len(b)), 14 /* SECBUFFER_CHANNEL_BINDINGS */, &b[0]})
	}
	if len(list) > 0 {
		ins = unsafe.Pointer(&secBuffers{0, uint32(len(list)), &list[0]})
	}
	attrs, until := uint32(0), int64(0)
	r, _, _ := initContext.Call(uintptr(unsafe.Pointer(&c.cred)), uintptr(ctx), uintptr(unsafe.Pointer(c.target)), 0, 0, 0x10, /* SECURITY_NATIVE_DREP */
		uintptr(ins), 0, uintptr(unsafe.Pointer(&c.ctx)), uintptr(unsafe.Pointer(&outs)), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&until)))
	switch s := uint32(r); {
	case s == 0, s == 0x90312: // SEC_E_OK, SEC_I_CONTINUE_NEEDED
	case s == 0x8009030C, s == 0x8009030E, s>>28 == 0xC: // SEC_E_LOGON_DENIED, SEC_E_NO_CREDENTIALS, or what is wrong with the account
		return nil, fmt.Errorf("%w: %#x", errDenied, s)
	default:
		return nil, fmt.Errorf("sign-in failed: %#x", s)
	}
	c.begun = true
	return buf[:out.size], nil
}

func (c *sspi) close() {
	if c.begun {
		_, _, _ = deleteContext.Call(uintptr(unsafe.Pointer(&c.ctx)))
	}
	_, _, _ = freeCred.Call(uintptr(unsafe.Pointer(&c.cred)))
}

// ---- where it meets the other ways to sign in ------------------------------

func (t *transport) overLane(req *http.Request, c *challenge, site, user, pass string) (*http.Response, error) {
	login := user + "\x00" + pass
	key := site + "\x00" + c.scheme + "\x00" + login
	t.mu.Lock()
	s := t.signed[key]
	if s == nil {
		word, host := map[string]string{"ntlm": "NTLM", "negotiate": "Negotiate"}[c.scheme], req.URL.Hostname()
		s = newLanes(t.tcp, word, c.bind, func() (*sspi, error) { return typedLogin(word, host, user, pass) })
		for k, old := range t.signed {
			if strings.HasPrefix(k, site+"\x00") { // the login was changed
				delete(t.signed, k)
				old.close()
			}
		}
		t.signed[key] = s
	}
	t.mu.Unlock()
	return s.roundTrip(req, func() bool { return t.isRejected(site, login) }, func(resp *http.Response) {
		t.mu.Lock()
		defer t.mu.Unlock()
		if now := parseChallenge(resp.Header); now != nil && now.scheme == c.scheme {
			t.rejected[site] = rejection{login, time.Now().Add(time.Minute)}
		} else {
			delete(t.known, site) // the server has changed its ways
		}
	})
}
