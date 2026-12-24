// Package engine downloads one file over many connections.
//
// How it works, in short: the first request doubles as the first data stream.
// Idle connections take over part of whichever segment would finish last (by
// time, not by size). The number of connections grows while that makes the
// download faster and shrinks when the server objects.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	bufSize      = 512 << 10
	minSplit     = 512 << 10
	minSplitSlow = 64 << 10
	flushEvery   = 250 * time.Millisecond
	tickEvery    = 250 * time.Millisecond
	saveEvery    = 3 * time.Second
	sampleSize   = 64 << 10
	startConns   = 8
	fastConn     = 32 << 20 // bytes per second
	// MaxConns is the most connections one download may open.
	MaxConns = 64
	// AutoConns is the ceiling when the user leaves the choice to the engine.
	AutoConns = 32
)

// Span is a piece of the file: [Start,Pos) is on disk, [Pos,End) is missing.
type Span struct {
	Start int64 `json:"s"`
	Pos   int64 `json:"p"`
	End   int64 `json:"e"`
}

// State is everything needed to continue a download later.
type State struct {
	URLs         []string `json:"urls"`
	Dir          string   `json:"dir"`
	Name         string   `json:"name"`
	Size         int64    `json:"size"` // -1 when unknown
	Resumable    bool     `json:"resumable"`
	ETag         string   `json:"etag,omitempty"`
	LastModified string   `json:"lastModified,omitempty"`
	ContentType  string   `json:"contentType,omitempty"`
	Started      bool     `json:"started"`
	Segs         []Span   `json:"segs,omitempty"`
}

func (s *State) PartPath() string { return filepath.Join(s.Dir, s.Name+PartSuffix) }

// Downloaded counts the bytes on disk.
func (s *State) Downloaded() (n int64) {
	for _, g := range s.Segs {
		n += g.Pos - g.Start
	}
	return n
}

type Config struct {
	State    State
	Name     string // file name chosen by the user; empty means ask the server
	Headers  http.Header
	Client   *http.Client
	MaxConns int // 0 = automatic
	Limits   []*Limiter
	Hash     string // optional "sha256:<hex>" / "md5:<hex>"

	StallTimeout time.Duration // no bytes for this long = reconnect
	GiveUpAfter  time.Duration // no progress at all for this long = fail

	// Place chooses the folder once the name is known; nil keeps State.Dir.
	Place func(name string) string

	OnMeta func(State) // name and size became known
	OnSave func(State) // call after bytes are safely on disk
}

type segment struct {
	start, pos, end int64
	owner           *worker
}

type worker struct {
	seg       *segment
	src       *source
	cancel    context.CancelCauseFunc
	bytes     atomic.Int64
	last      int64
	speed     float64
	streaming bool
	fails     int
	expired   int
}

type source struct {
	url      string
	resolved string // address after redirects, reused to save round trips
	ok, bad  bool
	busy     bool // being verified
}

// Task runs one download. Create a new Task for every start or resume.
type Task struct {
	cfg  Config
	file *os.File
	wake chan struct{}
	dead chan error
	wg   sync.WaitGroup

	mu           sync.Mutex
	st           State
	segs         []*segment
	workers      []*worker
	sources      []*source
	target       int // connections wanted
	cap          int // connections the server tolerates, 0 = no known limit
	capUntil     time.Time
	capHold      time.Duration
	noSpawnUntil time.Time
	settled      bool
	best         float64
	rampAt       time.Time
	slowSince    time.Time
	speed        float64
	ttfb         time.Duration
	lastProgress time.Time
	badRange     int
}

var (
	errTakeover = errors.New("segment taken over by a faster connection")
	errDone     = errors.New("download finished")
)

func New(cfg Config) *Task {
	if cfg.StallTimeout == 0 {
		cfg.StallTimeout = 15 * time.Second
	}
	if cfg.GiveUpAfter == 0 {
		cfg.GiveUpAfter = 60 * time.Second
	}
	auto := cfg.MaxConns <= 0
	if auto {
		cfg.MaxConns = AutoConns
	}
	cfg.MaxConns = min(cfg.MaxConns, MaxConns)
	t := &Task{
		cfg: cfg, st: cfg.State, wake: make(chan struct{}, 1), dead: make(chan error, 1),
		ttfb: 100 * time.Millisecond, capHold: 20 * time.Second,
	}
	t.target = min(startConns, cfg.MaxConns)
	if !auto {
		t.target, t.settled = cfg.MaxConns, true // the user picked a number: use it
	}
	for i, u := range cfg.State.URLs {
		t.sources = append(t.sources, &source{url: u, ok: i == 0})
	}
	return t
}

