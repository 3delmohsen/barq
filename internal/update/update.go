// Package update brings a newer version of Barq and puts it in place of the
// old one.
//
// The place on the web that hands out the versions is not trusted, because an
// account there can be taken over: what a new version is, and the checksum of
// its package, are signed with a key that never leaves its owner's computer.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrOff       = errors.New("updates are not set up")
	ErrSignature = errors.New("the signature is not the right one")
	ErrUnsafe    = errors.New("the address is not https")
	ErrPackage   = errors.New("the package is not what was announced")
	ErrFolder    = errors.New("the program's folder cannot be changed")
)

// Release is a version that can be installed.
type Release struct {
	Version string            `json:"version"`
	File    string            `json:"file"` // lies next to update.json
	Size    int64             `json:"size"`
	SHA256  string            `json:"sha256"`
	Notes   map[string]string `json:"notes"` // language -> what is new
}

// envelope is what update.json holds. The data is a string, so that the bytes
// that were signed are the bytes that are read.
type envelope struct {
	Data string `json:"data"`
	Sig  string `json:"sig"`
}

const (
	purpose    = "barq-update-1\n" // a signature made for something else is no use here
	maxInfo    = 64 << 10
	maxPackage = 500 << 20
)

var (
	numbers  = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)
	fileName = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*\.zip$`)
	sum      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (r Release) valid() bool {
	return numbers.MatchString(r.Version) && fileName.MatchString(r.File) && sum.MatchString(r.SHA256) && r.Size > 0 && r.Size <= maxPackage
}

// newer compares versions such as 0.10.0 and 0.9.3.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range x {
		n, _ := strconv.Atoi(x[i])
		m := 0
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n > m
		}
	}
	return false
}

// Sign makes update.json.
func Sign(r Release, key ed25519.PrivateKey) ([]byte, error) {
	if !r.valid() {
		return nil, fmt.Errorf("this release would be refused: %+v", r)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(envelope{Data: string(b), Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(purpose+string(b))))}, "", "  ")
}

// Source is where new versions come from.
type Source struct {
	Base   string // folder on the web that holds update.json and the package
	Key    string // public key, base64
	Client *http.Client
	Agent  string
	Local  bool // tests: plain http, but only to this computer
}

func (s Source) key() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s.Key)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return b
}

// On reports whether there is a place to ask and a key to check the answer
// with. Without a key there are no updates: the check is never skipped.
func (s Source) On() bool { return s.Base != "" && s.key() != nil }

func (s Source) safe(u *url.URL) bool {
	return u.Scheme == "https" || s.Local && u.Scheme == "http" && u.Hostname() == "127.0.0.1"
}

func (s Source) get(ctx context.Context, name string, from int64) (*http.Response, error) {
	link, err := url.JoinPath(s.Base, name)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	if !s.safe(r.URL) {
		return nil, ErrUnsafe
	}
	r.Header.Set("User-Agent", s.Agent)
	r.Header.Set("Accept-Encoding", "identity")
	if from > 0 {
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	c := *s.Client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if !s.safe(r.URL) {
			return ErrUnsafe
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return c.Do(r)
}

// Check asks for the newest version. The answer is nil if it is not newer than
// the current one.
func (s Source) Check(ctx context.Context, current string) (*Release, error) {
	if !s.On() {
		return nil, ErrOff
	}
	res, err := s.get(ctx, "update.json", 0)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, statusError(res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxInfo))
	if err != nil {
		return nil, err
	}
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, ErrSignature
	}
	sig, err := base64.StdEncoding.DecodeString(e.Sig)
	if err != nil || !ed25519.Verify(s.key(), []byte(purpose+e.Data), sig) {
		return nil, ErrSignature
	}
	var r Release
	if err := json.Unmarshal([]byte(e.Data), &r); err != nil || !r.valid() {
		return nil, ErrPackage
	}
	if !newer(r.Version, current) {
		return nil, nil
	}
	return &r, nil
}

type statusError int

func (e statusError) Error() string { return "HTTP " + strconv.Itoa(int(e)) }

// Times that tests make shorter.
var (
	patience = time.Minute // without a single byte
	pause    = 2 * time.Second
)

const tries = 6

// Download fetches the package into a file and checks it. A connection that
// breaks is taken up again where it ended.
func (s Source) Download(ctx context.Context, r Release, to string, progress func(done int64)) error {
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	d := &fetch{s: s, r: r, f: f, h: sha256.New(), progress: progress}
	for try := 1; ; try++ {
		if err = d.more(ctx); err == nil && d.done == r.Size {
			break
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		var status statusError
		if ctx.Err() != nil || try == tries || errors.Is(err, ErrUnsafe) || errors.As(err, &status) && status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * pause):
		}
	}
	if hex.EncodeToString(d.h.Sum(nil)) != r.SHA256 {
		return ErrPackage
	}
	return f.Close()
}

type fetch struct {
	s        Source
	r        Release
	f        *os.File
	h        hash.Hash
	done     int64
	progress func(int64)
}

func (d *fetch) more(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	awake := time.AfterFunc(patience, cancel)
	defer awake.Stop()
	res, err := d.s.get(ctx, d.r.File, d.done)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusPartialContent && strings.HasPrefix(res.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", d.done)):
	case res.StatusCode == http.StatusOK: // all of it, from the start
		if _, err := d.f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		d.h.Reset()
		d.done = 0
	default:
		return statusError(res.StatusCode)
	}
	buf := make([]byte, 128<<10)
	for d.done < d.r.Size {
		n, err := res.Body.Read(buf[:min(int64(len(buf)), d.r.Size-d.done)])
		if n > 0 {
			awake.Reset(patience)
			if _, err := d.f.Write(buf[:n]); err != nil {
				return err
			}
			d.h.Write(buf[:n])
			d.done += int64(n)
			d.progress(d.done)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}
