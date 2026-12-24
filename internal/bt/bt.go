// Package bt downloads torrents. The protocol itself is done by the
// anacrolix/torrent library; this package decides about files, names, limits
// and when the network is used at all.
package bt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"barq/internal/engine"
)

const (
	CodeNobody engine.Code = "bt_nobody" // nobody who has it could be reached
	CodeProxy  engine.Code = "bt_proxy"  // the user wants everything to go through a proxy
	CodeBad    engine.Code = "bt_bad"    // not a torrent
)

// MaxFile is the largest .torrent file we read.
const MaxFile = 16 << 20

// Config describes how the network may be used.
type Config struct {
	Dir   string // for .torrent files and the list of finished pieces
	Local bool   // stay on this computer, for tests
	Proxy func(*http.Request) (*url.URL, error)
	// Direct returns an error when other computers may not be contacted
	// directly. Peers cannot be reached through an ordinary web proxy.
	Direct func() error
	Upload int64 // bytes per second given to others while downloading, 0 = nothing
}

// Engine is the connection to the torrent network. It is open only while
// something uses it.
type Engine struct {
	cfg    Config
	mu     sync.Mutex
	client *torrent.Client
	done   storage.PieceCompletion
	users  int
	idle   *time.Timer
	parked map[string]*parked
	up     *rate.Limiter
	closed bool
	nodes  []dht.Addr // of tests: where to start asking for people
}

// parked is a torrent whose contents were just shown to the user. Keeping it
// for a while saves looking for the same people again.
type parked struct {
	t     *torrent.Torrent
	timer *time.Timer
}

const (
	parkTime = 2 * time.Minute
	idleTime = 30 * time.Second
	block    = 16 << 10 // torrents move data in blocks of this size
)

func New(cfg Config) *Engine {
	e := &Engine{cfg: cfg, parked: map[string]*parked{}, up: rate.NewLimiter(rate.Inf, 0)}
	e.SetUpload(cfg.Upload)
	return e
}

// SetUpload changes how much is given to others.
func (e *Engine) SetUpload(bps int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Upload = max(bps, 0)
	r := max(bps, block)
	e.up.SetBurst(int(max(r/2, 4*block)))
	e.up.SetLimit(rate.Limit(r))
	if e.client != nil {
		for _, t := range e.client.Torrents() {
			allow(t, bps > 0)
		}
	}
}

func allow(t *torrent.Torrent, upload bool) {
	if upload {
		t.AllowDataUpload()
	} else {
		t.DisallowDataUpload()
	}
}

// acquire opens the network if needed. Every call needs a release.
func (e *Engine) acquire() (*torrent.Client, storage.PieceCompletion, error) {
	if e.cfg.Direct != nil {
		if err := e.cfg.Direct(); err != nil {
			return nil, nil, err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, nil, context.Canceled
	}
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	if e.client == nil {
		done, err := storage.NewBoltPieceCompletion(e.cfg.Dir)
		if err != nil {
			return nil, nil, &engine.Error{Code: engine.CodeFile, Err: err}
		}
		c := torrent.NewDefaultClientConfig()
		quiet := slog.New(slog.DiscardHandler)
		c.Slogger = quiet
		c.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: e.cfg.Dir, PieceCompletion: done, Logger: quiet})
		c.ListenPort = 0                 // any free one
		c.NoDefaultPortForwarding = true // do not change the settings of the router
		c.DisableWebtorrent = true
		c.UploadRateLimiter = e.up
		c.HTTPProxy = e.cfg.Proxy
		c.EstablishedConnsPerTorrent = 80
		c.MaxUnverifiedBytes = 32 << 20 // so much has to be fetched again after a pause, at most
		// The library's uTP connections stand still for good when we take data
		// more slowly than it arrives, as with a speed limit. TCP is fine.
		c.DisableUTP = true
		if e.cfg.Local {
			c.ListenHost = torrent.LoopbackListenHost
			c.NoDHT = e.nodes == nil
			c.DhtStartingNodes = func(string) dht.StartingNodesGetter { return func() ([]dht.Addr, error) { return e.nodes, nil } }
		}
		if e.client, err = torrent.NewClient(c); err != nil {
			_ = done.Close()
			return nil, nil, &engine.Error{Code: engine.CodeNetwork, Err: err}
		}
		e.done = done
	}
	e.users++
	return e.client, e.done, nil
}