// Run downloads until the file is complete, ctx is cancelled (pause) or an
// unrecoverable error happens. It returns the final path.
func (t *Task) Run(ctx context.Context) (string, error) {
	if len(t.sources) == 0 {
		return "", fatal(CodeBadLink, errors.New("no link"))
	}
	wctx, stop := context.WithCancelCause(ctx)
	defer stop(errDone)
	t.lastProgress = time.Now()

	var first *opened
	resumed, err := t.reopen()
	if err != nil {
		return "", err
	}
	if !resumed {
		if first, err = t.begin(wctx); err != nil {
			return "", err
		}
	}
	defer t.file.Close()
	if t.cfg.OnMeta != nil {
		t.cfg.OnMeta(t.State())
	}
	if first != nil {
		w := &worker{seg: t.segs[0], src: t.sources[0]}
		t.segs[0].owner = w
		t.start(wctx, w, first)
	}

	err = t.control(ctx, wctx)
	stop(errDone)
	t.wg.Wait()
	if err != nil {
		t.save()
		return "", err
	}
	return t.finish(ctx)
}

// reopen continues an earlier download. It reports false when there is
// nothing usable on disk and the download has to begin again.
func (t *Task) reopen() (bool, error) {
	if !t.st.Started {
		return false, nil
	}
	f, err := os.OpenFile(t.st.PartPath(), os.O_RDWR, 0)
	if err != nil && !os.IsNotExist(err) {
		return false, fatal(CodeFile, err)
	}
	if err == nil {
		fi, e := f.Stat()
		if e == nil && t.st.Resumable && fi.Size() == t.st.Size && len(t.st.Segs) > 0 {
			segs := make([]*segment, 0, len(t.st.Segs))
			for _, s := range t.st.Segs {
				segs = append(segs, &segment{start: s.Start, pos: s.Pos, end: s.End})
			}
			t.file = f
			t.mu.Lock() // the window may be asking for a Snapshot already
			t.segs = segs
			t.mu.Unlock()
			return true, nil
		}
		f.Close()
		if e := os.Remove(t.st.PartPath()); e != nil {
			return false, fatal(CodeFile, e)
		}
	}
	t.cfg.Name = t.st.Name
	t.mu.Lock()
	t.st.Started, t.st.Segs = false, nil
	t.mu.Unlock()
	return false, nil
}

type opened struct {
	resp   *http.Response
	cancel context.CancelCauseFunc
}

