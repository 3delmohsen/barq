package hls

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"barq/internal/engine"
)

const (
	maxPlaylist = 16 << 20
	maxKey      = 1 << 10
	tries       = 6
	halfExt     = ".half" // the beginning of a large piece
)

type Job struct {
	Client  *http.Client
	Headers http.Header
	URL     string // media playlist of the chosen quality
	Audio   string // optional separate audio playlist
	Video   *Track // instead of URL and Audio; nil for sound only
	Sound   *Track // optional separate sound, or the only track
	Ext     string // wanted file type, ".mp4" if empty
	Dir     string
	Name    string // without extension
	Conns   int
	Limits  []*engine.Limiter
	FFmpeg  string // path, empty if not available

	bytes   atomic.Int64
	done    atomic.Int64
	total   atomic.Int64
	active  atomic.Int64
	muxing  atomic.Bool
	size    atomic.Int64 // exact size of everything, 0 when unknown
	speedMu sync.Mutex
	last    int64
	lastAt  time.Time
	speed   float64
}

type Progress struct {
	Parts, Total int64
	Bytes        int64
	Size         int64 // 0 when unknown
	Speed        float64
	Conns        int64
	Muxing       bool
}

func (j *Job) Progress() Progress {
	j.speedMu.Lock()
	defer j.speedMu.Unlock()
	now, b := time.Now(), j.bytes.Load()
	if dt := now.Sub(j.lastAt).Seconds(); dt >= 0.2 {
		if !j.lastAt.IsZero() {
			j.speed += 0.3 * (float64(b-j.last)/dt - j.speed)
		}
		j.last, j.lastAt = b, now
	}
	return Progress{j.done.Load(), j.total.Load(), b, j.size.Load(), j.speed, j.active.Load(), j.muxing.Load()}
}

func get(ctx context.Context, c *http.Client, raw string, hdr http.Header, r *byteRange) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header[http.CanonicalHeaderKey(k)] = v
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", engine.DefaultUserAgent)
	}
	if r != nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r.off, r.off+r.n-1))
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return nil, engine.Refused(resp)
	}
	return resp, nil
}

func (j *Job) headersFor(raw string) http.Header {
	a, e1 := url.Parse(j.URL)
	b, e2 := url.Parse(raw)
	if e1 == nil && e2 == nil && a.Host == b.Host && a.Scheme == b.Scheme {
		return j.Headers
	}
	h := j.Headers.Clone() // logins stay with the site they belong to
	h.Del("Cookie")
	h.Del("Authorization")
	return h
}

func text(ctx context.Context, c *http.Client, raw string, hdr http.Header) (string, *url.URL, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := get(ctx, c, raw, hdr, nil)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist))
	return string(b), resp.Request.URL, err
}

// Inspect lists the available qualities. A plain media playlist gives one.
func Inspect(ctx context.Context, c *http.Client, raw string, hdr http.Header) ([]Variant, error) {
	body, base, err := text(ctx, c, raw, hdr)
	if err != nil {
		return nil, err
	}
	if isDASH(body) {
		ts, err := parseMPD(body, base)
		if err != nil {
			return nil, wrap(err)
		}
		return variants(ts, raw), nil
	}
	vs, err := parseMaster(body, base)
	if err != nil || len(vs) > 0 {
		return vs, err
	}
	m, err := parseMedia(body, base)
	if err != nil {
		return nil, wrap(err)
	}
	if !m.ended {
		return nil, wrap(ErrLive)
	}
	return []Variant{{URL: raw}}, nil
}

func wrap(err error) error {
	switch {
	case errors.Is(err, ErrProtected):
		return &engine.Error{Code: engine.CodeProtected, Err: err}
	case errors.Is(err, ErrLive):
		return &engine.Error{Code: engine.CodeLive, Err: err}
	}
	return err
}

// WorkDir is where finished pieces wait until the video is assembled.
func (j *Job) WorkDir() string { return filepath.Join(j.Dir, j.Name+engine.PartSuffix+"-parts") }

func (j *Job) Run(ctx context.Context) (string, error) {
	j.Name = engine.SafeName(j.Name)
	if err := os.MkdirAll(j.WorkDir(), 0o755); err != nil {
		return "", &engine.Error{Code: engine.CodeFile, Err: err}
	}
	video, audio, err := j.tracks(ctx)
	if err != nil {
		return "", wrap(err)
	}
	if video.size > 0 && (audio == nil || audio.size > 0) {
		j.size.Store(video.size)
		if audio != nil {
			j.size.Add(audio.size)
		}
	}
	jobs := pieces("v", video)
	if audio != nil {
		jobs = append(jobs, pieces("a", audio)...)
	}
	j.total.Store(int64(len(jobs)))
	if err := j.fetchAll(ctx, jobs); err != nil {
		return "", err
	}
	j.muxing.Store(true)
	defer j.muxing.Store(false)
	path, err := j.assemble(ctx, video, audio)
	if err != nil {
		return "", err
	}
	engine.MarkFromInternet(path)
	return path, os.RemoveAll(j.WorkDir())
}

