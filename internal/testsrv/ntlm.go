package testsrv

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4"
)

// NTLM is a server that signs in connections the way MS-NLMP describes, bare or
// under the name of Negotiate, as Windows does it where there is no domain. The
// clients of Windows are the ones that show it is right, see the tests.
type NTLM struct {
	*httptest.Server
	User, Pass string

	Good, Bad, Requests atomic.Int64
	Drop                atomic.Int64 // this many connections end after the challenge
	Every               atomic.Bool  // every request has to sign in
	Negotiate           atomic.Bool  // that is the only way in
	Bound               atomic.Bool  // "Extended Protection": the login has to name our certificate

	mu    sync.Mutex
	conns map[string]bool // signed in, by address of the client
	Names []string        // DOMAIN\name of everybody who tried
}

type ntlmConn struct {
	challenge []byte
	ok        bool
}

type ntlmKey struct{}

// NewNTLM serves next to those who know the password.
func NewNTLM(user, pass string, next http.Handler, secure bool) *NTLM {
	s := &NTLM{User: user, Pass: pass, conns: map[string]bool{}}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Requests.Add(1)
		c := r.Context().Value(ntlmKey{}).(*ntlmConn) // one request at a time
		if c.ok && s.Every.Load() && r.Header.Get("Authorization") == "" {
			c.ok = false
		}
		if c.ok && r.Header.Get("Authorization") == "" {
			next.ServeHTTP(w, r)
			return
		}
		no := func(offers ...string) {
			for _, o := range offers {
				w.Header().Add("WWW-Authenticate", o)
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(bytes.Repeat([]byte("sign in "), 200))
		}
		want, ways := "NTLM", []string{"Negotiate", "NTLM"}
		if s.Negotiate.Load() {
			want, ways = "Negotiate", ways[:1]
		}
		word, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		m, _ := base64.StdEncoding.DecodeString(token)
		if word != want || len(m) < 12 || !bytes.HasPrefix(m, []byte("NTLMSSP\x00")) {
			no(ways...)
			return
		}
		switch m[8] {
		case 1:
			c.ok, c.challenge = false, make([]byte, 8)
			_, _ = rand.Read(c.challenge)
			if s.Drop.Add(-1) >= 0 {
				w.Header().Set("Connection", "close")
			}
			no(want + " " + base64.StdEncoding.EncodeToString(challengeMessage(c.challenge)))
		case 3:
			name, good := s.check(m, c.challenge)
			c.challenge = nil // may be answered once
			s.mu.Lock()
			s.Names = append(s.Names, name)
			s.conns[r.RemoteAddr] = good
			s.mu.Unlock()
			if !good {
				s.Bad.Add(1)
				no(ways...)
				return
			}
			s.Good.Add(1)
			c.ok = true
			next.ServeHTTP(w, r)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	s.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, ntlmKey{}, &ntlmConn{})
	}
	if secure {
		s.StartTLS()
	} else {
		s.Start()
	}
	return s
}

// Conns counts the connections that were signed in.
func (s *NTLM) Conns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *NTLM) Tried() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Names...)
}

func wide(s string) []byte {
	var b []byte
	for _, c := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

func challengeMessage(challenge []byte) []byte {
	name := wide("TESTSRV")
	var info []byte
	pair := func(id uint16, v []byte) {
		info = binary.LittleEndian.AppendUint16(info, id)
		info = binary.LittleEndian.AppendUint16(info, uint16(len(v)))
		info = append(info, v...)
	}
	pair(2, name)
	pair(1, name)
	pair(4, wide("testsrv.test"))
	pair(3, wide("testsrv.test"))
	pair(7, binary.LittleEndian.AppendUint64(nil, uint64(time.Now().UnixNano()/100+116444736000000000)))
	pair(0, nil)
	const head = 56
	m := append([]byte("NTLMSSP\x00"), 2, 0, 0, 0)
	field := func(n, at int) {
		m = binary.LittleEndian.AppendUint16(m, uint16(n))
		m = binary.LittleEndian.AppendUint16(m, uint16(n))
		m = binary.LittleEndian.AppendUint32(m, uint32(at))
	}
	field(len(name), head)
	// UNICODE, REQUEST_TARGET, NTLM, ALWAYS_SIGN, TARGET_TYPE_SERVER, EXTENDED_SESSIONSECURITY, TARGET_INFO, VERSION, 128, 56
	m = binary.LittleEndian.AppendUint32(m, 0x1|0x4|0x200|0x8000|0x20000|0x80000|0x800000|0x2000000|0x20000000|0x80000000)
	m = append(m, challenge...)
	m = append(m, make([]byte, 8)...)
	field(len(info), head+len(name))
	m = append(m, 10, 0, 0x7c, 0x4f, 0, 0, 0, 15)
	return append(append(m, name...), info...)
}

func (s *NTLM) check(m, challenge []byte) (name string, ok bool) {
	if len(m) < 64 || len(challenge) != 8 {
		return "no challenge on this connection", false
	}
	field := func(at int) []byte {
		n, off := int(binary.LittleEndian.Uint16(m[at:])), int(binary.LittleEndian.Uint32(m[at+4:]))
		if off+n > len(m) {
			return nil
		}
		return m[off : off+n]
	}
	text := func(b []byte) string {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return string(utf16.Decode(u))
	}
	answer, domain, user := field(20), text(field(28)), text(field(36))
	name = domain + `\` + user
	if len(answer) <= 24 || !strings.EqualFold(user, s.User) {
		return name, false // 24 is the old NTLM, which nobody should send
	}
	mac := func(key []byte, parts ...[]byte) []byte {
		h := hmac.New(md5.New, key)
		for _, p := range parts {
			h.Write(p)
		}
		return h.Sum(nil)
	}
	h := md4.New()
	h.Write(wide(s.Pass))
	key := mac(h.Sum(nil), wide(strings.ToUpper(user)+domain))
	if !hmac.Equal(answer[:16], mac(key, challenge, answer[16:])) {
		return name, false
	}
	return name, !s.Bound.Load() || s.bound(answer[16:])
}

// bound looks for the hash of our certificate in what the client has signed.
func (s *NTLM) bound(blob []byte) bool {
	cert := sha256.Sum256(s.Certificate().Raw)
	data := append([]byte("tls-server-end-point:"), cert[:]...)
	all := md5.Sum(append(binary.LittleEndian.AppendUint32(make([]byte, 16), uint32(len(data))), data...))
	for b := blob[min(28, len(blob)):]; len(b) >= 4; {
		id, n := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		if id == 0 || 4+n > len(b) {
			break
		}
		if id == 10 {
			return bytes.Equal(b[4:4+n], all[:])
		}
		b = b[4+n:]
	}
	return false
}