// begin sends the first request and prepares the file on disk.
func (t *Task) begin(ctx context.Context) (*opened, error) {
	src := t.sources[0]
	var (
		resp *http.Response
		m    Meta
		err  error
	)
	rctx, cancel := context.WithCancelCause(ctx)
	for fails := 0; ; fails++ {
		at := time.Now()
		resp, m, err = openFirst(rctx, t.cfg.Client, src.url, t.cfg.Headers)
		if err == nil {
			t.ttfb = time.Since(at)
			break
		}
		if ctx.Err() != nil {
			cancel(nil)
			return nil, ctx.Err()
		}
		var se *statusError
		var fe *Error
		wait := backoff(fails)
		if errors.As(err, &se) {
			wait = max(wait, se.retryAfter)
		}
		if errors.As(err, &fe) || (se != nil && se.expired()) || time.Since(t.lastProgress)+wait > t.cfg.GiveUpAfter {
			cancel(nil)
			return nil, classify(err)
		}
		sleep(ctx, wait)
	}
	abort := func(e error) (*opened, error) {
		cancel(nil)
		resp.Body.Close()
		return nil, e
	}
	if t.st.Size > 0 && m.Size > 0 && t.st.Size != m.Size {
		// The caller expected a different file (often a login page).
		return abort(&Error{Code: CodeDifferent, Err: fmt.Errorf("expected %d bytes, got %d", t.st.Size, m.Size)})
	}
	src.resolved = m.FinalURL
	name := m.Name
	if t.cfg.Name != "" {
		name = SafeName(t.cfg.Name)
	}
	if t.cfg.Place != nil {
		t.st.Dir = t.cfg.Place(name)
	}
	f, name, err := createPart(t.st.Dir, name)
	if err != nil {
		return abort(fatal(CodeFile, err))
	}
	discard := func(code Code, e error) (*opened, error) {
		f.Close()
		os.Remove(f.Name())
		return abort(fatal(code, e))
	}
	if m.Size > 0 {
		if free, e := freeSpace(t.st.Dir); e == nil && free < m.Size {
			return discard(CodeDiskFull, fmt.Errorf("need %d bytes, %d free", m.Size, free))
		}
		_ = setSparse(f, true) // not supported on FAT/exFAT; only a speed-up
		if e := f.Truncate(m.Size); e != nil {
			code := CodeFile
			if isDiskFull(e) {
				code = CodeDiskFull
			}
			return discard(code, e)
		}
	}
	t.file = f
	end := m.Size
	if end < 0 {
		end = math.MaxInt64
	}
	t.mu.Lock()
	t.st.Name, t.st.Size, t.st.Resumable = name, m.Size, m.Resumable
	t.st.ETag, t.st.LastModified, t.st.ContentType = m.ETag, m.LastModified, m.ContentType
	t.st.Started = true
	t.segs = []*segment{{end: end}}
	t.mu.Unlock()
	return &opened{resp, cancel}, nil
}

func (t *Task) control(ctx, wctx context.Context) error {
	tick := time.NewTicker(tickEvery)
	defer tick.Stop()
	lastTick, lastSave := time.Now(), time.Now()
	saving := make(chan struct{}, 1)
	defer func() { saving <- struct{}{} }() // wait for a save in progress
	for {
		if t.complete() {
			return nil
		}
		t.balance(wctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-t.dead:
			return err
		case <-t.wake:
		case now := <-tick.C:
			t.measure(now, now.Sub(lastTick))
			lastTick = now
			if now.Sub(lastSave) >= saveEvery {
				select {
				case saving <- struct{}{}:
					lastSave = now
					go func() { t.save(); <-saving }()
				default:
				}
			}
		}
	}
}

func (t *Task) complete() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range t.segs {
		if s.pos < s.end {
			return false
		}
	}
	return true
}

func (t *Task) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *Task) fail(err error) {
	select {
	case t.dead <- err:
	default:
	}
}

// ---- scheduling -----------------------------------------------------------

func (t *Task) wanted() int {
	if !t.st.Resumable {
		return 1
	}
	if t.cap > 0 {
		return min(t.target, t.cap)
	}
	return t.target
}

// balance opens connections until there are as many as wanted.
func (t *Task) balance(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.workers) < t.wanted() {
		if len(t.workers) > 0 && time.Now().Before(t.noSpawnUntil) {
			return
		}
		w := &worker{}
		if w.src = t.pickSource(); w.src == nil {
			return
		}
		if !t.acquire(w) {
			return
		}
		t.startLocked(ctx, w, nil)
	}
	t.checkMirrors(ctx)
}

func (t *Task) start(ctx context.Context, w *worker, first *opened) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.startLocked(ctx, w, first)
}

func (t *Task) startLocked(ctx context.Context, w *worker, first *opened) {
	t.workers = append(t.workers, w)
	t.wg.Add(1)
	go t.work(ctx, w, first)
}