func (e *Engine) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.users--; e.users > 0 || e.closed {
		return
	}
	e.idle = time.AfterFunc(idleTime, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.users == 0 {
			e.shut()
		}
	})
}

func (e *Engine) shut() {
	if e.client != nil {
		e.client.Close()
		_ = e.done.Close()
		e.client, e.done = nil, nil
	}
}

// Open reports whether the network is in use.
func (e *Engine) Open() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client != nil
}

// Close ends everything. Running jobs must have been stopped before.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.idle != nil {
		e.idle.Stop()
	}
	for _, p := range e.parked {
		p.timer.Stop()
	}
	e.shut()
}

// ---- what is inside ---------------------------------------------------------

// File is one file of a torrent.
type File struct {
	Path string `json:"path"` // with "/" between folders
	Size int64  `json:"size"`
}

// Info is what a torrent holds.
type Info struct {
	Hash   string
	Name   string
	Magnet string
	Size   int64
	Files  []File

	meta *metainfo.MetaInfo
	info *metainfo.Info
}

// IsMagnet reports whether a text is a magnet link to a torrent.
func IsMagnet(s string) bool { return HashOf(s) != "" }

// HashOf returns the name a magnet link gives its content, or "".
func HashOf(link string) string {
	if len(link) > 32<<10 || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(link)), "magnet:?") {
		return ""
	}
	spec, err := torrent.TorrentSpecFromMagnetUri(strings.TrimSpace(link))
	if err != nil {
		return ""
	}
	return hashOf(spec)
}

func hashOf(s *torrent.TorrentSpec) string {
	if s.InfoHash == (metainfo.Hash{}) {
		if !s.InfoHashV2.Ok {
			return ""
		}
		return s.InfoHashV2.Value.ToShort().HexString()
	}
	return s.InfoHash.HexString()
}

// NameOf returns the name written in a magnet link.
func NameOf(link string) string {
	if u, err := url.Parse(link); err == nil {
		return strings.TrimSpace(u.Query().Get("dn"))
	}
	return ""
}

func bad(err error) error { return &engine.Error{Code: CodeBad, Err: err} }

// Read understands the contents of a .torrent file.
func Read(b []byte) (i *Info, err error) {
	defer func() {
		if r := recover(); r != nil { // the file comes from strangers
			i, err = nil, bad(fmt.Errorf("damaged torrent: %v", r))
		}
	}()
	mi, err := metainfo.Load(bytes.NewReader(b))
	if err != nil {
		return nil, bad(err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		return nil, bad(err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return nil, bad(err)
	}
	i = &Info{Hash: hashOf(spec), Name: info.BestName(), meta: mi, info: &info}
	if i.Hash == "" || info.PieceLength <= 0 {
		return nil, bad(errors.New("the torrent is incomplete"))
	}
	for _, f := range info.UpvertedFiles() {
		if f.Length < 0 || i.Size+f.Length < 0 {
			return nil, bad(errors.New("impossible size"))
		}
		p := strings.Join(f.BestPath(), "/")
		if p == "" {
			p = i.Name
		}
		size := f.Length
		if strings.Contains(f.Attr, "p") {
			size = 0 // filler between files, never stored
		}
		i.Files = append(i.Files, File{p, size})
		i.Size += size
	}
	if len(i.Files) == 0 || i.Size == 0 {
		return nil, bad(errors.New("the torrent is empty"))
	}
	link := "magnet:?xt=urn:btih:" + i.Hash
	if i.Name != "" {
		link += "&dn=" + url.QueryEscape(i.Name)
	}
	i.Magnet = link
	return i, nil
}

func (e *Engine) file(hash string) string {
	return filepath.Join(e.cfg.Dir, hash+".torrent")
}

// Load reads a .torrent file and remembers it, so that its magnet link is
// enough from then on.
func (e *Engine) Load(b []byte) (*Info, error) {
	i, err := Read(b)
	if err != nil {
		return nil, err
	}
	return i, e.keep(i.Hash, b)
}

func (e *Engine) keep(hash string, b []byte) error {
	if err := os.MkdirAll(e.cfg.Dir, 0o700); err != nil {
		return &engine.Error{Code: engine.CodeFile, Err: err}
	}
	tmp := e.file(hash) + ".tmp"
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, e.file(hash))
	}
	if err != nil {
		return &engine.Error{Code: engine.CodeFile, Err: err}
	}
	return nil
}

