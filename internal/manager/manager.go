// Package manager owns the list of downloads: queue, schedule, categories,
// settings and storage. It knows nothing about windows or HTML.
package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"barq/internal/bt"
	"barq/internal/engine"
	"barq/internal/hls"
	"barq/internal/shell"
	"barq/internal/sites"
)

// Status of an item.
const (
	Queued  = "queued"
	Running = "running"
	Waiting = "waiting" // will retry by itself
	Paused  = "paused"
	Done    = "done"
	Failed  = "failed"
)

type Stream struct {
	URL    string `json:"url"`
	Audio  string `json:"audio,omitempty"`
	Height int    `json:"height,omitempty"`
	Best   bool   `json:"best,omitempty"` // nobody chose a quality yet: take the best one, up to Height if that is given

	Site  bool   `json:"site,omitempty"` // URL is a web page and the video is looked up there
	Pick  string `json:"pick,omitempty"` // the chosen quality of that video
	Sound bool   `json:"sound,omitempty"`
	Ext   string `json:"ext,omitempty"` // file type, if it is sound only
}

// Item is one download as stored on disk.
type Item struct {
	ID       string       `json:"id"`
	Status   string       `json:"status"`
	State    engine.State `json:"state"`
	Stream   *Stream      `json:"stream,omitempty"`
	Torrent  *Torrent     `json:"torrent,omitempty"`
	Name     string       `json:"name"` // name chosen by the user, or best guess so far
	Named    bool         `json:"named"`
	Category string       `json:"category"`
	Page     string       `json:"page,omitempty"`
	Secret   string       `json:"secret,omitempty"` // encrypted request headers
	Conns    int          `json:"conns,omitempty"`
	Limit    int64        `json:"limit,omitempty"`
	Hash     string       `json:"hash,omitempty"`
	Added    time.Time    `json:"added"`
	Finished time.Time    `json:"finished,omitzero"`
	Order    int64        `json:"order"`
	Path     string       `json:"path,omitempty"`
	Size     int64        `json:"size"`
	Bytes    int64        `json:"bytes"`
	Err      string       `json:"err,omitempty"`
	ErrHTTP  int          `json:"errHttp,omitempty"`
	ErrText  string       `json:"errText,omitempty"`
	ActiveMs int64        `json:"activeMs,omitempty"`
	Tries    int          `json:"tries,omitempty"`
	RetryAt  time.Time    `json:"retryAt,omitzero"`

	trial bool // a browser is still holding its own copy of this download
}

// View is what the UI shows for an item.
type View struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Host      string    `json:"host"`
	Page      string    `json:"page"`
	Dir       string    `json:"dir"`
	Path      string    `json:"path"`
	Category  string    `json:"category"`
	Size      int64     `json:"size"`
	Bytes     int64     `json:"bytes"`
	Resumable bool      `json:"resumable"`
	Started   bool      `json:"started"`
	Video     bool      `json:"video"`
	Torrent   bool      `json:"torrent"`
	Height    int       `json:"height"`
	Conns     int       `json:"conns"`
	Limit     int64     `json:"limit"`
	Err       string    `json:"err"`
	ErrHTTP   int       `json:"errHttp"`
	ErrText   string    `json:"errText"`
	Added     time.Time `json:"added"`
	Finished  time.Time `json:"finished"`
	RetryAt   time.Time `json:"retryAt"`
	AvgSpeed  int64     `json:"avgSpeed"`
	Order     int64     `json:"order"`
}

type Progress struct {
	ID     string        `json:"id"`
	Bytes  int64         `json:"bytes"`
	Size   int64         `json:"size"`
	Speed  float64       `json:"speed"`
	Conns  int           `json:"conns"`
	Segs   []engine.Conn `json:"segs,omitempty"`
	Parts  int64         `json:"parts,omitempty"`
	Total  int64         `json:"total,omitempty"`
	Muxing bool          `json:"muxing,omitempty"`

	Preparing bool    `json:"preparing,omitempty"` // looking for the video on its page, or for what a torrent holds
	Checking  bool    `json:"checking,omitempty"`  // reading what is on the disk already
	Seeds     int     `json:"seeds,omitempty"`     // people who have the whole torrent
	Up        float64 `json:"up,omitempty"`        // speed of what is given to others
}

// Event is pushed to the UI.
type Event struct {
	Items    []View     `json:"items,omitempty"`
	Removed  []string   `json:"removed,omitempty"`
	Progress []Progress `json:"progress,omitempty"`
	Settings *Settings  `json:"settings,omitempty"`
	Finished *View      `json:"finished,omitempty"`
	Failed   *View      `json:"failed,omitempty"`
	PowerIn  int        `json:"powerIn,omitempty"` // seconds until the end-of-queue action
	Power    string     `json:"power,omitempty"`
}

type job struct {
	cancel  context.CancelFunc
	task    *engine.Task
	hls     *hls.Job
	bt      *bt.Job
	limiter *engine.Limiter
	forced  bool
	next    string // status after a requested stop
	done    chan struct{}

	preparing atomic.Bool
}