// acquire gives w a free segment, or part of a busy one. Caller holds t.mu.
func (t *Task) acquire(w *worker) bool {
	for _, s := range t.segs {
		if s.owner == nil && s.pos < s.end {
			s.owner, w.seg = w, s
			return true
		}
	}
	if !t.st.Resumable {
		return false
	}
	var avg float64
	n := 0
	for _, o := range t.workers {
		if o.streaming && o.speed > 0 {
			avg += o.speed
			n++
		}
	}
	if n > 0 {
		avg /= float64(n)
	}
	reconnect := t.ttfb.Seconds()

	best, bestETA := -1, 0.0
	for i, s := range t.segs {
		if s.owner == nil || s.pos >= s.end {
			continue
		}
		rem := float64(s.end - s.pos)
		eta := math.MaxFloat64 / 4
		if s.owner.speed > 0 {
			eta = rem / s.owner.speed
		} else {
			eta = eta / 1e18 * rem // unknown speed: compare by size
		}
		least := float64(2 * minSplit)
		if s.owner.speed > 0 && eta > 3 {
			least = 2 * minSplitSlow
		}
		if rem < least || eta/2 < 1.5*reconnect || eta <= bestETA {
			continue
		}
		best, bestETA = i, eta
	}
	if best >= 0 {
		s := t.segs[best]
		rem := s.end - s.pos
		share := 0.5
		if sp := s.owner.speed; sp > 0 && avg > 0 {
			share = min(0.9, max(0.5, avg/(avg+sp)))
		}
		keep := int64(float64(rem) * (1 - share))
		keep = min(max(keep, minSplitSlow), rem-minSplitSlow)
		mid := s.pos + keep
		ns := &segment{start: mid, pos: mid, end: s.end, owner: w}
		s.end = mid
		t.segs = append(t.segs, nil)
		copy(t.segs[best+2:], t.segs[best+1:])
		t.segs[best+1] = ns
		w.seg = ns
		return true
	}
	// Endgame: rescue the tail from a connection far slower than the rest.
	if avg > 0 {
		for _, s := range t.segs {
			if s.owner == nil || s.pos >= s.end || s.owner.cancel == nil || !s.owner.streaming {
				continue
			}
			rem := float64(s.end - s.pos)
			eta := rem / max(s.owner.speed, 1)
			if eta > 3 && eta > 3*(rem/avg+reconnect) {
				s.owner.cancel(errTakeover)
				s.owner.seg = nil
				s.owner, w.seg = w, s
				return true
			}
		}
	}
	return false
}

func (t *Task) measure(now time.Time, dt time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if dt <= 0 {
		return
	}
	var sum float64
	streaming := 0
	for _, w := range t.workers {
		b := w.bytes.Load()
		v := float64(b-w.last) / dt.Seconds()
		w.last = b
		sum += v
		if w.speed == 0 {
			w.speed = v
		} else {
			w.speed += 0.3 * (v - w.speed)
		}
		if w.streaming {
			streaming++
		}
	}
	if t.speed == 0 {
		t.speed = sum
	} else {
		t.speed += 0.3 * (sum - t.speed)
	}
	t.ramp(now, streaming)
	t.compact()
}

// ramp decides how many connections are worth having.
func (t *Task) ramp(now time.Time, streaming int) {
	if t.cap > 0 && now.After(t.capUntil) {
		t.cap++ // carefully try whether the server allows one more
		t.capUntil = now.Add(t.capHold)
	}
	if t.rampAt.IsZero() {
		if streaming > 0 {
			t.rampAt = now
		}
		return
	}
	for _, l := range t.cfg.Limits {
		if l.Rate() > 0 {
			return // more connections cannot help below a speed limit
		}
	}
	if t.settled {
		if t.cfg.MaxConns <= t.target || t.best == 0 {
			return
		}
		if t.speed > 0.6*t.best {
			t.slowSince = time.Time{}
		} else if t.slowSince.IsZero() {
			t.slowSince = now
		} else if now.Sub(t.slowSince) > 5*time.Second {
			// The network changed: look for the right number again.
			t.settled, t.best, t.rampAt, t.slowSince = false, t.speed, now, time.Time{}
		}
		return
	}
	age := now.Sub(t.rampAt)
	if age < time.Second+2*t.ttfb || (streaming < t.wanted() && age < 4*time.Second) {
		return
	}
	if t.best > 0 && t.speed < 1.1*t.best {
		t.settled = true
		return
	}
	t.best = max(t.best, t.speed)
	// Connections this fast are not being held back one by one, so the line or
	// the disk is the limit and more of them would only get in each other's way.
	if t.target >= t.cfg.MaxConns || t.speed > fastConn*float64(streaming) {
		t.settled = true
		return
	}
	t.target = min(2*t.target, t.cfg.MaxConns)
	t.rampAt = now
}