// Known returns a torrent whose contents are already on this computer.
func (e *Engine) Known(hash string) *Info {
	if _, err := hex.DecodeString(hash); err != nil || hash == "" {
		return nil
	}
	b, err := os.ReadFile(e.file(hash))
	if err != nil {
		return nil
	}
	i, err := Read(b)
	if err != nil || i.Hash != hash {
		return nil
	}
	return i
}

// Prune deletes remembered torrents that no download uses.
func (e *Engine) Prune(used func(hash string) bool) {
	files, _ := filepath.Glob(filepath.Join(e.cfg.Dir, "*.torrent"))
	for _, f := range files {
		fi, err := os.Stat(f)
		if err == nil && time.Since(fi.ModTime()) > 24*time.Hour && !used(strings.TrimSuffix(filepath.Base(f), ".torrent")) {
			_ = os.Remove(f)
		}
	}
}

// Find tells what a magnet link leads to. Other people who have it are asked,
// which takes from a second to forever.
func (e *Engine) Find(ctx context.Context, link string) (*Info, error) {
	hash := HashOf(link)
	if hash == "" {
		return nil, &engine.Error{Code: engine.CodeBadLink, Err: errors.New("not a magnet link")}
	}
	if i := e.Known(hash); i != nil {
		return i, nil
	}
	t, err := e.add(hash, link, nil)
	if err != nil {
		return nil, err
	}
	defer e.release()
	select {
	case <-t.GotInfo():
	case <-t.Closed():
		return nil, context.Canceled
	case <-ctx.Done():
		if ctx.Err() == context.DeadlineExceeded {
			e.park(hash, t) // the user may try again at once
			return nil, &engine.Error{Code: CodeNobody, Err: errors.New("nobody answered")}
		}
		t.Drop()
		return nil, ctx.Err()
	}
	var b bytes.Buffer
	mi := t.Metainfo()
	if err := mi.Write(&b); err != nil {
		t.Drop()
		return nil, bad(err)
	}
	i, err := e.Load(b.Bytes())
	if err != nil {
		t.Drop()
		return nil, err
	}
	e.park(hash, t)
	return i, nil
}

// add joins a torrent without touching the disk. After success the caller has
// to release the engine.
func (e *Engine) add(hash, link string, known *Info) (*torrent.Torrent, error) {
	c, _, err := e.acquire()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if p := e.parked[hash]; p != nil {
		p.timer.Stop()
		delete(e.parked, hash)
		e.users-- // acquire has counted us already
		select {
		case <-p.t.Closed():
		default:
			if known == nil || p.t.Info() != nil {
				e.mu.Unlock()
				return p.t, nil
			}
			p.t.Drop()
		}
	}
	upload := e.cfg.Upload > 0
	e.mu.Unlock()
	var spec *torrent.TorrentSpec
	if known != nil {
		spec, err = torrent.TorrentSpecFromMetaInfoErr(known.meta)
	} else {
		spec, err = torrent.TorrentSpecFromMagnetUri(strings.TrimSpace(link))
	}
	if err != nil {
		e.release()
		return nil, bad(err)
	}
	if known != nil && link != "" { // the link may know more places to ask
		if m, err := torrent.TorrentSpecFromMagnetUri(link); err == nil && hashOf(m) == hash {
			spec.Trackers = append(spec.Trackers, m.Trackers...)
			spec.PeerAddrs = m.PeerAddrs
			spec.Webseeds = append(spec.Webseeds, m.Webseeds...)
		}
	}
	spec.DeferStorageOpen = true
	spec.DisallowDataUpload = !upload
	t, fresh, err := c.AddTorrentSpec(spec)
	if err != nil {
		e.release()
		return nil, bad(err)
	}
	if !fresh {
		e.release()
		return nil, &engine.Error{Code: engine.CodeFile, Err: errors.New("this torrent is already being downloaded")}
	}
	return t, nil
}

func (e *Engine) park(hash string, t *torrent.Torrent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.client == nil {
		return
	}
	e.users++ // the network stays open for it
	p := &parked{t: t}
	p.timer = time.AfterFunc(parkTime, func() { e.unpark(hash, p) })
	e.parked[hash] = p
}