type Manager struct {
	dir    string
	emit   func(Event)
	global *engine.Limiter
	client *http.Client
	bt     *bt.Engine
	stop   chan struct{}
	loops  sync.WaitGroup
	saveMu sync.Mutex

	mu       sync.Mutex
	set      Settings
	items    map[string]*Item
	jobs     map[string]*job
	trash    map[string]*trashed
	dirty    map[string]bool
	gone     []string
	unsaved  bool
	closed   bool
	power    string // action when the queue is finished, used once
	powerAt  time.Time
	finished int // completed since the action was chosen

	logins    map[string]string
	remoteKey string
	looked    map[string]lookedUp // web pages read a moment ago

	tool      func() sites.Tool         // replaced in tests
	powerOff  func(action string) error // replaced in tests
	powerWait time.Duration
}

type trashed struct {
	m     *Manager
	item  *Item
	files bool
	timer *time.Timer
	taken bool // its files are being deleted, it cannot come back
}

// UndoWindow is how long a removed download can be brought back.
const UndoWindow = 10 * time.Second

func New(dir string, emit func(Event)) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := load(dir)
	m := &Manager{
		dir: dir, emit: emit, set: s.Settings, global: engine.NewLimiter(0), stop: make(chan struct{}),
		items: map[string]*Item{}, jobs: map[string]*job{}, trash: map[string]*trashed{}, dirty: map[string]bool{},
		logins: s.Logins, remoteKey: s.RemoteKey, powerOff: PowerOff, powerWait: 60 * time.Second,
		looked: map[string]lookedUp{}, tool: func() sites.Tool { return findTool(dir) },
	}
	if m.logins == nil {
		m.logins = map[string]string{}
	}
	for _, it := range s.Items {
		if it.Status == Running || it.Status == Waiting {
			it.Status = Queued // continue what was interrupted
		}
		m.items[it.ID] = it
	}
	m.client = engine.NewClientWith(engine.ClientOptions{Proxy: m.proxy, Login: m.login, HTTP3: func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.set.HTTP3
	}})
	m.bt = m.newTorrents()
	m.bt.Prune(func(hash string) bool { return m.torrentUsed(hash, nil) })
	m.applyLimit()
	m.loops.Add(1)
	go m.loop()
	return m, nil
}

// Client is what everything goes to the network with, as the settings want it.
func (m *Manager) Client() *http.Client { return m.client }

func (m *Manager) proxy(r *http.Request) (*url.URL, error) {
	m.mu.Lock()
	p := m.set.Proxy
	m.mu.Unlock()
	switch p.Mode {
	case "none":
		return nil, nil
	case "manual":
		if p.URL == "" {
			return nil, nil
		}
		return url.Parse(p.URL)
	case "pac":
		if p.URL == "" {
			return nil, nil
		}
		// Without an answer the download waits. Going around a proxy the user
		// asked for would be worse.
		return pacProxy(p.URL, r.URL)
	}
	return systemProxy(r)
}

func (m *Manager) applyLimit() {
	if m.set.LimitOn {
		m.global.SetRate(m.set.Limit)
	} else {
		m.global.SetRate(0)
	}
}

// ---- background loop ------------------------------------------------------

func (m *Manager) loop() {
	defer m.loops.Done()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case <-m.stop:
			return
		case <-tick.C:
		}
		m.pump()
		m.flushEvents()
		if n%5 == 0 {
			m.save()
		}
	}
}

func (m *Manager) flushEvents() {
	m.mu.Lock()
	var ev Event
	for id := range m.dirty {
		if it := m.items[id]; it != nil {
			ev.Items = append(ev.Items, view(it))
		}
	}
	clear(m.dirty)
	ev.Removed, m.gone = m.gone, nil
	for id, j := range m.jobs {
		if p, ok := progress(id, j); ok {
			if it := m.items[id]; it != nil && !p.Preparing {
				it.Bytes = p.Bytes
				if p.Size > 0 {
					it.Size = p.Size
				}
			}
			ev.Progress = append(ev.Progress, p)
		}
	}
	if !m.powerAt.IsZero() {
		ev.Power, ev.PowerIn = m.power, max(1, int(time.Until(m.powerAt).Seconds()))
	}
	m.mu.Unlock()
	if ev.Items != nil || ev.Removed != nil || ev.Progress != nil || ev.Power != "" {
		m.emit(ev)
	}
}

func progress(id string, j *job) (Progress, bool) {
	switch {
	case j.task != nil:
		s := j.task.Snapshot()
		return Progress{ID: id, Bytes: s.Downloaded, Size: s.Size, Speed: s.Speed, Conns: s.Conns, Segs: s.Segs}, true
	case j.hls != nil:
		p := j.hls.Progress()
		if j.preparing.Load() {
			return Progress{ID: id, Size: -1, Preparing: true}, true
		}
		size := int64(-1)
		if p.Size > 0 {
			size = p.Size
		} else if p.Parts > 0 {
			size = p.Bytes / p.Parts * p.Total // estimate from the pieces so far
		}
		return Progress{ID: id, Bytes: p.Bytes, Size: size, Speed: p.Speed, Conns: int(p.Conns), Parts: p.Parts, Total: p.Total, Muxing: p.Muxing}, true
	case j.bt != nil:
		p := j.bt.Progress()
		if p.Asking || p.Size <= 0 {
			return Progress{ID: id, Size: -1, Preparing: true}, true
		}
		return Progress{ID: id, Bytes: p.Bytes, Size: p.Size, Speed: p.Speed, Conns: p.Peers, Segs: p.Segs, Checking: p.Checking, Seeds: p.Seeds, Up: p.Up}, true
	}
	return Progress{}, false
}