// compact merges neighbouring finished segments so the list stays short.
func (t *Task) compact() {
	out := t.segs[:0]
	for _, s := range t.segs {
		if n := len(out); n > 0 {
			p := out[n-1]
			if p.pos >= p.end && s.pos >= s.end && p.owner == nil && s.owner == nil && p.end == s.start {
				p.end, p.pos = s.end, s.end
				continue
			}
		}
		out = append(out, s)
	}
	clear(t.segs[len(out):])
	t.segs = out
}

// ---- workers --------------------------------------------------------------

func (t *Task) work(ctx context.Context, w *worker, first *opened) {
	defer t.wg.Done()
	defer t.retire(w)
	buf := make([]byte, bufSize)
	for ctx.Err() == nil {
		t.mu.Lock()
		if w.seg != nil && w.seg.pos >= w.seg.end {
			w.seg.owner, w.seg = nil, nil
			if len(t.workers) > t.wanted() {
				t.mu.Unlock()
				return
			}
		}
		if w.seg == nil && !t.acquire(w) {
			t.mu.Unlock()
			return
		}
		seg := w.seg
		t.mu.Unlock()

		got, err := t.fetch(ctx, w, seg, first, buf)
		first = nil
		if ctx.Err() != nil {
			return
		}
		if got > 0 {
			w.fails, w.expired = 0, 0
		}
		if err == nil && got == 0 {
			err = errEmptyBody
		}
		if err != nil && !t.onError(ctx, w, err) {
			return
		}
	}
}

func (t *Task) retire(w *worker) {
	t.mu.Lock()
	if w.seg != nil && w.seg.owner == w {
		w.seg.owner = nil
	}
	for i, o := range t.workers {
		if o == w {
			t.workers = append(t.workers[:i], t.workers[i+1:]...)
			break
		}
	}
	t.mu.Unlock()
	t.signal()
}

// onError decides what a failed connection does next. It reports whether the
// worker should go on.
func (t *Task) onError(ctx context.Context, w *worker, err error) bool {
	if errors.Is(err, errTakeover) {
		return false
	}
	var fe *Error
	if errors.As(err, &fe) {
		t.fail(err)
		return false
	}
	w.fails++
	wait := backoff(w.fails - 1)

	t.mu.Lock()
	others := 0
	for _, o := range t.workers {
		if o != w && o.streaming {
			others++
		}
	}
	if !t.st.Resumable && w.seg != nil && w.seg.owner == w {
		w.seg.pos = 0 // this server cannot continue from the middle
	}
	var se *statusError
	switch {
	case errors.As(err, &se):
		if w.fails == 1 && se.expired() && w.src.resolved != "" && w.src.resolved != w.src.url {
			w.src.resolved = "" // follow the redirect again: signed links expire
			t.mu.Unlock()
			return true
		}
		if se.refused() && others > 0 {
			t.limitConns(others, se.retryAfter)
			t.mu.Unlock()
			return false
		}
		if se.status == http.StatusRequestedRangeNotSatisfiable {
			t.mu.Unlock()
			t.fail(&Error{Code: CodeChanged, Status: se.status})
			return false
		}
		if se.expired() {
			if others > 0 {
				t.noSpawnUntil = time.Now().Add(2 * time.Second)
				t.mu.Unlock()
				return false
			}
			w.expired++
			if w.expired >= 2 {
				alive := t.dropSource(w)
				t.mu.Unlock()
				if !alive {
					t.fail(classify(err))
				}
				return alive
			}
		}
		wait = max(wait, se.retryAfter)
	case errors.Is(err, errValidator):
		t.badRange++
		if t.badRange >= 3 {
			alive := t.dropSource(w)
			t.badRange = 0
			t.mu.Unlock()
			if !alive {
				t.fail(classify(err))
			}
			return alive
		}
	default:
		if others > 0 && w.fails >= 3 {
			t.limitConns(others, 0)
			t.mu.Unlock()
			return false
		}
	}
	idle := time.Since(t.lastProgress)
	t.mu.Unlock()
	if idle+wait > t.cfg.GiveUpAfter {
		t.fail(classify(err))
		return false
	}
	sleep(ctx, wait)
	return true
}

func (t *Task) limitConns(n int, wait time.Duration) {
	t.cap = max(1, n)
	t.capUntil = time.Now().Add(t.capHold)
	t.capHold = min(2*t.capHold, 5*time.Minute)
	t.noSpawnUntil = time.Now().Add(max(wait, time.Second))
}