func (j *Job) tracks(ctx context.Context) (video, audio *media, err error) {
	switch {
	case j.Video != nil:
		if video, err = j.open(ctx, j.Video, "v"); err == nil && j.Sound != nil {
			audio, err = j.open(ctx, j.Sound, "a")
		}
	case j.Sound != nil:
		video, err = j.open(ctx, j.Sound, "v")
	default:
		if video, err = j.playlist(ctx, j.URL, j.headersFor); err == nil && j.Audio != "" {
			audio, err = j.playlist(ctx, j.Audio, j.headersFor)
		}
	}
	return video, audio, err
}

func (j *Job) playlist(ctx context.Context, raw string, hdr func(string) http.Header) (*media, error) {
	body, base, err := text(ctx, j.Client, raw, hdr(raw))
	if err != nil {
		return nil, err
	}
	if isDASH(body) {
		ts, err := parseMPD(body, base)
		if err != nil {
			return nil, err
		}
		t, err := pickTrack(ts, raw)
		if err != nil {
			return nil, err
		}
		m, err := t.media(ctx, j.Client, hdr)
		if err == nil {
			m.hdr = hdr
		}
		return m, err
	}
	m, err := parseMedia(body, base)
	if err != nil {
		return nil, err
	}
	m.hdr = hdr
	if !m.ended {
		err = ErrLive
	}
	return m, err
}

type piece struct {
	file string
	part part
	hdr  func(address string) http.Header
}

func pieces(prefix string, m *media) []piece {
	var out []piece
	if m.init != nil {
		out = append(out, piece{prefix + "-init", *m.init, m.hdr})
	}
	for i, p := range m.parts {
		out = append(out, piece{fmt.Sprintf("%s-%06d", prefix, i), p, m.hdr})
	}
	return out
}

func (j *Job) fetchAll(ctx context.Context, jobs []piece) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	n := j.Conns
	if n <= 0 {
		n = 12
	}
	keys := &keyCache{job: j, m: map[string]*keyEntry{}}
	ch := make(chan piece)
	var wg sync.WaitGroup
	for range min(n, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range ch {
				if err := j.fetchOne(ctx, keys, p); err != nil {
					cancel(err)
					return
				}
				j.done.Add(1)
			}
		}()
	}
feed:
	for _, p := range jobs {
		if fi, err := os.Stat(filepath.Join(j.WorkDir(), p.file)); err == nil {
			j.bytes.Add(fi.Size()) // finished in an earlier run
			j.done.Add(1)
			continue
		}
		select {
		case ch <- p:
		case <-ctx.Done():
			break feed
		}
	}
	close(ch)
	wg.Wait()
	return context.Cause(ctx)
}

func (j *Job) fetchOne(ctx context.Context, keys *keyCache, p piece) error {
	var err error
	for try := range tries {
		if try > 0 {
			select {
			case <-time.After(time.Duration(300<<try) * time.Millisecond):
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = j.tryOne(ctx, keys, p); err == nil {
			return nil
		}
		switch c := engine.CodeOf(err); {
		case c == engine.CodeFile, c == engine.CodeDiskFull, c == engine.CodeProtected, c == engine.CodeLogin:
			return err
		case c == engine.CodeLinkExpired && try >= 1:
			return err // asking again will not bring the piece back
		}
	}
	var e *engine.Error
	if errors.As(err, &e) {
		return err
	}
	return &engine.Error{Code: engine.CodeNetwork, Err: err}
}

func (j *Job) tryOne(ctx context.Context, keys *keyCache, p piece) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(30*time.Second, cancel)
	defer stall.Stop()
	j.active.Add(1)
	defer j.active.Add(-1)

	dst := filepath.Join(j.WorkDir(), p.file)
	want, whole := p.part.rng, ctx
	var body []byte
	if p.part.exact {
		// Our own pieces are large, so an interrupted one goes on where it was.
		body = make([]byte, 0, want.n)
		if half, err := os.ReadFile(dst + halfExt); err == nil && int64(len(half)) < want.n {
			body = append(body, half...)
			want = &byteRange{want.off + int64(len(half)), want.n - int64(len(half))}
			j.bytes.Add(int64(len(half)))
		}
	}
	// failed keeps what has arrived of a large piece.
	failed := func(err error) error {
		if p.part.exact && int64(len(body)) < p.part.rng.n && len(body) > 0 {
			_ = os.WriteFile(dst+halfExt, body, 0o644)
		}
		if !p.part.exact || whole.Err() == nil {
			j.bytes.Add(-int64(len(body)))
		}
		return err
	}

	resp, err := get(ctx, j.Client, p.part.uri, p.hdr(p.part.uri), want)
	if err != nil {
		return failed(err)
	}
	defer resp.Body.Close()
	if want != nil && resp.StatusCode != http.StatusPartialContent {
		return failed(errors.New("server ignored the byte range"))
	}
	if p.part.exact && !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", want.off)) {
		return failed(errors.New("server sent another part of the file"))
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		stall.Reset(30 * time.Second)
		body = append(body, buf[:n]...)
		j.bytes.Add(int64(n))
		for _, l := range j.Limits {
			if l.Rate() > 0 {
				l.Wait(ctx, n)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return failed(rerr)
		}
	}
	if p.part.exact && int64(len(body)) != p.part.rng.n {
		return failed(fmt.Errorf("got %d of %d bytes", len(body), p.part.rng.n))
	}
	if p.part.key != nil {
		if body, err = keys.decrypt(ctx, p, body); err != nil {
			return err
		}
	}
	if err := os.WriteFile(dst+".tmp", body, 0o644); err != nil {
		return &engine.Error{Code: engine.CodeFile, Err: err}
	}
	if err := os.Rename(dst+".tmp", dst); err != nil {
		return &engine.Error{Code: engine.CodeFile, Err: err}
	}
	_ = os.Remove(dst + halfExt)
	return nil
}

// keyCache holds the plain AES-128 keys the playlist itself points to.
type keyCache struct {
	job *Job
	mu  sync.Mutex
	m   map[string]*keyEntry
}

type keyEntry struct {
	mu sync.Mutex
	b  []byte
}

func (k *keyCache) decrypt(ctx context.Context, from piece, data []byte) ([]byte, error) {
	p := from.part
	k.mu.Lock()
	e := k.m[p.key.uri]
	if e == nil {
		e = &keyEntry{}
		k.m[p.key.uri] = e
	}
	k.mu.Unlock()
	e.mu.Lock()
	if e.b == nil {
		resp, err := get(ctx, k.job.Client, p.key.uri, from.hdr(p.key.uri), nil)
		if err != nil {
			e.mu.Unlock()
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxKey))
		resp.Body.Close()
		if err != nil || len(b) != 16 {
			e.mu.Unlock()
			return nil, wrap(ErrProtected)
		}
		e.b = b
	}
	e.mu.Unlock()
	iv := p.key.iv
	if iv == nil {
		iv = make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], p.seq)
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("encrypted piece has a wrong length")
	}
	block, err := aes.NewCipher(e.b)
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, errors.New("wrong key for this video")
	}
	return data[:len(data)-pad], nil
}