func (m *Manager) save() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	if !m.unsaved {
		m.mu.Unlock()
		return
	}
	m.unsaved = false
	s := storeFile{Version: 1, Settings: m.set, Logins: maps.Clone(m.logins), RemoteKey: m.remoteKey}
	for _, it := range m.items {
		c := *it
		s.Items = append(s.Items, &c)
	}
	m.mu.Unlock()
	sort.Slice(s.Items, func(a, b int) bool { return s.Items[a].Order < s.Items[b].Order })
	if err := writeAtomic(filepath.Join(m.dir, "barq.json"), s); err != nil {
		m.mu.Lock()
		m.unsaved = true // try again on the next round
		m.mu.Unlock()
	}
}

// changed marks an item for storage and for the UI. Caller holds m.mu.
func (m *Manager) changed(it *Item) {
	m.dirty[it.ID] = true
	m.unsaved = true
}

// closeWait is how long Close gives the downloads to stop.
var closeWait = 10 * time.Second

// Close stops everything; unfinished downloads continue at the next start.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	var wait []chan struct{}
	for _, j := range m.jobs {
		j.next = Queued
		j.cancel()
		wait = append(wait, j.done)
	}
	var bin []*trashed
	for _, t := range m.trash {
		t.timer.Stop()
		if !t.taken {
			t.taken = true
			bin = append(bin, t)
		}
	}
	m.mu.Unlock()
	close(m.stop)
	loops := make(chan struct{})
	go func() { m.loops.Wait(); close(loops) }()
	// One of them may be telling the window something while the window waits
	// for this to end. What there is gets saved in any case.
	late, stop := context.WithTimeout(context.Background(), closeWait)
	defer stop()
	for _, d := range append(wait, loops) {
		select {
		case <-d:
		case <-late.Done():
		}
	}
	for _, t := range bin {
		t.destroy()
	}
	m.bt.Close()
	m.mu.Lock()
	m.unsaved = true
	m.mu.Unlock()
	m.save()
}

// ---- queue ----------------------------------------------------------------

func (m *Manager) sorted() []*Item {
	out := make([]*Item, 0, len(m.items))
	for _, it := range m.items {
		out = append(out, it)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Order != out[b].Order {
			return out[a].Order < out[b].Order
		}
		return out[a].ID < out[b].ID
	})
	return out
}

func (m *Manager) pump() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	now := time.Now()
	open := m.set.Schedule.Open(now)
	running, pending := 0, 0
	for _, j := range m.jobs {
		if !j.forced && !open && j.next == "" {
			j.next = Queued
			j.cancel()
		}
		if !j.forced {
			running++
		}
	}
	for _, it := range m.sorted() {
		if it.Status == Waiting {
			pending++
			if now.After(it.RetryAt) && open {
				it.Status = Queued
				m.changed(it)
			}
		}
		if it.Status != Queued || m.jobs[it.ID] != nil {
			continue
		}
		pending++
		if open && running < m.set.MaxActive {
			m.start(it, false)
			running++
		}
	}
	m.checkPower(now, pending+len(m.jobs))
}

func (m *Manager) checkPower(now time.Time, left int) {
	if m.power == "" || m.finished == 0 || left > 0 {
		m.powerAt = time.Time{}
		return
	}
	if m.powerAt.IsZero() {
		m.powerAt = now.Add(m.powerWait)
		return
	}
	if now.After(m.powerAt) {
		action, act := m.power, m.powerOff
		m.power, m.powerAt, m.finished = "", time.Time{}, 0
		m.unsaved = true
		go func() {
			m.save()
			_ = act(action)
		}()
	}
}

// SetPower chooses what happens once when the queue is empty.
func (m *Manager) SetPower(action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch action {
	case "sleep", "hibernate", "shutdown":
	default:
		action = ""
	}
	m.power, m.powerAt, m.finished = action, time.Time{}, 0
}

func (m *Manager) Power() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.power
}

func (m *Manager) headers(it *Item) http.Header {
	h := http.Header{}
	if it.Secret != "" {
		if b, err := unprotect(it.Secret); err == nil {
			var kv map[string]string
			if json.Unmarshal(b, &kv) == nil {
				for k, v := range kv {
					h.Set(k, v)
				}
			}
		}
	}
	if h.Get("Referer") == "" && strings.HasPrefix(it.Page, "http") {
		h.Set("Referer", it.Page)
	}
	return h
}

// start launches an item. Caller holds m.mu.
func (m *Manager) start(it *Item, forced bool) {
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{cancel: cancel, limiter: engine.NewLimiter(it.Limit), forced: forced, done: make(chan struct{})}
	limits := []*engine.Limiter{m.global, j.limiter}
	conns := it.Conns
	if conns == 0 {
		conns = m.set.Conns
	}
	it.Status, it.Err, it.ErrHTTP, it.ErrText = Running, "", 0, ""
	if it.Torrent != nil {
		j.bt = m.torrentJob(it, limits)
	} else if it.Stream != nil {
		j.hls = &hls.Job{
			Client: m.client, Headers: m.headers(it), URL: it.Stream.URL, Audio: it.Stream.Audio,
			Dir: it.State.Dir, Name: stem(it.Name), Conns: conns,
			Limits: limits, FFmpeg: findFFmpeg(m.set.FFmpeg),
		}
		j.preparing.Store(it.Stream.Site)
	} else {
		cfg := engine.Config{
			State: it.State, Headers: m.headers(it), Client: m.client, MaxConns: conns, Limits: limits, Hash: it.Hash,
			OnSave: func(st engine.State) {
				m.mu.Lock()
				it.State, m.unsaved = st, true
				m.mu.Unlock()
			},
			OnMeta: func(st engine.State) {
				m.mu.Lock()
				it.State, it.Name, it.Size = st, st.Name, st.Size
				it.Category = CategoryOf(st.Name)
				m.changed(it)
				m.mu.Unlock()
			},
		}
		if it.Named {
			cfg.Name = it.Name
		}
		if it.State.Dir == "" {
			cfg.Place = func(name string) string { return m.folder(CategoryOf(name)) }
		}
		j.task = engine.New(cfg)
	}
	m.jobs[it.ID] = j
	m.changed(it)
	go m.run(ctx, it, j)
}