func (e *Engine) unpark(hash string, p *parked) {
	e.mu.Lock()
	mine := e.parked[hash] == p
	if mine {
		delete(e.parked, hash)
	}
	e.mu.Unlock()
	if mine {
		p.t.Drop()
		e.release()
	}
}

// ---- names on the disk --------------------------------------------------------

// places gives every file its path below the download folder. Names come from
// strangers, so each part is made safe, and root is chosen by us.
func (i *Info) places(root string) []string {
	out := make([]string, len(i.Files))
	if !i.info.IsDir() {
		out[0] = root
		return out
	}
	used := map[string]bool{}
	for n, f := range i.Files {
		parts := strings.Split(f.Path, "/")
		for k, p := range parts {
			parts[k] = engine.SafeName(p)
		}
		p := filepath.Join(append([]string{root}, parts...)...)
		ext := filepath.Ext(p)
		for try, stem := 2, strings.TrimSuffix(p, ext); used[strings.ToLower(p)] && i.Files[n].Size > 0; try++ {
			p = fmt.Sprintf("%s (%d)%s", stem, try, ext)
		}
		used[strings.ToLower(p)] = true
		out[n] = p
	}
	return out
}

// Root suggests the name of the file or folder that will hold everything.
func (i *Info) Root() string {
	name := i.Name
	if name == "" {
		name = i.Hash
	}
	return engine.SafeName(name)
}

// Folder reports whether the torrent becomes a folder.
func (i *Info) Folder() bool { return i.info.IsDir() }

// Largest returns the path of the biggest chosen file, which tells best what
// a torrent is about.
func (i *Info) Largest(chosen []int) string {
	list, err := i.chosen(chosen)
	if err != nil {
		return ""
	}
	return i.Files[slices.MaxFunc(list, func(a, b int) int { return cmp.Compare(i.Files[a].Size, i.Files[b].Size) })].Path
}

// SizeOf adds up the chosen files.
func (i *Info) SizeOf(chosen []int) int64 {
	pick := map[int]bool{}
	for _, n := range chosen {
		pick[n] = true
	}
	var sum int64
	for n, f := range i.Files {
		if len(chosen) == 0 || pick[n] {
			sum += f.Size
		}
	}
	return sum
}

// Taken reports whether something with this name is already in the folder.
func Taken(dir, root string) bool {
	for _, p := range []string{root, root + ".part"} {
		if _, err := os.Lstat(filepath.Join(dir, p)); err == nil {
			return true
		}
	}
	return false
}

// Erase deletes what an unfinished download has written, and nothing else:
// only files that belong to the torrent, then the folders that are empty.
func (e *Engine) Erase(hash, dir, root string) {
	i := e.Known(hash)
	if i == nil || dir == "" || root == "" {
		return
	}
	i.sweep(dir, root, func(int) bool { return true })
}

// sweep removes the files for which gone returns true, and empty folders.
func (i *Info) sweep(dir, root string, gone func(n int) bool) {
	dirs := map[string]bool{}
	for n, p := range i.places(root) {
		full := filepath.Join(dir, p)
		_ = os.Remove(full + ".part")
		if gone(n) {
			_ = os.Remove(full)
		}
		for d := filepath.Dir(p); d != "." && len(d) >= len(root); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	if !i.Folder() {
		return
	}
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		list = append(list, d)
	}
	slices.SortFunc(list, func(a, b string) int { return len(b) - len(a) }) // inner ones first
	for _, d := range list {
		_ = os.Remove(filepath.Join(dir, d)) // fails while something is inside
	}
}

// Forget drops everything remembered about a torrent.
func (e *Engine) Forget(hash string) {
	e.ForgetPieces(hash)
	_ = os.Remove(e.file(hash))
}

// ForgetPieces makes the next download of a torrent begin from zero.
func (e *Engine) ForgetPieces(hash string) {
	var h metainfo.Hash
	if h.FromHexString(hash) != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	done := e.done
	if done == nil {
		if _, err := os.Stat(e.cfg.Dir); err != nil {
			return
		}
		var err error
		if done, err = storage.NewBoltPieceCompletion(e.cfg.Dir); err != nil {
			return
		}
		defer done.Close()
	}
	if d, ok := done.(storage.PieceCompletionTorrentDeleter); ok {
		_ = d.DeleteTorrent(h)
	}
}
