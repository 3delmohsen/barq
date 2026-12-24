package bt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"

	"barq/internal/engine"
)

// Job downloads one torrent.
type Job struct {
	Engine *Engine
	Magnet string
	Files  []int // numbers of the chosen files, empty = all
	Limits []*engine.Limiter
	// Place is called once the contents are known. It decides the folder and
	// the name of the file or folder in it.
	Place func(*Info) (dir, root string)

	info  atomic.Pointer[Info]
	mu    sync.Mutex
	snap  Progress
	last  int64
	at    time.Time
	upAt  int64
	quiet time.Time
}

// Progress of a job.
type Progress struct {
	Asking   bool // the contents are not known yet
	Checking bool // looking at what is on the disk already
	Bytes    int64
	Size     int64
	Speed    float64
	Up       float64 // speed of what is given to others
	Peers    int     // people we exchange data with
	Seeds    int     // those of them who have everything
	Segs     []engine.Conn
}

func (j *Job) Progress() Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.snap
}

// quietTime is how long a torrent may give nothing before it makes room for
// others in the queue. It is tried again later.
var quietTime = 5 * time.Minute

// Run returns the path of the finished file or folder. It can be called again
// to go on after an interruption.
func (j *Job) Run(ctx context.Context) (string, error) {
	hash := HashOf(j.Magnet)
	i := j.Engine.Known(hash)
	if i == nil {
		j.set(func(p *Progress) { p.Asking, p.Size = true, -1 })
		ask, cancel := context.WithTimeout(ctx, quietTime)
		defer cancel()
		var err error
		if i, err = j.Engine.Find(ask, j.Magnet); err != nil {
			return "", err
		}
	}
	j.info.Store(i)
	files, err := i.chosen(j.Files)
	if err != nil {
		return "", err
	}
	dir, root := j.Place(i)
	size := i.SizeOf(j.Files)
	j.set(func(p *Progress) { p.Asking, p.Size, p.Checking = false, size, true })
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", engine.FileError(err)
	}
	if !Taken(dir, root) {
		j.Engine.ForgetPieces(hash) // whatever is remembered is about other files
	}
	t, err := j.Engine.add(hash, j.Magnet, i)
	if err != nil {
		return "", err
	}
	defer j.Engine.release()
	stop, cancel := context.WithCancelCause(ctx)
	defer t.Drop()
	defer cancel(nil) // first, so that no write is waiting for a limit
	t.SetOnWriteChunkError(func(err error) { cancel(engine.FileError(err)) })

	places := i.places(root)
	byPath := map[string]string{}
	for n, f := range i.Files {
		byPath[f.Path] = places[n]
	}
	quiet := slog.New(slog.DiscardHandler)
	disk := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: dir, PieceCompletion: j.Engine.pieces(), Logger: quiet, KeepFileModes: true,
		// Files are mapped into memory otherwise, and a full disk or another
		// program that shortens the file would end this program.
		DisableMmap:  true,
		UsePartFiles: g.Some(true),
		FilePathMaker: func(o storage.FilePathMakerOpts) string {
			p := strings.Join(o.File.BestPath(), "/")
			if p == "" {
				p = i.Name
			}
			return byPath[p]
		},
	})
	if err := t.OpenStorage(stop, &throttle{disk, stop, j}); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", engine.FileError(err)
	}
	left := size - j.have(t, files)
	if free, err := engine.FreeSpace(dir); err == nil && free < left {
		return "", &engine.Error{Code: engine.CodeDiskFull, Err: fmt.Errorf("need %d bytes, %d free", left, free)}
	}
	for _, n := range files {
		t.Files()[n].Download()
	}

	j.quiet = time.Now()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for !j.look(t, files) {
		if time.Since(j.quiet) > quietTime {
			return "", &engine.Error{Code: engine.CodeNetwork, Err: errors.New("nobody gives anything at the moment")}
		}
		select {
		case <-tick.C:
		case <-stop.Done():
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", context.Cause(stop)
		case <-t.Closed():
			return "", &engine.Error{Code: engine.CodeNetwork, Err: errors.New("the torrent was closed")}
		}
	}
	cancel(nil)
	t.Drop() // lets go of the files

	path := filepath.Join(dir, root)
	want := map[int]bool{}
	for _, n := range files {
		want[n] = true
		p := filepath.Join(dir, places[n])
		if fi, err := os.Stat(p); err != nil || fi.Size() != i.Files[n].Size {
			j.Engine.ForgetPieces(hash) // look at the disk again next time
			return "", &engine.Error{Code: engine.CodeFile, Err: fmt.Errorf("%s is not complete on the disk", places[n])}
		}
		engine.MarkFromInternet(p)
	}
	// Pieces at the edges also hold bits of files that were not wanted.
	i.sweep(dir, root, func(n int) bool { return !want[n] })
	j.Engine.ForgetPieces(hash)
	return path, nil
}

