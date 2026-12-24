// Package remote serves a small page with which a phone on the same network
// can watch and steer the downloads. It is off unless the user turns it on.
//
// Every request needs a long random key that only the QR code on the screen
// contains. The page shows names and progress, but no folders, links or
// settings, and cannot open or delete files.
package remote

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var page []byte

type Item struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Err    string  `json:"err,omitempty"`
	Size   int64   `json:"size"`
	Bytes  int64   `json:"bytes"`
	Speed  float64 `json:"speed,omitempty"`
}

// Backend is what the phone may do.
type Backend interface {
	Lang() string
	Items() []Item
	Add(link string) error
	Act(action, id string) error // pause, resume, remove; empty id = all
}

type Server struct {
	b   Backend
	key string
	srv *http.Server
	l   net.Listener

	mu    sync.Mutex
	wrong int
	from  time.Time
}

// Port is tried first, so that a saved bookmark keeps working.
const Port = 8787

// Serve starts listening. An empty host means every network of this computer.
func Serve(b Backend, host, key string) (*Server, error) {
	if len(key) < 20 {
		return nil, errors.New("key too short")
	}
	l, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(Port)))
	if err != nil {
		if l, err = net.Listen("tcp4", net.JoinHostPort(host, "0")); err != nil {
			return nil, err
		}
	}
	s := &Server{b: b, key: key, l: l}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /api/list", s.guard(s.list))
	mux.HandleFunc("POST /api/add", s.guard(s.add))
	mux.HandleFunc("POST /api/act", s.guard(s.act))
	s.srv = &http.Server{
		Handler: s.near(mux), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	go func() { _ = s.srv.Serve(l) }()
	return s, nil
}

func (s *Server) Port() int { return s.l.Addr().(*net.TCPAddr).Port }

func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.srv.Shutdown(ctx) != nil {
		_ = s.srv.Close()
	}
}

// near lets in only devices on the local network, and only when they use a
// plain address: a web site that points its own name at this computer is not
// answered.
func (s *Server) near(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, err := netip.ParseAddrPort(r.RemoteAddr)
		a := from.Addr().Unmap()
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		_, named := netip.ParseAddr(host)
		if err != nil || !(a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()) || named != nil {
			http.Error(w, "local network only", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) page(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; form-action 'none'; base-uri 'none'")
	_, _ = w.Write(page)
}

func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if time.Since(s.from) > time.Minute {
			s.wrong, s.from = 0, time.Now()
		}
		tired := s.wrong > 100
		s.mu.Unlock()
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if tired || subtle.ConstantTimeCompare([]byte(got), []byte(s.key)) != 1 {
			s.mu.Lock()
			s.wrong++
			s.mu.Unlock()
			http.Error(w, "wrong key", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		next(w, r)
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request) {
	items := s.b.Items()
	if items == nil {
		items = []Item{}
	}
	reply(w, map[string]any{"lang": s.b.Lang(), "items": items})
}

func (s *Server) add(w http.ResponseWriter, r *http.Request) {
	var m struct{ URL string }
	if json.NewDecoder(r.Body).Decode(&m) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.done(w, s.b.Add(m.URL))
}

func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	var m struct{ Action, ID string }
	if json.NewDecoder(r.Body).Decode(&m) != nil || (m.Action != "pause" && m.Action != "resume" && m.Action != "remove") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.done(w, s.b.Act(m.Action, m.ID))
}

func (s *Server) done(w http.ResponseWriter, err error) {
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}
	reply(w, map[string]bool{"ok": err == nil})
}