func (m *Manager) folder(cat string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.folderLocked(cat)
}

func (m *Manager) folderLocked(cat string) string {
	if m.set.UseCategories && cat != "Other" {
		return filepath.Join(m.set.Dir, cat)
	}
	return m.set.Dir
}

// chooseBest settles the quality of a video that was added without asking,
// for example in a list of links. It stays settled when the item resumes.
func (m *Manager) chooseBest(ctx context.Context, it *Item, j *job) error {
	vs, err := hls.Inspect(ctx, m.client, j.hls.URL, j.hls.Headers)
	if err != nil || len(vs) == 0 {
		return err
	}
	j.hls.URL, j.hls.Audio = vs[0].URL, vs[0].Audio
	m.mu.Lock()
	defer m.mu.Unlock()
	it.Stream = &Stream{URL: vs[0].URL, Audio: vs[0].Audio, Height: vs[0].Height}
	m.changed(it)
	return nil
}

func (m *Manager) run(ctx context.Context, it *Item, j *job) {
	defer close(j.done)
	began := time.Now()
	var p string
	var err error
	if j.bt != nil {
		p, err = j.bt.Run(ctx)
	} else if j.hls != nil {
		site, replaced := it.Stream.Site, false
		if site {
			replaced, err = m.findVideo(ctx, it, j)
			began = time.Now()
		} else if it.Stream.Best {
			err = m.chooseBest(ctx, it, j)
		}
		if replaced && err == nil {
			j.cancel()
			m.mu.Lock()
			delete(m.jobs, it.ID)
			it.Status = Paused
			delete(m.items, it.ID)
			delete(m.dirty, it.ID)
			m.gone, m.unsaved = append(m.gone, it.ID), true
			m.mu.Unlock()
			return
		}
		if err == nil {
			p, err = j.hls.Run(ctx)
		}
	} else {
		p, err = j.task.Run(ctx)
	}
	j.cancel()

	m.mu.Lock()
	delete(m.jobs, it.ID)
	it.ActiveMs += time.Since(began).Milliseconds()
	var ev Event
	switch {
	case err == nil:
		it.Status, it.Path, it.Name = Done, p, filepath.Base(p)
		it.Finished, it.Tries, it.State.Segs = time.Now(), 0, nil
		it.State.Dir = filepath.Dir(p)
		it.Secret = "" // logins are not needed any more
		if j.bt != nil {
			it.Size = j.bt.Progress().Size
			it.Bytes = it.Size
		} else {
			it.Category = CategoryOf(it.Name)
			if fi, e := os.Stat(p); e == nil {
				it.Size, it.Bytes = fi.Size(), fi.Size()
			}
		}
		m.finished++
		v := view(it)
		ev.Finished = &v
	case ctx.Err() != nil && j.next != "":
		it.Status = j.next
	case engine.CodeOf(err) == engine.CodeLinkExpired && it.Stream != nil && it.Stream.Site && it.Tries < 3:
		// The addresses from the page have run out. The page has new ones.
		m.forgetPage(it.Stream.URL)
		it.Tries++
		it.Status, it.Err, it.ErrText = Waiting, string(engine.CodeNetwork), err.Error()
		it.RetryAt = time.Now().Add(time.Duration(it.Tries) * 3 * time.Second)
	case (engine.CodeOf(err) == engine.CodeNetwork || engine.CodeOf(err) == bt.CodeNobody) && it.Tries < 50:
		it.Tries++
		it.Status, it.Err, it.ErrText = Waiting, string(engine.CodeOf(err)), err.Error()
		it.RetryAt = time.Now().Add(min(time.Duration(it.Tries)*15*time.Second, 5*time.Minute))
	default:
		it.Status, it.Err, it.ErrText = Failed, string(engine.CodeOf(err)), err.Error()
		var e *engine.Error
		if errors.As(err, &e) {
			it.ErrHTTP = e.Status
		}
		if !it.trial {
			v := view(it)
			ev.Failed = &v
		}
	}
	if j.task != nil && err != nil {
		if st := j.task.State(); st.Started {
			it.State, it.Bytes = st, st.Downloaded()
		}
	}
	m.changed(it)
	if m.items[it.ID] != it {
		delete(m.dirty, it.ID) // removed meanwhile
		ev = Event{}
	}
	m.mu.Unlock()
	if ev.Finished != nil || ev.Failed != nil {
		m.emit(ev)
	}
}

// ---- commands -------------------------------------------------------------

