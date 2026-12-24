// Package hls downloads videos that are published in many small pieces, as HTTP
// Live Streaming (HLS) or MPEG-DASH, as long as they are not protected.
package hls

import (
	"bufio"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Variant is one quality the user can choose.
type Variant struct {
	URL       string `json:"url"`
	Audio     string `json:"audio,omitempty"` // separate audio playlist
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Bandwidth int    `json:"bandwidth"`
	Codecs    string `json:"codecs,omitempty"`

	// Known only for videos found on a web page.
	Size  int64  `json:"size,omitempty"`
	FPS   int    `json:"fps,omitempty"`
	Pick  string `json:"pick,omitempty"`
	Sound bool   `json:"sound,omitempty"` // sound only
	Ext   string `json:"ext,omitempty"`
}

type key struct {
	method string
	uri    string
	iv     []byte
}

type byteRange struct{ off, n int64 }

type part struct {
	uri   string
	rng   *byteRange
	exact bool // the range was cut by us, so less than all of it is a mistake
	key   *key
	seq   uint64
	dur   float64
}

type media struct {
	init  *part
	parts []part
	ended bool
	dur   float64
	ext   string // file type once the pieces are joined, if known
	size  int64  // of all pieces, if known (only for tracks)

	hdr func(address string) http.Header
}

var (
	ErrProtected = errors.New("the video is protected (DRM)")
	ErrLive      = errors.New("the video is a live stream")
	ErrNotHLS    = errors.New("not an HLS playlist")
)

func attrs(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var v string
		if strings.HasPrefix(rest, `"`) {
			v, rest, _ = strings.Cut(rest[1:], `"`)
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			v, rest, _ = strings.Cut(rest, ",")
		}
		out[strings.TrimSpace(k)] = v
		s = rest
	}
	return out
}

func resolve(base *url.URL, ref string) (string, error) {
	u, err := base.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		// A playlist must not be able to point at local files.
		return "", errors.New("unsupported address in playlist")
	}
	return u.String(), nil
}

func lines(body string) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(body, "\ufeff")))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 || !strings.HasPrefix(out[0], "#EXTM3U") {
		return nil, ErrNotHLS
	}
	return out, sc.Err()
}

// parseMaster returns the qualities, best first, or nil for a media playlist.
func parseMaster(body string, base *url.URL) ([]Variant, error) {
	ls, err := lines(body)
	if err != nil {
		return nil, err
	}
	type rendition struct {
		uri string
		def bool
	}
	audio := map[string]rendition{}
	for _, l := range ls {
		if v, ok := strings.CutPrefix(l, "#EXT-X-MEDIA:"); ok {
			a := attrs(v)
			if a["TYPE"] != "AUDIO" || a["URI"] == "" {
				continue
			}
			u, err := resolve(base, a["URI"])
			if err != nil {
				return nil, err
			}
			cur, seen := audio[a["GROUP-ID"]]
			if def := a["DEFAULT"] == "YES"; !seen || (def && !cur.def) {
				audio[a["GROUP-ID"]] = rendition{u, def}
			}
		}
	}
	var out []Variant
	for i, l := range ls {
		v, ok := strings.CutPrefix(l, "#EXT-X-STREAM-INF:")
		if !ok {
			continue
		}
		a := attrs(v)
		for _, next := range ls[i+1:] {
			if strings.HasPrefix(next, "#") {
				continue
			}
			u, err := resolve(base, next)
			if err != nil {
				return nil, err
			}
			q := Variant{URL: u, Codecs: a["CODECS"], Audio: audio[a["AUDIO"]].uri}
			q.Bandwidth, _ = strconv.Atoi(a["BANDWIDTH"])
			w, h, _ := strings.Cut(a["RESOLUTION"], "x")
			q.Width, _ = strconv.Atoi(w)
			q.Height, _ = strconv.Atoi(h)
			out = append(out, q)
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Height != out[j].Height {
			return out[i].Height > out[j].Height
		}
		return out[i].Bandwidth > out[j].Bandwidth
	})
	return out, nil
}

func parseMedia(body string, base *url.URL) (*media, error) {
	ls, err := lines(body)
	if err != nil {
		return nil, err
	}
	m := &media{}
	var (
		seq  uint64
		cur  *key
		rng  *byteRange
		dur  float64
		next = map[string]int64{}
	)
	parseRange := func(s, uri string) *byteRange {
		n, off, has := strings.Cut(s, "@")
		r := &byteRange{off: next[uri]}
		r.n, _ = strconv.ParseInt(n, 10, 64)
		if has {
			r.off, _ = strconv.ParseInt(off, 10, 64)
		}
		next[uri] = r.off + r.n
		return r
	}
	var rawRange string
	for _, l := range ls {
		tag, val, _ := strings.Cut(l, ":")
		switch tag {
		case "#EXT-X-MEDIA-SEQUENCE":
			seq, _ = strconv.ParseUint(val, 10, 64)
		case "#EXT-X-ENDLIST":
			m.ended = true
		case "#EXT-X-PLAYLIST-TYPE":
			if val == "VOD" {
				m.ended = true
			}
		case "#EXTINF":
			d, _, _ := strings.Cut(val, ",")
			dur, _ = strconv.ParseFloat(d, 64)
		case "#EXT-X-BYTERANGE":
			rawRange = val
		case "#EXT-X-KEY":
			a := attrs(val)
			switch a["METHOD"] {
			case "NONE":
				cur = nil
			case "AES-128":
				if f := a["KEYFORMAT"]; f != "" && f != "identity" {
					return nil, ErrProtected
				}
				cur = &key{method: "AES-128"}
				if cur.uri, err = resolve(base, a["URI"]); err != nil {
					return nil, err
				}
				if iv := strings.TrimPrefix(strings.ToLower(a["IV"]), "0x"); iv != "" {
					if cur.iv, err = hex.DecodeString(iv); err != nil || len(cur.iv) != 16 {
						return nil, errors.New("bad IV in playlist")
					}
				}
			default:
				return nil, ErrProtected
			}
		case "#EXT-X-MAP":
			a := attrs(val)
			u, err := resolve(base, a["URI"])
			if err != nil {
				return nil, err
			}
			p := &part{uri: u, key: cur, seq: seq}
			if a["BYTERANGE"] != "" {
				p.rng = parseRange(a["BYTERANGE"], u)
			}
			if m.init != nil && m.init.uri != p.uri {
				return nil, errors.New("playlists with several formats are not supported")
			}
			m.init = p
		default:
			if strings.HasPrefix(l, "#") {
				continue
			}
			u, err := resolve(base, l)
			if err != nil {
				return nil, err
			}
			rng = nil
			if rawRange != "" {
				rng, rawRange = parseRange(rawRange, u), ""
			}
			m.parts = append(m.parts, part{uri: u, rng: rng, key: cur, seq: seq, dur: dur})
			m.dur += dur
			seq++
			dur = 0
		}
	}
	if len(m.parts) == 0 {
		return nil, ErrNotHLS
	}
	return m, nil
}

// IsPlaylist guesses from an address whether it is an HLS or DASH video.
func IsPlaylist(raw, contentType string) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "mpegurl") || strings.Contains(ct, "dash+xml") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	return ext == ".m3u8" || ext == ".mpd"
}