func backoff(n int) time.Duration {
	d := min(300*time.Millisecond<<min(n, 6), 10*time.Second)
	return d/2 + time.Duration(rand.Int64N(int64(d)/2+1))
}

// fetch streams one segment. It returns the number of bytes received.
func (t *Task) fetch(parent context.Context, w *worker, seg *segment, first *opened, buf []byte) (got int64, err error) {
	var resp *http.Response
	var ctx context.Context
	var cancel context.CancelCauseFunc
	if first != nil {
		resp, cancel, ctx = first.resp, first.cancel, first.resp.Request.Context()
	} else {
		ctx, cancel = context.WithCancelCause(parent)
	}
	defer cancel(nil)
	why := func(e error) error {
		if c := context.Cause(ctx); c != nil && !errors.Is(c, context.Canceled) {
			return c
		}
		return e
	}
	t.mu.Lock()
	w.cancel = cancel
	t.mu.Unlock()

	if resp == nil {
		at := time.Now()
		if resp, err = t.open(ctx, w, seg); err != nil {
			return 0, why(err)
		}
		t.mu.Lock()
		t.ttfb += (time.Since(at) - t.ttfb) / 4
		t.mu.Unlock()
	}
	defer resp.Body.Close()
	t.setStreaming(w, true)
	defer t.setStreaming(w, false)

	stall := time.AfterFunc(t.cfg.StallTimeout, func() { cancel(errStall) })
	defer stall.Stop()

	fill, flushed := 0, time.Now()
	for {
		size, limited := t.chunk()
		n, rerr := resp.Body.Read(buf[fill:min(len(buf), fill+size)])
		stall.Stop()
		fill += n
		got += int64(n)
		w.bytes.Add(int64(n))
		if n > 0 && limited {
			for _, l := range t.cfg.Limits {
				l.Wait(ctx, n)
			}
		}
		if fill == len(buf) || rerr != nil || time.Since(flushed) >= flushEvery || t.reaches(seg, fill) {
			done, cerr := t.commit(w, seg, buf[:fill])
			if cerr != nil {
				return got, cerr
			}
			fill, flushed = 0, time.Now()
			if done {
				// Read the little that is left so the connection can be reused.
				if rerr == nil {
					stall.Reset(2 * time.Second)
					_, _ = io.CopyN(io.Discard, resp.Body, 128<<10)
				}
				return got, nil
			}
		}
		if rerr == io.EOF {
			return got, t.ended(w, seg)
		}
		if rerr != nil {
			return got, why(rerr)
		}
		stall.Reset(t.cfg.StallTimeout)
	}
}

func (t *Task) setStreaming(w *worker, on bool) {
	t.mu.Lock()
	w.streaming = on
	if !on {
		w.speed = 0
		w.cancel = nil
	}
	t.mu.Unlock()
}

// chunk returns how much to read at once; small pieces keep limits smooth.
func (t *Task) chunk() (int, bool) {
	size, limited := bufSize, false
	for _, l := range t.cfg.Limits {
		if r := l.Rate(); r > 0 {
			limited = true
			size = min(size, int(min(max(r/20, 4<<10), 64<<10)))
		}
	}
	return size, limited
}

func (t *Task) reaches(seg *segment, fill int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return seg.pos+int64(fill) >= seg.end
}