type AddRequest struct {
	URL     string            `json:"url"`
	Mirrors []string          `json:"mirrors"`
	Name    string            `json:"name"`
	Dir     string            `json:"dir"`
	Page    string            `json:"page"`
	Headers map[string]string `json:"headers"`
	Size    int64             `json:"size"`
	Stream  *Stream           `json:"stream"`
	Files   []int             `json:"files"` // of a torrent
	Conns   int               `json:"conns"`
	Limit   int64             `json:"limit"`
	Hash    string            `json:"hash"`
	Later   bool              `json:"later"` // add without starting
	Again   bool              `json:"again"` // allow a second copy
	Mime    string            `json:"-"`     // what the browser was given, for TakeOver
}

type AddResult struct {
	ID        string `json:"id"`
	Duplicate string `json:"duplicate"` // id of an existing item with this link
	Relinked  bool   `json:"relinked"`  // the link revived an older download
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp") || u.Host == "" {
		return nil, &engine.Error{Code: engine.CodeBadLink, Err: errors.New("not a download link")}
	}
	return u, nil
}

// Add puts a download in the queue.
func (m *Manager) Add(r AddRequest) (AddResult, error) { return m.add(r, false) }

// takeOverWait is how long a browser download waits for the server to answer us.
const takeOverWait = 12 * time.Second

// TakeOver adds a download that a browser has already begun and reports
// success only when the server really gives us the same file. After an error
// nothing is left in the list and the browser goes on by itself.
func (m *Manager) TakeOver(ctx context.Context, r AddRequest) (View, error) {
	r.Again = true
	res, err := m.add(r, true)
	if err != nil {
		return View{}, err
	}
	began := time.Now()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.Lock()
		it := m.items[res.ID]
		if it == nil {
			m.mu.Unlock()
			return View{}, nil // the user removed it already
		}
		v, kind, fail := view(it), it.State.ContentType, error(nil)
		switch {
		case it.Status == Failed || it.Status == Waiting:
			fail = &engine.Error{Code: engine.Code(it.Err), Status: it.ErrHTTP, Err: errors.New(it.ErrText)}
		case it.State.Started && strings.HasPrefix(kind, "text/html") && !strings.Contains(r.Mime, "html"):
			fail = &engine.Error{Code: engine.CodeDifferent, Err: errors.New("got a web page instead of the file")}
		case it.State.Started || it.Status == Done || it.Status == Paused, it.Status == Queued && time.Since(began) > time.Second:
			it.trial = false // ours now, or waiting for its turn
			m.mu.Unlock()
			return v, nil
		case time.Since(began) > takeOverWait:
			fail = &engine.Error{Code: engine.CodeNetwork, Err: errors.New("the server did not answer in time")}
		}
		m.mu.Unlock()
		if fail != nil {
			m.Remove(true, res.ID)
			return View{}, fail
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			m.Remove(true, res.ID)
			return View{}, ctx.Err()
		}
	}
}

func (m *Manager) add(r AddRequest, trial bool) (AddResult, error) {
	if bt.IsMagnet(r.URL) {
		return m.addTorrent(r)
	}
	u, err := m.takeLogin(r.URL)
	if err != nil {
		return AddResult{}, err
	}
	urls := []string{u.String()}
	for _, x := range r.Mirrors {
		if x = strings.TrimSpace(x); x == "" {
			continue
		}
		mu, err := m.takeLogin(x)
		if err != nil {
			return AddResult{}, err
		}
		urls = append(urls, mu.String())
	}
	if r.Hash != "" {
		if _, _, err := engine.ParseHash(r.Hash); err != nil {
			return AddResult{}, &engine.Error{Code: engine.CodeHash, Err: err}
		}
	}
	if r.Dir != "" && !filepath.IsAbs(r.Dir) {
		return AddResult{}, &engine.Error{Code: engine.CodeFile, Err: errors.New("folder must be a full path")}
	}
	var secret string
	if len(r.Headers) > 0 {
		clean := map[string]string{}
		for k, v := range r.Headers {
			switch http.CanonicalHeaderKey(k) {
			case "Cookie", "Authorization", "Referer", "User-Agent", "Origin":
				if !strings.ContainsAny(v, "\r\n") && v != "" {
					clean[http.CanonicalHeaderKey(k)] = v
				}
			}
		}
		b, _ := json.Marshal(clean)
		if secret, err = protect(b); err != nil {
			return AddResult{}, err
		}
	}
	name := ""
	if r.Name != "" {
		name = engine.SafeName(r.Name)
	}
	if r.Stream == nil && !trial && u.Scheme != "ftp" {
		if sites.Known(urls[0]) {
			r.Stream = &Stream{URL: urls[0], Site: true, Best: true}
		} else if hls.IsPlaylist(urls[0], "") {
			r.Stream = &Stream{URL: urls[0], Best: true}
		}
	}
	if r.Stream != nil {
		if su, err := checkURL(r.Stream.URL); err != nil || su.Scheme == "ftp" {
			return AddResult{}, &engine.Error{Code: engine.CodeBadLink, Err: errors.New("not a video link")}
		}
		if name == "" && !r.Stream.Site {
			name = engine.SafeName(strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path)))
		}
		if want := r.Stream.ext(); name != "" && !strings.EqualFold(filepath.Ext(name), want) {
			name = stem(name) + want
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if !r.Again {
		for _, o := range m.items {
			if len(o.State.URLs) > 0 && o.State.URLs[0] == urls[0] && o.Status != Failed && (o.Status != Done || exists(o.Path)) {
				return AddResult{Duplicate: o.ID}, nil
			}
		}
	}
	now := time.Now()
	it := &Item{
		ID: newID(), Status: Queued, Name: name, Named: name != "", Stream: r.Stream, Page: r.Page, Secret: secret,
		Conns: min(max(r.Conns, 0), engine.MaxConns), Limit: max(r.Limit, 0), Hash: r.Hash, Added: now, Order: now.UnixNano(), Size: -1, trial: trial,
		State: engine.State{URLs: urls, Dir: r.Dir, Size: -1},
	}
	if r.Size > 0 && r.Stream == nil {
		it.Size, it.State.Size = r.Size, r.Size
	}
	switch {
	case name != "":
	case it.Stream != nil:
		it.Name = strings.TrimPrefix(u.Hostname(), "www.") // until the page tells the title
	default:
		it.Name = engine.NameFrom(http.Header{}, u)
	}
	it.Category = CategoryOf(it.Name)
	if it.Stream != nil {
		if it.Category = "Video"; it.Stream.Sound {
			it.Category = "Music"
		}
		if it.State.Dir == "" {
			it.State.Dir = m.folderLocked(it.Category)
		}
		if name != "" {
			it.Name = m.freeVideoName(it.State.Dir, it.Name, nil)
		}
	}
	if r.Later {
		it.Status = Paused
	}
	m.items[it.ID] = it
	m.changed(it)
	return AddResult{ID: it.ID}, nil
}

