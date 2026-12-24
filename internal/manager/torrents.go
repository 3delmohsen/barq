package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"barq/internal/bt"
	"barq/internal/engine"
)

// LocalTorrents keeps torrents on this computer. Only tests set it.
var LocalTorrents bool

// CodeTwice: a torrent can only be downloaded once at a time.
const CodeTwice engine.Code = "bt_twice"

// Torrent is what an item stores about its torrent. The link itself is a
// magnet link in State.URLs, and State.Dir is the folder.
type Torrent struct {
	Hash  string `json:"hash"`
	Files []int  `json:"files,omitempty"` // numbers of the chosen files, empty = all
	Root  string `json:"root,omitempty"`  // file or folder in State.Dir, once it is settled
}

// TorrentInfo tells the dialog what is inside a torrent.
type TorrentInfo struct {
	Link   string    `json:"link"` // to be added with
	Folder bool      `json:"folder"`
	Files  []bt.File `json:"files"`
}

func (m *Manager) newTorrents() *bt.Engine {
	return bt.New(bt.Config{
		Dir: filepath.Join(m.dir, "torrents"), Local: LocalTorrents, Proxy: m.proxy, Upload: m.set.upload(),
		Direct: func() error {
			m.mu.Lock()
			p := m.set.Proxy
			m.mu.Unlock()
			if (p.Mode == "manual" || p.Mode == "pac") && p.URL != "" {
				return &engine.Error{Code: bt.CodeProxy, Err: errors.New("other people cannot be reached through this proxy")}
			}
			return nil
		},
	})
}

// probeTorrent finds out what a magnet link leads to.
func (m *Manager) probeTorrent(ctx context.Context, link string) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute) // the user can stop waiting
	defer cancel()
	i, err := m.bt.Find(ctx, link)
	if err != nil {
		return ProbeResult{}, err
	}
	return m.describe(i, link), nil
}

func (m *Manager) describe(i *bt.Info, link string) ProbeResult {
	r := ProbeResult{Name: i.Root(), Size: i.Size, Resumable: true, Category: CategoryOf(i.Largest(nil)), Torrent: &TorrentInfo{Link: link, Folder: i.Folder(), Files: i.Files}}
	r.Dir = m.folder(r.Category)
	return r
}

// ReadTorrent remembers the contents of a .torrent file and describes it.
func (m *Manager) ReadTorrent(b []byte) (ProbeResult, error) {
	i, err := m.bt.Load(b)
	if err != nil {
		return ProbeResult{}, err
	}
	return m.describe(i, i.Magnet), nil
}

// ReadTorrentFile does the same with a file on the disk.
func (m *Manager) ReadTorrentFile(path string) (ProbeResult, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return ProbeResult{}, &engine.Error{Code: engine.CodeFile, Err: err}
	}
	if !fi.Mode().IsRegular() || fi.Size() > bt.MaxFile {
		return ProbeResult{}, &engine.Error{Code: bt.CodeBad, Err: errors.New("not a torrent file")}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ProbeResult{}, &engine.Error{Code: engine.CodeFile, Err: err}
	}
	return m.ReadTorrent(b)
}

// isTorrentFile tells from a server's answer whether a link leads to a
// .torrent file.
func isTorrentFile(meta engine.Meta) bool {
	return meta.Size <= bt.MaxFile && (strings.HasPrefix(meta.ContentType, "application/x-bittorrent") ||
		strings.EqualFold(filepath.Ext(meta.Name), ".torrent") && !strings.HasPrefix(meta.ContentType, "text/html"))
}

// fetchTorrent reads a .torrent file from the web.
func (m *Manager) fetchTorrent(ctx context.Context, link string, h http.Header) (ProbeResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return ProbeResult{}, &engine.Error{Code: engine.CodeBadLink, Err: err}
	}
	for k, v := range h {
		req.Header[k] = v
	}
	res, err := m.client.Do(req)
	if err != nil {
		return ProbeResult{}, &engine.Error{Code: engine.CodeNetwork, Err: err}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ProbeResult{}, &engine.Error{Code: engine.CodeHTTP, Status: res.StatusCode, Err: fmt.Errorf("server answered %s", res.Status)}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, bt.MaxFile+1))
	if err != nil {
		return ProbeResult{}, &engine.Error{Code: engine.CodeNetwork, Err: err}
	}
	return m.ReadTorrent(b)
}