// commit writes data at the segment's position. The end of the segment may
// move closer at any time, so progress is clipped to it afterwards.
func (t *Task) commit(w *worker, seg *segment, data []byte) (done bool, err error) {
	t.mu.Lock()
	if seg.owner != w {
		t.mu.Unlock()
		return false, errTakeover
	}
	pos, n := seg.pos, min(int64(len(data)), seg.end-seg.pos)
	t.mu.Unlock()
	if n > 0 {
		if _, err := t.file.WriteAt(data[:n], pos); err != nil {
			if isDiskFull(err) {
				return false, fatal(CodeDiskFull, err)
			}
			return false, fatal(CodeFile, err)
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if seg.owner != w {
		return false, errTakeover
	}
	seg.pos = min(pos+n, seg.end)
	if n > 0 {
		t.lastProgress = time.Now()
		t.badRange = 0
	}
	return seg.pos >= seg.end, nil
}

// ended handles a clean end of the response body.
func (t *Task) ended(w *worker, seg *segment) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Size < 0 && seg.owner == w {
		seg.end, t.st.Size = seg.pos, seg.pos // now the size is known
		return nil
	}
	if !t.st.Resumable && seg.pos < seg.end {
		return io.ErrUnexpectedEOF
	}
	return nil // a server may send less than asked; ask again for the rest
}

// open requests the missing part of a segment and checks that the answer is
// really that part of the same file.
func (t *Task) open(ctx context.Context, w *worker, seg *segment) (*http.Response, error) {
	t.mu.Lock()
	src := w.src
	url, origin := src.url, ""
	if src.resolved != "" {
		url, origin = src.resolved, src.url
	}
	from, to, st := seg.pos, seg.end, t.st
	t.mu.Unlock()

	if !st.Resumable {
		resp, err := request(ctx, t.cfg.Client, src.url, "", t.cfg.Headers, -1, -1, "")
		if err != nil {
			return nil, err
		}
		if resp.ContentLength != st.Size {
			resp.Body.Close()
			return nil, fatal(CodeChanged, errValidator)
		}
		return resp, nil
	}
	ifRange := ""
	if src == t.sources[0] {
		ifRange = st.ETag
	}
	resp, err := request(ctx, t.cfg.Client, url, origin, t.cfg.Headers, from, to, ifRange)
	if err != nil {
		return nil, err
	}
	bad := func() (*http.Response, error) {
		resp.Body.Close()
		return nil, errValidator
	}
	if resp.StatusCode == http.StatusOK {
		if from != 0 || resp.ContentLength != st.Size {
			return bad()
		}
	} else if cr, err := parseContentRange(resp.Header.Get("Content-Range")); err != nil ||
		cr.start != from || cr.end > to || (cr.total >= 0 && cr.total != st.Size) {
		return bad()
	}
	if src == t.sources[0] {
		if e := strongETag(resp.Header); e != "" && st.ETag != "" && e != st.ETag {
			return bad()
		}
		if lm := resp.Header.Get("Last-Modified"); st.ETag == "" && lm != "" && st.LastModified != "" && lm != st.LastModified {
			return bad()
		}
	}
	t.mu.Lock()
	src.resolved = resp.Request.URL.String()
	t.mu.Unlock()
	return resp, nil
}

// ---- mirrors --------------------------------------------------------------

// pickSource returns the usable source with the fewest connections.
func (t *Task) pickSource() *source {
	var best *source
	least := math.MaxInt
	for _, s := range t.sources {
		if !s.ok || s.bad {
			continue
		}
		n := 0
		for _, w := range t.workers {
			if w.src == s {
				n++
			}
		}
		if n < least {
			best, least = s, n
		}
	}
	return best
}

// dropSource stops using w's source and moves w to another one if possible.
func (t *Task) dropSource(w *worker) bool {
	w.src.bad = true
	w.expired = 0
	if s := t.pickSource(); s != nil {
		w.src = s
		return true
	}
	return false
}

// checkMirrors verifies extra links against bytes already on disk, because
// two files of equal size are not necessarily the same file.
func (t *Task) checkMirrors(ctx context.Context) {
	if !t.st.Resumable {
		return
	}
	for _, s := range t.sources {
		if s.ok || s.bad || s.busy {
			continue
		}
		at := int64(-1)
		for _, g := range t.segs {
			if g.pos-g.start >= sampleSize {
				at = g.start
				break
			}
		}
		if at < 0 {
			return
		}
		s.busy = true
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			err := compareSample(ctx, t.cfg.Client, s.url, t.cfg.Headers, t.file, at, t.st.Size)
			t.mu.Lock()
			s.busy, s.ok, s.bad = false, err == nil, err != nil
			t.mu.Unlock()
			t.signal()
		}()
	}
}