// videoJob names the folder in which the pieces of a video are collected.
func videoJob(dir, name string) *hls.Job {
	return &hls.Job{Dir: dir, Name: engine.SafeName(stem(name))}
}

// freeVideoName keeps two videos with the same title from collecting their
// pieces in the same folder. Caller holds m.mu.
func (m *Manager) freeVideoName(dir, name string, self *Item) string {
	taken := func(name string) bool {
		j := videoJob(dir, name)
		for _, o := range m.items {
			if o.Stream != nil && o != self && o.Status != Done {
				if k := videoJob(o.State.Dir, o.Name); strings.EqualFold(k.WorkDir(), j.WorkDir()) {
					return true
				}
			}
		}
		return exists(j.WorkDir())
	}
	base, ext := []rune(stem(name)), name[len(stem(name)):]
	for n := 2; taken(name); n++ {
		name = fmt.Sprintf("%s (%d)%s", string(base[:min(len(base), 100)]), n, ext)
	}
	return name
}

// Revive looks for an unfinished download whose link stopped working and that
// matches this request, and continues it with the new link.
func (m *Manager) Revive(ctx context.Context, r AddRequest) (string, bool) {
	if r.Size <= 0 || r.Name == "" {
		return "", false
	}
	want := strings.ToLower(engine.SafeName(r.Name))
	m.mu.Lock()
	var ids []string
	for id, it := range m.items {
		if it.Status == Failed && it.Err == string(engine.CodeLinkExpired) && it.State.Started &&
			it.State.Size == r.Size && strings.ToLower(it.State.Name) == want {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		if m.Relink(ctx, id, r.URL, r.Headers) == nil {
			return id, true
		}
	}
	return "", false
}

// Relink gives an unfinished download a new link after checking that it is
// the same file.
func (m *Manager) Relink(ctx context.Context, id, raw string, hdr map[string]string) error {
	u, err := m.takeLogin(raw)
	if err != nil {
		return err
	}
	raw = u.String()
	m.mu.Lock()
	it := m.items[id]
	if it == nil || m.jobs[id] != nil || it.Stream != nil || it.Torrent != nil {
		m.mu.Unlock()
		return errors.New("this download cannot get a new link now")
	}
	h, st, secret := m.headers(it), it.State, it.Secret
	m.mu.Unlock()
	if len(hdr) > 0 {
		h = http.Header{}
		for k, v := range hdr {
			h.Set(k, v)
		}
		b, _ := json.Marshal(hdr)
		if secret, err = protect(b); err != nil {
			return err
		}
	}
	st, err = engine.Relink(ctx, m.client, st, raw, h)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items[id] != it || m.jobs[id] != nil {
		return errors.New("the download changed meanwhile")
	}
	it.State, it.Secret, it.Status, it.Err, it.ErrText, it.ErrHTTP = st, secret, Queued, "", "", 0
	m.changed(it)
	return nil
}

func (m *Manager) Pause(ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		it := m.items[id]
		if it == nil {
			continue
		}
		if j := m.jobs[id]; j != nil {
			j.next = Paused
			j.cancel()
		} else if it.Status == Queued || it.Status == Waiting {
			it.Status = Paused
			m.changed(it)
		}
	}
}

// Resume queues items again. With now they start even if the queue is full
// or closed by the schedule.
func (m *Manager) Resume(now bool, ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		it := m.items[id]
		if it == nil || it.Status == Done || m.closed {
			continue
		}
		if j := m.jobs[id]; j != nil {
			if j.next != "" {
				j.next = Queued // was stopping: come back afterwards
			}
			j.forced = j.forced || now
			continue
		}
		it.Tries = 0
		if now {
			m.start(it, true)
			continue
		}
		it.Status, it.Err, it.ErrText, it.ErrHTTP = Queued, "", "", 0
		m.changed(it)
	}
}

func (m *Manager) IDs(status ...string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, it := range m.sorted() {
		for _, s := range status {
			if it.Status == s {
				out = append(out, it.ID)
			}
		}
	}
	return out
}