// addTorrent puts a magnet link in the queue.
func (m *Manager) addTorrent(r AddRequest) (AddResult, error) {
	link := strings.TrimSpace(r.URL)
	hash := bt.HashOf(link)
	if r.Dir != "" && !filepath.IsAbs(r.Dir) {
		return AddResult{}, &engine.Error{Code: engine.CodeFile, Err: errors.New("folder must be a full path")}
	}
	files := slices.Clone(r.Files)
	slices.Sort(files)
	files = slices.Compact(files)
	name := bt.NameOf(link)
	if name == "" {
		name = hash
	}
	size := int64(-1)
	cat := CategoryOf(name)
	if i := m.bt.Known(hash); i != nil {
		size, name, cat = i.SizeOf(files), i.Name, CategoryOf(i.Largest(files))
	}
	if r.Name != "" {
		name = r.Name
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.items {
		if o.Torrent == nil || o.Torrent.Hash != hash {
			continue
		}
		if o.Status != Done { // even if it is asked for again
			if r.Again {
				return AddResult{}, &engine.Error{Code: CodeTwice, Err: errors.New("this torrent is in the list and not finished")}
			}
			return AddResult{Duplicate: o.ID}, nil
		}
		if !r.Again && exists(o.Path) && slices.Equal(o.Torrent.Files, files) {
			return AddResult{Duplicate: o.ID}, nil
		}
	}
	now := time.Now()
	it := &Item{
		ID: newID(), Status: Queued, Name: engine.SafeName(name), Named: r.Name != "", Page: r.Page, Category: cat,
		Limit: max(r.Limit, 0), Added: now, Order: now.UnixNano(), Size: size,
		Torrent: &Torrent{Hash: hash, Files: files},
		State:   engine.State{URLs: []string{link}, Dir: r.Dir, Size: -1},
	}
	if r.Later {
		it.Status = Paused
	}
	m.items[it.ID] = it
	m.changed(it)
	return AddResult{ID: it.ID}, nil
}

// torrentJob prepares the download of a torrent. Caller holds m.mu.
func (m *Manager) torrentJob(it *Item, limits []*engine.Limiter) *bt.Job {
	return &bt.Job{
		Engine: m.bt, Magnet: it.State.URLs[0], Files: it.Torrent.Files, Limits: limits,
		Place: func(i *bt.Info) (string, string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			it.Category = CategoryOf(i.Largest(it.Torrent.Files))
			if it.State.Dir == "" {
				it.State.Dir = m.folderLocked(it.Category)
			}
			if it.Torrent.Root == "" {
				root := i.Root()
				if it.Named {
					root = it.Name
				}
				it.Torrent.Root = m.freeRoot(it.State.Dir, root, i.Folder())
			}
			it.Name, it.Size, it.State.Started = it.Torrent.Root, i.SizeOf(it.Torrent.Files), true
			m.changed(it)
			return it.State.Dir, it.Torrent.Root
		},
	}
}

// freeRoot finds a name that is not in use. Caller holds m.mu.
func (m *Manager) freeRoot(dir, root string, folder bool) string {
	ext := ""
	if !folder {
		ext = filepath.Ext(root)
	}
	base, name := strings.TrimSuffix(root, ext), root
	taken := func() bool {
		for _, o := range m.items {
			if o.Torrent != nil && o.Status != Done && strings.EqualFold(o.State.Dir, dir) && strings.EqualFold(o.Torrent.Root, name) {
				return true
			}
		}
		return bt.Taken(dir, name)
	}
	for n := 2; taken(); n++ {
		name = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	return name
}

// eraseTorrent deletes the unfinished files of a torrent.
func (m *Manager) eraseTorrent(it *Item) {
	if it.Status != Done && it.Torrent.Root != "" {
		m.bt.Erase(it.Torrent.Hash, it.State.Dir, it.Torrent.Root)
	}
}

// torrentUsed reports whether another item has this torrent, also a removed
// one that can still come back. Caller must not hold m.mu.
func (m *Manager) torrentUsed(hash string, except *Item) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	same := func(o *Item) bool { return o != except && o.Torrent != nil && o.Torrent.Hash == hash }
	for _, o := range m.items {
		if same(o) {
			return true
		}
	}
	for _, t := range m.trash {
		if same(t.item) {
			return true
		}
	}
	return false
}

// hostOf is what the list says about a link. A magnet link has no host.
func hostOf(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	if u.Scheme == "magnet" {
		return "torrent"
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}