// chosen checks the numbers and leaves out what has no content.
func (i *Info) chosen(pick []int) ([]int, error) {
	var out []int
	if len(pick) == 0 {
		for n := range i.Files {
			pick = append(pick, n)
		}
	}
	for _, n := range pick {
		if n < 0 || n >= len(i.Files) {
			return nil, bad(errors.New("no such file in this torrent"))
		}
		if i.Files[n].Size > 0 {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, bad(errors.New("nothing was chosen"))
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (e *Engine) pieces() storage.PieceCompletion {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.done
}

func (j *Job) set(f func(*Progress)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(&j.snap)
}

func (j *Job) have(t *torrent.Torrent, files []int) int64 {
	var n int64
	all := t.Files()
	for _, k := range files {
		n += all[k].BytesCompleted()
	}
	return n
}

// look updates the progress and reports whether everything has arrived and
// has been checked.
func (j *Job) look(t *torrent.Torrent, files []int) bool {
	stats := t.Stats()
	got, up := stats.BytesReadUsefulData.Int64(), stats.BytesWrittenData.Int64()
	bytes := j.have(t, files)
	runs := t.PieceStateRuns()
	complete, checking := j.state(t, files, runs)
	segs := j.segs(t, files, runs)
	now := time.Now()
	j.mu.Lock()
	defer j.mu.Unlock()
	if dt := now.Sub(j.at).Seconds(); !j.at.IsZero() && dt > 0 {
		j.snap.Speed += 0.25 * (float64(got-j.last)/dt - j.snap.Speed)
		j.snap.Up += 0.25 * (float64(up-j.upAt)/dt - j.snap.Up)
	}
	if got > j.last || checking {
		j.quiet = now
	}
	j.last, j.upAt, j.at = got, up, now
	j.snap.Bytes, j.snap.Peers, j.snap.Seeds, j.snap.Checking, j.snap.Segs = bytes, stats.ActivePeers, stats.ConnectedSeeders, checking && stats.ActivePeers == 0, segs
	return complete
}

// state goes through the pieces of the chosen files.
func (j *Job) state(t *torrent.Torrent, files []int, runs torrent.PieceStateRuns) (complete, checking bool) {
	complete = true
	all := t.Files()
	at, k := 0, 0
	for _, r := range runs {
		end := at + r.Length
		if r.Hashing || r.QueuedForHash || r.Marking {
			checking = true
		}
		if !(r.Ok && r.Complete) {
			for k < len(files) && all[files[k]].EndPieceIndex() <= at {
				k++
			}
			for x := k; x < len(files) && all[files[x]].BeginPieceIndex() < end; x++ {
				if all[files[x]].EndPieceIndex() > at {
					complete = false
				}
			}
		}
		at = end
	}
	return complete, checking
}

// segs draws the torrent as at most 64 stretches. Pieces arrive in any order,
// so each stretch only shows how full it is.
func (j *Job) segs(t *torrent.Torrent, files []int, runs torrent.PieceStateRuns) []engine.Conn {
	const most = 64
	size := j.snapSize()
	n := t.NumPieces()
	if n == 0 || size <= 0 {
		return nil
	}
	wanted := make([]bool, n)
	count := 0
	all := t.Files()
	for _, f := range files {
		for p := all[f].BeginPieceIndex(); p < all[f].EndPieceIndex(); p++ {
			if !wanted[p] {
				wanted[p] = true
				count++
			}
		}
	}
	parts := min(most, count)
	full, busy, total := make([]int, parts), make([]bool, parts), make([]int, parts)
	at, seen := 0, 0
	for _, r := range runs {
		for p := at; p < at+r.Length; p++ {
			if !wanted[p] {
				continue
			}
			b := seen * parts / count
			seen++
			total[b]++
			if r.Ok && r.Complete {
				full[b]++
			} else if r.Partial {
				busy[b] = true
			}
		}
		at += r.Length
	}
	out := make([]engine.Conn, parts)
	for b := range out {
		s, e := size*int64(b)/int64(parts), size*int64(b+1)/int64(parts)
		out[b] = engine.Conn{Start: s, Pos: s + (e-s)*int64(full[b])/int64(total[b]), End: e, Live: busy[b]}
	}
	return out
}

func (j *Job) snapSize() int64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.snap.Size
}

// throttle makes every write wait for the speed limits, which in turn slows
// down the people who send. So all downloads share one limit exactly.
type throttle struct {
	storage.ClientImpl
	ctx context.Context
	j   *Job
}

func (s *throttle) OpenTorrent(ctx context.Context, info *metainfo.Info, hash metainfo.Hash) (storage.TorrentImpl, error) {
	t, err := s.ClientImpl.OpenTorrent(ctx, info, hash)
	if err != nil {
		return t, err
	}
	piece := t.Piece
	t.Piece = func(p metainfo.Piece) storage.PieceImpl {
		in := piece(p)
		if w, ok := in.(pieceWriter); ok {
			return slowPiece{w, s}
		}
		return in
	}
	return t, nil
}

type pieceWriter interface {
	storage.PieceImpl
	io.WriterTo
}

type slowPiece struct {
	pieceWriter
	s *throttle
}

func (p slowPiece) WriteAt(b []byte, off int64) (int, error) {
	for _, l := range p.s.j.Limits {
		if l.Rate() > 0 {
			l.Wait(p.s.ctx, len(b))
		}
	}
	return p.pieceWriter.WriteAt(b, off)
}