// Restart throws away what was downloaded and begins again.
func (m *Manager) Restart(id string) error {
	m.mu.Lock()
	it := m.items[id]
	if it != nil && m.jobs[id] == nil && it.Torrent != nil {
		was := *it
		if it.Status != Done {
			it.Status = Paused // stays out of the queue until its files are gone
		}
		m.mu.Unlock()
		m.eraseTorrent(&was)
		if !m.torrentUsed(was.Torrent.Hash, it) {
			m.bt.ForgetPieces(was.Torrent.Hash)
		}
		m.mu.Lock()
	}
	defer m.mu.Unlock()
	if it == nil || m.jobs[id] != nil {
		return errors.New("stop the download first")
	}
	if it.Torrent != nil {
		it.Torrent = &Torrent{Hash: it.Torrent.Hash, Files: it.Torrent.Files}
	} else if it.State.Started && it.Status != Done {
		if err := os.Remove(it.State.PartPath()); err != nil && !os.IsNotExist(err) {
			return &engine.Error{Code: engine.CodeFile, Err: err}
		}
	}
	it.State = engine.State{URLs: it.State.URLs, Dir: it.State.Dir, Size: -1}
	it.Status, it.Err, it.ErrText, it.ErrHTTP, it.Bytes, it.Size, it.Path = Queued, "", "", 0, 0, -1, ""
	it.ActiveMs, it.Finished, it.Tries = 0, time.Time{}, 0
	m.changed(it)
	return nil
}

// destroy deletes the files. Only the one who has set taken may call it. The
// item stays in the trash until then: what is known about a torrent is needed
// to find its files, and another copy may be about to go as well.
func (t *trashed) destroy() {
	it := t.item
	if it.Status != Done {
		if it.Torrent != nil {
			t.m.eraseTorrent(it)
		} else if it.Stream != nil {
			j := videoJob(it.State.Dir, it.Name)
			_ = os.RemoveAll(j.WorkDir())
		} else if it.State.Started {
			_ = os.Remove(it.State.PartPath())
		}
	} else if t.files {
		_ = recycle(it.Path)
	}
	t.m.mu.Lock()
	delete(t.m.trash, it.ID)
	t.m.mu.Unlock()
	if it.Torrent != nil && !t.m.torrentUsed(it.Torrent.Hash, it) {
		t.m.bt.Forget(it.Torrent.Hash)
	}
}

// Remove takes items off the list. Nothing is deleted from disk until the
// undo window has passed.
func (m *Manager) Remove(files bool, ids ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		it := m.items[id]
		if it == nil {
			continue
		}
		var done chan struct{}
		if j := m.jobs[id]; j != nil {
			j.next = Paused
			j.cancel()
			done = j.done
		} else if it.Status != Done && it.Status != Failed {
			it.Status = Paused
		}
		delete(m.items, id)
		delete(m.dirty, id)
		m.gone = append(m.gone, id)
		m.unsaved = true
		t := &trashed{m: m, item: it, files: files}
		t.timer = time.AfterFunc(UndoWindow, func() {
			if done != nil {
				<-done
			}
			m.mu.Lock()
			mine := m.trash[id] == t && !t.taken
			if mine {
				t.taken = true
			}
			m.mu.Unlock()
			if mine {
				t.destroy()
			}
		})
		m.trash[id] = t
	}
}

// Undo brings back recently removed items.
func (m *Manager) Undo(ids ...string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, id := range ids {
		t := m.trash[id]
		if t == nil || t.taken {
			continue
		}
		t.timer.Stop()
		delete(m.trash, id)
		m.items[id] = t.item
		m.changed(t.item)
		n++
	}
	return n
}

// Move changes the queue order: the item goes just before another one, or to
// the end when before is empty.
func (m *Manager) Move(id, before string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.items[id]
	if it == nil || id == before {
		return
	}
	var list []*Item
	for _, o := range m.sorted() {
		if o == it {
			continue
		}
		if o.ID == before {
			list = append(list, it)
		}
		list = append(list, o)
	}
	if before == "" || m.items[before] == nil {
		list = append(list, it)
	}
	for i, o := range list {
		if o.Order != int64(i) {
			o.Order = int64(i)
			m.changed(o)
		}
	}
}

func (m *Manager) SetItemLimit(id string, bps int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if it := m.items[id]; it != nil {
		it.Limit = max(bps, 0)
		if j := m.jobs[id]; j != nil {
			j.limiter.SetRate(it.Limit)
		}
		m.changed(it)
	}
}

func (m *Manager) Hash(ctx context.Context, id, algo string) (string, error) {
	m.mu.Lock()
	it := m.items[id]
	p := ""
	if it != nil && it.Status == Done {
		p = it.Path
	}
	m.mu.Unlock()
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return engine.HashReader(ctx, f, algo)
}

// ---- queries --------------------------------------------------------------

func view(it *Item) View {
	v := View{
		ID: it.ID, Status: it.Status, Name: it.Name, Page: it.Page, Dir: it.State.Dir, Path: it.Path, Category: it.Category,
		Size: it.Size, Bytes: it.Bytes, Resumable: it.State.Resumable || it.Stream != nil || it.Torrent != nil, Started: it.State.Started,
		Video: it.Stream != nil, Torrent: it.Torrent != nil,
		Conns: it.Conns, Limit: it.Limit, Err: it.Err, ErrHTTP: it.ErrHTTP, ErrText: it.ErrText,
		Added: it.Added, Finished: it.Finished, RetryAt: it.RetryAt, Order: it.Order,
	}
	if it.Stream != nil {
		v.Height = it.Stream.Height
	}
	if len(it.State.URLs) > 0 {
		v.URL = it.State.URLs[0]
		v.Host = hostOf(v.URL)
	}
	if it.Status == Done && it.ActiveMs > 0 {
		v.AvgSpeed = it.Bytes * 1000 / it.ActiveMs
	}
	return v
}

