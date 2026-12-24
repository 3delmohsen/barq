package hls

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"barq/internal/engine"
)

// DASH describes a video in one XML file (MPD). It is turned into the same
// list of pieces that an HLS playlist gives, so everything after that is
// shared. A quality is remembered as the address of the MPD plus a fragment
// with the id of the representation.

const (
	repMark   = "barq-rep="
	maxPieces = 200_000
	bigPiece  = 8 << 20 // a file that comes in one piece is cut into these
)

var errDASH = errors.New("this kind of DASH video is not supported")

type mpd struct {
	Type       string      `xml:"type,attr"`
	Duration   string      `xml:"mediaPresentationDuration,attr"`
	BaseURL    []string    `xml:"BaseURL"`
	Periods    []mpdPeriod `xml:"Period"`
	Protection []struct{}  `xml:"ContentProtection"`
}

type mpdPeriod struct {
	Duration string   `xml:"duration,attr"`
	BaseURL  []string `xml:"BaseURL"`
	mpdAddress
	Sets []mpdSet `xml:"AdaptationSet"`
}

type mpdSet struct {
	Type       string     `xml:"contentType,attr"`
	Mime       string     `xml:"mimeType,attr"`
	Codecs     string     `xml:"codecs,attr"`
	Width      int        `xml:"width,attr"`
	Height     int        `xml:"height,attr"`
	BaseURL    []string   `xml:"BaseURL"`
	Protection []struct{} `xml:"ContentProtection"`
	Essential  []struct {
		Scheme string `xml:"schemeIdUri,attr"`
	} `xml:"EssentialProperty"`
	Roles []struct {
		Value string `xml:"value,attr"`
	} `xml:"Role"`
	mpdAddress
	Reps []mpdRep `xml:"Representation"`
}

type mpdRep struct {
	ID         string     `xml:"id,attr"`
	Bandwidth  int        `xml:"bandwidth,attr"`
	Width      int        `xml:"width,attr"`
	Height     int        `xml:"height,attr"`
	Mime       string     `xml:"mimeType,attr"`
	Codecs     string     `xml:"codecs,attr"`
	BaseURL    []string   `xml:"BaseURL"`
	Protection []struct{} `xml:"ContentProtection"`
	mpdAddress
}

// mpdAddress holds the three ways to say where the pieces are. Each may stand
// on any level; what is missing comes from the level above.
type mpdAddress struct {
	Template *mpdTemplate `xml:"SegmentTemplate"`
	List     *mpdList     `xml:"SegmentList"`
	Base     *struct{}    `xml:"SegmentBase"`
}

type mpdTemplate struct {
	Media     string       `xml:"media,attr"`
	Init      string       `xml:"initialization,attr"`
	Number    string       `xml:"startNumber,attr"`
	Timescale string       `xml:"timescale,attr"`
	Duration  string       `xml:"duration,attr"`
	Offset    string       `xml:"presentationTimeOffset,attr"`
	Timeline  *mpdTimeline `xml:"SegmentTimeline"`
}

type mpdTimeline struct {
	S []struct {
		T *int64 `xml:"t,attr"`
		D int64  `xml:"d,attr"`
		R int64  `xml:"r,attr"`
	} `xml:"S"`
}

type mpdList struct {
	Init *struct {
		URL   string `xml:"sourceURL,attr"`
		Range string `xml:"range,attr"`
	} `xml:"Initialization"`
	Pieces []struct {
		URL   string `xml:"media,attr"`
		Range string `xml:"mediaRange,attr"`
	} `xml:"SegmentURL"`
}

// track is one representation with everything inherited filled in.
type track struct {
	key      string
	kind     string // video, audio
	mime     string
	id       string
	width    int
	height   int
	band     int
	codecs   string
	main     bool
	base     *url.URL
	at       mpdAddress
	duration float64 // seconds
}

func isDASH(body string) bool {
	head := body[:min(len(body), 4096)]
	return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(head, "\ufeff")), "<") && strings.Contains(head, "<MPD") ||
		strings.Contains(head, ":MPD ")
}