func (j *Job) join(prefix string, dst string) error {
	files, err := filepath.Glob(filepath.Join(globSafe(j.WorkDir()), prefix+"-*"))
	if err != nil {
		return err
	}
	sort.Slice(files, func(a, b int) bool { return order(files[a]) < order(files[b]) })
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, f := range files {
		if e := filepath.Ext(f); e == ".tmp" || e == halfExt {
			continue
		}
		in, err := os.Open(f)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if err != nil {
			return err
		}
	}
	return out.Close()
}

func order(f string) int {
	base := filepath.Base(f)[2:]
	if base == "init" {
		return -1
	}
	n, _ := strconv.Atoi(base)
	return n
}

// globSafe escapes characters that Glob would treat as patterns.
func globSafe(p string) string {
	out := ""
	for _, r := range p {
		if r == '[' {
			out += "[[]"
		} else {
			out += string(r)
		}
	}
	return out
}

func (j *Job) assemble(ctx context.Context, video, audio *media) (string, error) {
	fail := func(err error) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &engine.Error{Code: engine.CodeFile, Err: err}
	}
	ext := ".ts"
	if video.ext != "" {
		ext = video.ext
	} else if video.init != nil {
		ext = ".mp4"
	}
	v := filepath.Join(j.WorkDir(), "joined-video"+ext)
	if err := j.join("v", v); err != nil {
		return fail(err)
	}
	src := v
	if j.FFmpeg == "" && audio != nil {
		return fail(errors.New("ffmpeg is needed to combine picture and sound"))
	}
	if j.FFmpeg != "" {
		args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-protocol_whitelist", "file", "-i", v}
		if audio != nil {
			a := filepath.Join(j.WorkDir(), "joined-audio")
			if err := j.join("a", a); err != nil {
				return fail(err)
			}
			args = append(args, "-protocol_whitelist", "file", "-i", a, "-map", "0:v:0", "-map", "1:a:0")
		}
		// Nearly everything fits into the wanted type. Matroska takes the rest.
		kinds := []string{".mp4", ".mkv"}
		if j.Ext != "" && j.Ext != ".mp4" {
			kinds = []string{j.Ext}
		}
		for i, kind := range kinds {
			out := filepath.Join(j.WorkDir(), "out"+kind)
			try := append(slices.Clone(args), "-c", "copy")
			if kind == ".mp4" || kind == ".m4a" {
				try = append(try, "-movflags", "+faststart")
			}
			cmd := exec.CommandContext(ctx, j.FFmpeg, append(try, out)...)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
			msg, err := cmd.CombinedOutput()
			if err == nil {
				src, ext = out, kind
				break
			}
			if ctx.Err() != nil || (audio != nil && i == len(kinds)-1) {
				return fail(fmt.Errorf("ffmpeg: %w: %.300s", err, msg))
			}
		}
		// Without separate audio the joined file is playable as it is.
	}
	name, err := engine.Finalize(src, j.Dir, j.Name+ext)
	if err != nil {
		return fail(err)
	}
	return filepath.Join(j.Dir, name), nil
}
