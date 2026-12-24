// Package testsrv is a deliberately awkward HTTP server for tests and
// benchmarks: slow connections, dropped connections, expiring links and more.
package testsrv

import (
	"cmp"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// Data returns n reproducible random bytes.
func Data(n int, seed uint64) []byte {
	b := make([]byte, n)
	_, _ = rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8)}).Read(b)
	return b
}

func Sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type Options struct {
	Data       []byte
	Name       string        // Content-Disposition file name
	ETag       string        // including quotes
	Type       string        // Content-Type, a plain file if empty
	ConnRate   int           // bytes per second for each connection, 0 = unlimited
	SlowOne    int           // rate of the first ranged connection only
	Latency    time.Duration // added before every answer
	DropAfter  int           // cut the connection after this many bytes...
	DropTimes  int64         // ...this many times
	NoRange    bool
	NoLength   bool
	MaxConns   int64 // more simultaneous downloads get RefuseWith
	RefuseWith int
	ShortRange int  // answer with at most this many bytes per request
	Lazy200    bool // answer 200 to "bytes=0-" although ranges work
	H3         bool // https, with HTTP/3 offered next to it
}

type Server struct {
	*httptest.Server
	Opt atomic.Pointer[Options]

	Expired  atomic.Bool // answer 403 to everything
	Sockets  atomic.Int64
	Requests atomic.Int64
	Refused  atomic.Int64
	Sent     atomic.Int64

	drops  atomic.Int64
	active atomic.Int64
	slow   atomic.Bool
	mu     sync.Mutex
	busy   map[net.Conn]bool
	Peak   int // most connections transferring at the same time

	H3Requests atomic.Int64
	h3         *http3.Server
	udp        net.PacketConn
}

// StopH3 makes HTTP/3 go silent, as on networks that do not let it through.
func (s *Server) StopH3() {
	_ = s.h3.Close()
	_ = s.udp.Close()
}

// Close ends everything.
func (s *Server) Close() {
	if s.h3 != nil {
		s.StopH3()
	}
	s.Server.Close()
}

func New(o Options) *Server {
	s := &Server{busy: map[net.Conn]bool{}}
	s.Opt.Store(&o)
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.Config.ConnState = func(c net.Conn, st http.ConnState) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch st {
		case http.StateNew:
			s.Sockets.Add(1)
		case http.StateActive:
			s.busy[c] = true
			s.Peak = max(s.Peak, len(s.busy))
		default:
			delete(s.busy, c)
		}
	}
	if !o.H3 {
		s.Start()
		return s
	}
	s.StartTLS()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: s.Listener.Addr().(*net.TCPAddr).Port})
	if err != nil {
		panic(err)
	}
	s.udp = udp
	s.h3 = &http3.Server{
		TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: s.TLS.Certificates}),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.H3Requests.Add(1)
			s.serve(w, r)
		}),
	}
	go func() { _ = s.h3.Serve(udp) }()
	return s
}

func (s *Server) PeakConns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Peak
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.Requests.Add(1)
	o := s.Opt.Load()
	time.Sleep(o.Latency)
	if r.URL.Path == "/redirect" {
		http.Redirect(w, r, "/file.bin", http.StatusFound)
		return
	}
	if s.Expired.Load() {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	n := s.active.Add(1)
	defer s.active.Add(-1)
	if o.MaxConns > 0 && n > o.MaxConns {
		s.Refused.Add(1)
		w.WriteHeader(o.RefuseWith)
		return
	}
	h := w.Header()
	if o.H3 {
		h.Set("Alt-Svc", fmt.Sprintf(`h3=":%d"; ma=3600`, s.Listener.Addr().(*net.TCPAddr).Port))
	}
	if o.Name != "" {
		h.Set("Content-Disposition", `attachment; filename="`+o.Name+`"`)
	}
	if o.ETag != "" {
		h.Set("ETag", o.ETag)
	}
	h.Set("Content-Type", cmp.Or(o.Type, "application/octet-stream"))
	from, to, size := 0, len(o.Data), len(o.Data)
	rng := r.Header.Get("Range")
	if ir := r.Header.Get("If-Range"); ir != "" && ir != o.ETag {
		rng = ""
	}
	status := http.StatusOK
	if !o.NoRange && rng != "" && !(o.Lazy200 && rng == "bytes=0-") {
		a, b, _ := strings.Cut(strings.TrimPrefix(rng, "bytes="), "-")
		from, _ = strconv.Atoi(a)
		if b != "" {
			to, _ = strconv.Atoi(b)
			to = min(to+1, size)
		}
		if from >= size {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if o.ShortRange > 0 {
			to = min(to, from+o.ShortRange)
		}
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to-1, size))
		status = http.StatusPartialContent
	}
	if !o.NoRange {
		h.Set("Accept-Ranges", "bytes")
	}
	if !o.NoLength {
		h.Set("Content-Length", strconv.Itoa(to-from))
	}
	w.WriteHeader(status)

	rate := o.ConnRate
	if o.SlowOne > 0 && from > 0 && s.slow.CompareAndSwap(false, true) {
		rate = o.SlowOne
	}
	piece := 256 << 10
	if rate > 0 {
		piece = min(piece, max(1<<10, rate/50))
	}
	start, sent := time.Now(), 0
	rc := http.NewResponseController(w)
	for from < to {
		end := min(from+piece, to)
		if o.DropAfter > 0 && sent >= o.DropAfter && s.drops.Add(1) <= o.DropTimes {
			_ = rc.Flush()
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(o.Data[from:end]); err != nil {
			return
		}
		s.Sent.Add(int64(end - from))
		sent += end - from
		from = end
		if rate > 0 {
			_ = rc.Flush()
			due := time.Duration(float64(sent) / float64(rate) * float64(time.Second))
			select {
			case <-time.After(time.Until(start.Add(due))):
			case <-r.Context().Done():
				return
			}
		}
	}
}