func compareSample(ctx context.Context, c *http.Client, url string, hdr http.Header, f io.ReaderAt, at, size int64) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n := min(sampleSize, size-at)
	resp, err := request(ctx, c, url, "", hdr, at, at+n, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	cr, err := parseContentRange(resp.Header.Get("Content-Range"))
	if err != nil || resp.StatusCode != http.StatusPartialContent || cr.start != at || cr.total != size {
		return errValidator
	}
	want, have := make([]byte, n), make([]byte, n)
	if _, err := f.ReadAt(want, at); err != nil {
		return err
	}
	if _, err := io.ReadFull(resp.Body, have); err != nil {
		return err
	}
	if string(want) != string(have) {
		return errValidator
	}
	return nil
}

// Relink checks that a new link serves the same file as an unfinished
// download and returns the state to continue with.
func Relink(ctx context.Context, c *http.Client, st State, url string, hdr http.Header) (State, error) {
	m, err := Probe(ctx, c, url, hdr)
	if err != nil {
		return st, err
	}
	if st.Started && st.Resumable {
		if !m.Resumable || m.Size != st.Size {
			return st, fatal(CodeDifferent, fmt.Errorf("expected %d bytes, got %d", st.Size, m.Size))
		}
		for _, g := range st.Segs {
			if n := g.Pos - g.Start; n > 0 {
				f, err := os.Open(st.PartPath())
				if err != nil {
					return st, fatal(CodeFile, err)
				}
				defer f.Close()
				at := max(g.Start, g.Pos-sampleSize)
				if err := compareSample(ctx, c, url, hdr, f, at, st.Size); err != nil {
					return st, fatal(CodeDifferent, err)
				}
				break
			}
		}
	}
	st.URLs = []string{url}
	st.ETag, st.LastModified = m.ETag, m.LastModified
	return st, nil
}

// ---- state ----------------------------------------------------------------

// State returns a copy that is safe to store.
func (t *Task) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.st
	st.Segs = make([]Span, 0, len(t.segs))
	for _, s := range t.segs {
		st.Segs = append(st.Segs, Span{s.start, s.pos, s.end})
	}
	return st
}

// save records progress. The positions are read before flushing, so what is
// recorded can never be ahead of what is on disk.
func (t *Task) save() {
	if t.file == nil || t.cfg.OnSave == nil {
		return
	}
	st := t.State()
	if t.file.Sync() == nil {
		t.cfg.OnSave(st)
	}
}

func (t *Task) finish(ctx context.Context) (string, error) {
	st := t.State()
	if err := t.file.Truncate(st.Size); err != nil {
		return "", fatal(CodeFile, err)
	}
	if t.cfg.Hash != "" {
		if err := VerifyHash(ctx, t.file, t.cfg.Hash); err != nil {
			t.save()
			return "", err
		}
	}
	_ = setSparse(t.file, false)
	if err := t.file.Sync(); err != nil {
		return "", fatal(CodeFile, err)
	}
	if err := t.file.Close(); err != nil {
		return "", fatal(CodeFile, err)
	}
	MarkFromInternet(st.PartPath())
	name, err := Finalize(st.PartPath(), st.Dir, st.Name)
	if err != nil {
		return "", fatal(CodeFile, err)
	}
	t.mu.Lock()
	t.st.Name = name
	t.mu.Unlock()
	return filepath.Join(st.Dir, name), nil
}

// Conn describes one live connection for the UI.
type Conn struct {
	Start int64   `json:"s"`
	Pos   int64   `json:"p"`
	End   int64   `json:"e"`
	Speed float64 `json:"v"`
	Live  bool    `json:"on"`
}

type Snapshot struct {
	Size       int64   `json:"size"`
	Downloaded int64   `json:"done"`
	Speed      float64 `json:"speed"`
	Conns      int     `json:"conns"`
	Segs       []Conn  `json:"segs"`
}

func (t *Task) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := Snapshot{Size: t.st.Size, Speed: t.speed, Segs: make([]Conn, 0, len(t.segs))}
	for _, g := range t.segs {
		s.Downloaded += g.pos - g.start
		c := Conn{Start: g.start, Pos: g.pos, End: g.end}
		if t.st.Size < 0 {
			c.End = -1
		}
		if g.owner != nil {
			c.Live, c.Speed = g.owner.streaming, g.owner.speed
		}
		s.Segs = append(s.Segs, c)
	}
	for _, w := range t.workers {
		if w.streaming {
			s.Conns++
		}
	}
	return s
}