// parseMPD returns the usable tracks of a manifest.
func parseMPD(body string, base *url.URL) ([]track, error) {
	var m mpd
	d := xml.NewDecoder(strings.NewReader(strings.TrimPrefix(body, "\ufeff")))
	if err := d.Decode(&m); err != nil {
		return nil, fmt.Errorf("damaged DASH manifest: %w", err)
	}
	if m.Type == "dynamic" {
		return nil, ErrLive
	}
	if len(m.Protection) > 0 {
		return nil, ErrProtected
	}
	if len(m.Periods) != 1 {
		return nil, fmt.Errorf("%w: %d periods", errDASH, len(m.Periods))
	}
	p := m.Periods[0]
	var err error
	if base, err = rebase(base, m.BaseURL); err == nil {
		base, err = rebase(base, p.BaseURL)
	}
	if err != nil {
		return nil, err
	}
	total := isoSeconds(p.Duration)
	if total == 0 {
		total = isoSeconds(m.Duration)
	}
	var out []track
	seen := map[string]bool{}
	for i, s := range p.Sets {
		skip := false
		for _, e := range s.Essential {
			skip = skip || strings.Contains(strings.ToLower(e.Scheme), "trickmode") // pictures for fast forward
		}
		if skip {
			continue
		}
		setBase, err := rebase(base, s.BaseURL)
		if err != nil {
			return nil, err
		}
		at := s.mpdAddress.over(p.mpdAddress)
		main := false
		for _, r := range s.Roles {
			main = main || r.Value == "main"
		}
		for k, r := range s.Reps {
			t := track{
				id: r.ID, mime: first(r.Mime, s.Mime), codecs: first(r.Codecs, s.Codecs), band: r.Bandwidth,
				width: max(r.Width, s.Width*b2i(r.Width == 0)), height: max(r.Height, s.Height*b2i(r.Height == 0)),
				main: main, at: r.mpdAddress.over(at), duration: total,
			}
			switch t.kind, _, _ = strings.Cut(first(t.mime, s.Type), "/"); {
			case s.Type == "video" || s.Type == "audio":
				t.kind = s.Type
			case t.kind != "video" && t.kind != "audio":
				continue // subtitles, pictures
			}
			if len(s.Protection)+len(r.Protection) > 0 {
				return nil, ErrProtected
			}
			if t.base, err = rebase(setBase, r.BaseURL); err != nil {
				return nil, err
			}
			if t.key = "id:" + r.ID; r.ID == "" || seen[t.key] {
				t.key = fmt.Sprintf("n:%d.%d", i, k)
			}
			seen[t.key] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no picture or sound", errDASH)
	}
	return out, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func rebase(base *url.URL, refs []string) (*url.URL, error) {
	if len(refs) == 0 {
		return base, nil
	}
	s, err := resolve(base, refs[0]) // the others are copies elsewhere
	if err != nil {
		return nil, err
	}
	return url.Parse(s)
}

// over fills the gaps of a with what the level above says.
func (a mpdAddress) over(up mpdAddress) mpdAddress {
	if a.Template != nil && up.Template != nil {
		t, u := *a.Template, *up.Template
		t.Media, t.Init, t.Number = first(t.Media, u.Media), first(t.Init, u.Init), first(t.Number, u.Number)
		t.Timescale, t.Duration, t.Offset = first(t.Timescale, u.Timescale), first(t.Duration, u.Duration), first(t.Offset, u.Offset)
		if t.Timeline == nil {
			t.Timeline = u.Timeline
		}
		a.Template = &t
	}
	if a.List != nil && a.List.Init == nil && up.List != nil {
		l := *a.List
		l.Init = up.List.Init
		a.List = &l
	}
	if a.Template == nil && a.List == nil && a.Base == nil {
		return up
	}
	return a
}

var isoRE = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

func isoSeconds(s string) float64 {
	m := isoRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	total := 0.0
	for i, unit := range []float64{86400, 3600, 60, 1} {
		v, _ := strconv.ParseFloat(m[i+1], 64)
		total += v * unit
	}
	return total
}

// variants lists the qualities, each with the best sound that goes with it.
func variants(ts []track, link string) []Variant {
	link, _, _ = strings.Cut(link, "#")
	at := func(t track) string { return link + "#" + repMark + url.QueryEscape(t.key) }
	pick := func(kind string) (out []track) {
		for _, t := range ts {
			if t.kind == kind {
				out = append(out, t)
			}
		}
		return out
	}
	video, audio := pick("video"), pick("audio")
	sort.SliceStable(audio, func(i, j int) bool {
		if audio[i].main != audio[j].main {
			return audio[i].main
		}
		return audio[i].band > audio[j].band
	})
	sound := ""
	if len(audio) > 0 {
		sound = at(audio[0])
	}
	if len(video) == 0 {
		video, sound = audio, ""
	}
	sort.SliceStable(video, func(i, j int) bool {
		if video[i].height != video[j].height {
			return video[i].height > video[j].height
		}
		return video[i].band > video[j].band
	})
	out := make([]Variant, 0, len(video))
	for _, t := range video {
		out = append(out, Variant{URL: at(t), Audio: sound, Width: t.width, Height: t.height, Bandwidth: t.band, Codecs: t.codecs})
	}
	return out
}

// pickTrack finds the track a Variant address points at.
func pickTrack(ts []track, link string) (track, error) {
	_, frag, _ := strings.Cut(link, "#")
	key, err := url.QueryUnescape(strings.TrimPrefix(frag, repMark))
	if err != nil {
		return track{}, err
	}
	for _, t := range ts {
		if t.key == key || frag == "" {
			return t, nil
		}
	}
	return track{}, &engine.Error{Code: engine.CodeChanged, Err: errors.New("this quality is no longer offered")}
}

var fieldRE = regexp.MustCompile(`\$(RepresentationID|Number|Bandwidth|Time)?(?:%0(\d{1,2})d)?\$`)

func (t *track) fill(pattern string, number, at int64) (string, error) {
	s := fieldRE.ReplaceAllStringFunc(pattern, func(f string) string {
		m := fieldRE.FindStringSubmatch(f)
		var n int64
		switch m[1] {
		case "":
			return "$"
		case "RepresentationID":
			return t.id
		case "Number":
			n = number
		case "Bandwidth":
			n = int64(t.band)
		case "Time":
			n = at
		}
		width, _ := strconv.Atoi(m[2])
		return fmt.Sprintf("%0*d", width, n)
	})
	return resolve(t.base, s)
}

// media lists the pieces of a track.
func (t *track) media(ctx context.Context, c *http.Client, hdr func(string) http.Header) (*media, error) {
	m := &media{ended: true, dur: t.duration, ext: ".mp4"}
	if strings.Contains(t.mime, "webm") {
		m.ext = ".webm"
	}
	add := func(uri string, r *byteRange) error {
		if len(m.parts) >= maxPieces {
			return fmt.Errorf("%w: too many pieces", errDASH)
		}
		m.parts = append(m.parts, part{uri: uri, rng: r})
		return nil
	}
	var err error
	switch {
	case t.at.Template != nil:
		err = t.template(m, add)
	case t.at.List != nil:
		err = t.list(m, add)
	default:
		// The whole track is one file. Cut it, so that several connections
		// can work on it and an interruption does not start it over.
		link := t.base.String()
		info, e := engine.Probe(ctx, c, link, hdr(link))
		if e != nil {
			return nil, e
		}
		if !info.Resumable {
			err = add(link, nil)
			break
		}
		for at := int64(0); at < info.Size && err == nil; at += bigPiece {
			err = add(link, &byteRange{at, min(bigPiece, info.Size-at)})
			m.parts[len(m.parts)-1].exact = true
		}
	}
	if err == nil && len(m.parts) == 0 {
		err = fmt.Errorf("%w: no pieces", errDASH)
	}
	return m, err
}

func (t *track) template(m *media, add func(string, *byteRange) error) error {
	s := t.at.Template
	if s.Media == "" {
		return fmt.Errorf("%w: no address for the pieces", errDASH)
	}
	number := func(v string, def int64) int64 {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
		return def
	}
	scale := max(number(s.Timescale, 1), 1)
	offset := number(s.Offset, 0)
	n := number(s.Number, 1)
	if s.Init != "" {
		u, err := t.fill(s.Init, 0, 0)
		if err != nil {
			return err
		}
		m.init = &part{uri: u}
	}
	put := func(at int64) error {
		u, err := t.fill(s.Media, n, at)
		if err != nil {
			return err
		}
		n++
		return add(u, nil)
	}
	end := offset + int64(math.Round(t.duration*float64(scale)))
	if s.Timeline != nil {
		at := int64(0)
		for i, x := range s.Timeline.S {
			if x.T != nil {
				at = *x.T
			}
			if x.D <= 0 {
				return fmt.Errorf("%w: piece without a length", errDASH)
			}
			times := x.R + 1
			if x.R < 0 { // until the next entry, or the end
				stop := end
				if i+1 < len(s.Timeline.S) && s.Timeline.S[i+1].T != nil {
					stop = *s.Timeline.S[i+1].T
				}
				times = (stop - at + x.D - 1) / x.D
			}
			for ; times > 0; times-- {
				if err := put(at); err != nil {
					return err
				}
				at += x.D
			}
		}
		return nil
	}
	d := number(s.Duration, 0)
	if d <= 0 {
		if strings.Contains(s.Media, "$Number") || strings.Contains(s.Media, "$Time") {
			return fmt.Errorf("%w: length unknown", errDASH)
		}
		return put(offset)
	}
	if t.duration <= 0 {
		return fmt.Errorf("%w: length unknown", errDASH)
	}
	// Rounding in the manifest must not invent a last piece of a few samples.
	count := int64(math.Ceil(float64(end-offset)/float64(d) - 1e-4))
	for i := range count {
		if err := put(offset + i*d); err != nil {
			return err
		}
	}
	return nil
}

func (t *track) list(m *media, add func(string, *byteRange) error) error {
	where := func(ref, rng string) (string, *byteRange, error) {
		u := t.base.String()
		if ref != "" {
			var err error
			if u, err = resolve(t.base, ref); err != nil {
				return "", nil, err
			}
		}
		if rng == "" {
			return u, nil, nil
		}
		a, b, _ := strings.Cut(rng, "-")
		from, e1 := strconv.ParseInt(a, 10, 64)
		to, e2 := strconv.ParseInt(b, 10, 64)
		if e1 != nil || e2 != nil || from < 0 || to < from {
			return "", nil, fmt.Errorf("%w: bad range %q", errDASH, rng)
		}
		return u, &byteRange{from, to - from + 1}, nil
	}
	if i := t.at.List.Init; i != nil {
		u, r, err := where(i.URL, i.Range)
		if err != nil {
			return err
		}
		m.init = &part{uri: u, rng: r}
	}
	for _, p := range t.at.List.Pieces {
		u, r, err := where(p.URL, p.Range)
		if err == nil {
			err = add(u, r)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