func (m *Manager) List() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]View, 0, len(m.items))
	for _, it := range m.sorted() {
		out = append(out, view(it))
	}
	return out
}

func (m *Manager) Get(id string) (View, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.items[id]
	if it == nil {
		return View{}, false
	}
	return view(it), true
}

func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// Shell is how Windows starts this program. It stays empty in tests, which
// must not change the settings of Windows.
var Shell shell.App

func (m *Manager) SetSettings(s Settings) error {
	s.clean()
	if s.Proxy.Mode != "system" && s.Proxy.Mode != "none" && s.Proxy.URL != "" {
		u, err := url.Parse(s.Proxy.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && (u.Scheme != "socks5" || s.Proxy.Mode == "pac")) {
			return &engine.Error{Code: "bad_proxy", Err: errors.New("not a proxy address")}
		}
	}
	m.mu.Lock()
	auto, open := m.set.Autostart != s.Autostart, m.set.OpenTorrents != s.OpenTorrents
	m.mu.Unlock()
	if open {
		if err := Shell.Set(s.OpenTorrents); err != nil {
			return err
		}
	}
	if auto {
		if err := setAutostart(s.Autostart); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.set, m.unsaved = s, true
	m.applyLimit()
	m.mu.Unlock()
	m.bt.SetUpload(s.upload())
	m.emit(Event{Settings: &s})
	return nil
}

func (m *Manager) FFmpeg() string { return findFFmpeg(m.Settings().FFmpeg) }

// ProbeResult describes a link before it is added.
type ProbeResult struct {
	Name      string        `json:"name"`
	Size      int64         `json:"size"`
	Resumable bool          `json:"resumable"`
	Category  string        `json:"category"`
	Dir       string        `json:"dir"`
	Page      bool          `json:"page"` // the link is a web page, not a file
	Variants  []hls.Variant `json:"variants"`
	SoundDir  string        `json:"soundDir,omitempty"` // instead of Dir, if only the sound is wanted
	Site      string        `json:"site,omitempty"`     // the video was found on a page of this site
	Seconds   int           `json:"seconds,omitempty"`  // length of that video
	List      []ListEntry   `json:"list,omitempty"`     // the page holds several videos
	Torrent   *TorrentInfo  `json:"torrent,omitempty"`
}

func (m *Manager) Probe(ctx context.Context, raw string, hdr map[string]string) (ProbeResult, error) {
	if bt.IsMagnet(raw) {
		return m.probeTorrent(ctx, raw)
	}
	u, err := m.takeLogin(raw)
	if err != nil {
		return ProbeResult{}, err
	}
	h := http.Header{}
	for k, v := range hdr {
		h.Set(k, v)
	}
	whole := ctx
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	raw = u.String()
	if sites.Known(raw) {
		return m.Look(whole, raw)
	}
	meta, err := engine.Probe(ctx, m.client, raw, h)
	if err != nil {
		return ProbeResult{}, err
	}
	if isTorrentFile(meta) && u.Scheme != "ftp" {
		if r, err := m.fetchTorrent(ctx, raw, h); err == nil {
			return r, nil
		} // otherwise it is a file like any other
	}
	r := ProbeResult{Name: meta.Name, Size: meta.Size, Resumable: meta.Resumable, Category: CategoryOf(meta.Name)}
	r.Page = strings.HasPrefix(meta.ContentType, "text/html")
	if hls.IsPlaylist(raw, meta.ContentType) {
		if r.Variants, err = hls.Inspect(ctx, m.client, raw, h); err != nil {
			return ProbeResult{}, err
		}
		r.Name = strings.TrimSuffix(meta.Name, filepath.Ext(meta.Name)) + ".mp4"
		r.Category, r.Size, r.Resumable = "Video", -1, true // piece by piece
	}
	r.Dir = m.folder(r.Category)
	return r, nil
}

var rangeRE = regexp.MustCompile(`\[(\d+)-(\d+)\]`)

// Expand turns text into links: one per line, with patterns such as
// "file[001-100].zip" written out.
func Expand(text string) ([]string, error) {
	const limit = 5000
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Fields(text) {
		urls := []string{l}
		if bt.IsMagnet(l) {
			if h := bt.HashOf(l); !seen[h] {
				seen[h] = true
				out = append(out, l)
			}
			continue
		}
		if m := rangeRE.FindStringSubmatchIndex(l); m != nil {
			a, e1 := strconv.Atoi(l[m[2]:m[3]])
			b, e2 := strconv.Atoi(l[m[4]:m[5]])
			if e1 != nil || e2 != nil || b < a || b-a >= limit {
				return nil, errors.New("bad_range")
			}
			urls = urls[:0]
			for i := a; i <= b; i++ {
				urls = append(urls, l[:m[0]]+fmt.Sprintf("%0*d", m[3]-m[2], i)+l[m[1]:])
			}
		}
		for _, u := range urls {
			if _, err := checkURL(u); err == nil && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
			if len(out) > limit {
				return nil, errors.New("too_many")
			}
		}
	}
	return out, nil
}
