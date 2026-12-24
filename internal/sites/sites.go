// Package sites finds the video behind a web page, such as a YouTube link. The
// finding is done by yt-dlp, a separate program next to ours; the downloading
// is not, so these videos get the same speed, limits and resuming as the rest.
package sites

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"syscall"
	"time"

	"barq/internal/engine"
)

const (
	CodeNoVideo engine.Code = "no_video"   // nothing to download on this page
	CodeSignIn  engine.Code = "site_login" // only for people who are signed in there
	CodeRobot   engine.Code = "site_check" // the site takes us for a robot; later it may not
	CodeSite    engine.Code = "site"       // the site or yt-dlp says no; the text tells why
	CodeNoTool  engine.Code = "no_tool"    // yt-dlp.exe is missing
)

// Pages lists well-known sites and what the addresses of their videos look
// like. The browser extension uses the same patterns, so they must mean the
// same in Go and in JavaScript.
var Pages = map[string]string{
	"youtube.com":     `^/(watch|shorts/|live/|embed/|playlist|v/)`,
	"youtu.be":        `^/[\w-]{6,}`,
	"facebook.com":    `^/(watch|reel/|share/[vr]/|.+/videos/)`,
	"fb.watch":        `^/.`,
	"instagram.com":   `^/(.+/)?(reel|reels|p|tv)/.`,
	"tiktok.com":      `^/(@.+/video/|t/|v/|[\w-]{8,}/?$)`,
	"twitter.com":     `^/.+/status/\d`,
	"x.com":           `^/.+/status/\d`,
	"vimeo.com":       `^/(.+/)?\d{5,}`,
	"dailymotion.com": `^/(video|playlist)/`,
	"dai.ly":          `^/.`,
	"twitch.tv":       `^/(videos/\d|.+/clip/)`,
	"clips.twitch.tv": `^/.`,
	"soundcloud.com":  `^/[\w-]+/[\w-]+`,
	"reddit.com":      `^/r/.+/comments/`,
	"streamable.com":  `^/\w+$`,
	"ok.ru":           `^/(video|live)/`,
	"rutube.ru":       `^/(video|shorts)/`,
	"bilibili.com":    `^/video/`,
	"ted.com":         `^/talks/`,
}

var pages = func() map[string]*regexp.Regexp {
	m := map[string]*regexp.Regexp{}
	for host, p := range Pages {
		m[host] = regexp.MustCompile(p)
	}
	return m
}()

// Known reports whether a link leads to a video page of a well-known site.
func Known(link string) bool {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for {
		if re := pages[host]; re != nil {
			return re.MatchString(u.EscapedPath())
		}
		_, rest, ok := strings.Cut(host, ".")
		if !ok {
			return false
		}
		host = rest
	}
}

// Tool is yt-dlp and what it needs.
type Tool struct {
	Exe   string
	JS    []string // values for --js-runtimes
	Cache string   // folder for what it remembers between runs
}

// Video is what a page holds.
type Video struct {
	ID        string
	Title     string
	Site      string // empty for a page of a site that yt-dlp has no name for
	Seconds   float64
	Qualities []Quality // best first, the sound alone comes last
}

// Quality is one thing the user can choose.
type Quality struct {
	Pick   string // stays the same when the page is read again
	Height int
	FPS    int
	Size   int64 // -1 when unknown
	Rate   int   // bits per second
	Sound  bool  // sound only
	Video  *Track
	Audio  *Track // separate sound
}

// Track is one stream and where it is right now. The address works only for a
// few hours and often only from this computer.
type Track struct {
	ID      string
	URL     string
	List    bool     // the address is a playlist (HLS)
	Parts   []string // addresses of the pieces, if the site publishes it so
	Size    int64    // -1 when unknown
	Ext     string
	Codec   string
	Chunk   int64 // the largest part the site gives at once, 0 = no limit
	Headers map[string]string
}

// Entry is one video of a list.
type Entry struct{ URL, Title string }

// Read asks for the video of a page. Links to a list return its entries.
func (t Tool) Read(ctx context.Context, link, proxy string, merge bool) (*Video, []Entry, error) {
	if t.Exe == "" {
		return nil, nil, &engine.Error{Code: CodeNoTool, Err: errors.New("yt-dlp.exe was not found")}
	}
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, &engine.Error{Code: engine.CodeBadLink, Err: errors.New("not a web page")}
	}
	out, err := t.run(ctx, u.String(), proxy)
	if err != nil {
		return nil, nil, err
	}
	return parse(out, merge)
}

func (t Tool) args(link, proxy string) []string {
	// Nothing from the user's own yt-dlp setup is used, and it may not fetch
	// or load any further code.
	a := []string{"--ignore-config", "--no-plugin-dirs", "--no-remote-components", "--no-update", "--encoding", "utf-8", "--color", "never",
		"--no-warnings", "--socket-timeout", "20", "--retries", "2", "--extractor-retries", "2",
		"--no-playlist", "--flat-playlist", "--playlist-items", "1:500", "--no-js-runtimes"}
	if secret(proxy) {
		a = append(a, "--config-locations", "-") // it comes through stdin
	} else {
		a = append(a, "--proxy", proxy)
	}
	for _, js := range t.JS {
		a = append(a, "--js-runtimes", js)
	}
	if t.Cache != "" {
		a = append(a, "--cache-dir", t.Cache)
	} else {
		a = append(a, "--no-cache-dir")
	}
	return append(a, "--dump-single-json", "--", link)
}

// secret reports whether a proxy address holds a password. Command lines can
// be read by every program on the computer.
func secret(proxy string) bool {
	u, err := url.Parse(proxy)
	return err == nil && u.User != nil
}

func (t Tool) run(ctx context.Context, link, proxy string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.Command(t.Exe, t.args(link, proxy)...)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, note := &capped{max: 64 << 20}, &capped{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, note
	if secret(proxy) {
		cmd.Stdin = strings.NewReader(`--proxy "` + strings.ReplaceAll(proxy, `"`, "%22") + "\"\n")
	}
	cmd.WaitDelay = 5 * time.Second
	// yt-dlp may start a JavaScript program, and its single-file edition starts
	// itself a second time. The group makes sure that all of them end together.
	g, err := startGroup(cmd)
	if err != nil {
		return nil, &engine.Error{Code: CodeNoTool, Err: err}
	}
	stop := context.AfterFunc(ctx, g.kill)
	err = cmd.Wait()
	stop()
	g.kill()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return nil, &engine.Error{Code: engine.CodeNetwork, Err: errors.New("the site did not answer in time")}
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, explain(note.String(), err)
	case out.full:
		return nil, &engine.Error{Code: CodeSite, Err: errors.New("the answer is too long")}
	}
	return out.Bytes(), nil
}

// capped keeps the beginning of what a program prints.
type capped struct {
	bytes.Buffer
	max  int
	full bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	if room := c.max - c.Len(); len(p) > room {
		p, c.full = p[:max(room, 0)], true
	}
	_, _ = c.Buffer.Write(p)
	return n, nil
}

var (
	errorLine = regexp.MustCompile(`(?m)^ERROR: (?:\[[^\]]+\] )?(.+)$`)
	reasons   = []struct {
		re   *regexp.Regexp
		code engine.Code
	}{
		{regexp.MustCompile(`(?i)\bDRM\b`), engine.CodeProtected},
		{regexp.MustCompile(`(?i)not a (ro)?bot|captcha|unusual traffic|too many requests|HTTP Error 429`), CodeRobot},
		{regexp.MustCompile(`(?i)not started|will begin|premieres? in|offline|livestream|live event`), engine.CodeLive},
		{regexp.MustCompile(`(?i)unsupported url|no video|no media|there.?s no|no formats|not a video`), CodeNoVideo},
		{regexp.MustCompile(`(?i)sign in|log ?in|logged|cookies|private|members|registered users|age.restricted|subscri`), CodeSignIn},
		{regexp.MustCompile(`(?i)getaddrinfo|timed out|timeout|connection|unreachable|resolve|proxy|HTTP Error 5\d\d|temporar`), engine.CodeNetwork},
	}
)

// explain turns yt-dlp's complaint into a code the UI can translate.
func explain(note string, err error) error {
	text := strings.TrimSpace(note)
	if m := errorLine.FindStringSubmatch(note); m != nil {
		text = strings.TrimSpace(m[1])
	}
	// Its advice about updating and reporting bugs is not for our user.
	for _, cut := range []string{"; please report", " Use --cookies", " See  https", " (caused by"} {
		text, _, _ = strings.Cut(text, cut)
	}
	if text == "" {
		text = err.Error()
	}
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	for _, r := range reasons {
		if r.re.MatchString(text) {
			return &engine.Error{Code: r.code, Err: errors.New(text)}
		}
	}
	return &engine.Error{Code: CodeSite, Err: errors.New(text)}
}

// Version asks yt-dlp for its version.
func (t Tool) Version(ctx context.Context) string {
	cmd := exec.CommandContext(ctx, t.Exe, "--ignore-config", "--version")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ---- reading the answer -----------------------------------------------------

type answer struct {
	Type    string   `json:"_type"`
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Site    string   `json:"extractor_key"`
	Seconds float64  `json:"duration"`
	Live    string   `json:"live_status"`
	IsLive  bool     `json:"is_live"`
	Formats []format `json:"formats"`
	Entries []answer `json:"entries"`
	URL     string   `json:"url"`
	Page    string   `json:"webpage_url"`
	DRM     any      `json:"_has_drm"`
}

type format struct {
	ID        string            `json:"format_id"`
	Note      string            `json:"format_note"`
	URL       string            `json:"url"`
	Ext       string            `json:"ext"`
	Protocol  string            `json:"protocol"`
	VCodec    *string           `json:"vcodec"` // "none" = no picture, missing = not known
	ACodec    *string           `json:"acodec"`
	Width     float64           `json:"width"`
	Height    float64           `json:"height"`
	FPS       float64           `json:"fps"`
	Rate      float64           `json:"tbr"` // kbit/s
	Size      float64           `json:"filesize"`
	Guess     float64           `json:"filesize_approx"`
	Channels  float64           `json:"audio_channels"`
	Range     string            `json:"dynamic_range"`
	Language  *float64          `json:"language_preference"` // 10 = the original, -1 = not known
	Prefer    float64           `json:"preference"`
	Protected any               `json:"has_drm"`
	Headers   map[string]string `json:"http_headers"`
	Cookies   string            `json:"cookies"`
	Base      string            `json:"fragment_base_url"`
	Fragments []struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	} `json:"fragments"`
	Options struct {
		Chunk float64 `json:"http_chunk_size"`
	} `json:"downloader_options"`
}

func truth(v any) bool { b, ok := v.(bool); return ok && b }

func parse(out []byte, merge bool) (*Video, []Entry, error) {
	var a answer
	if err := json.NewDecoder(io.LimitReader(bytes.NewReader(out), 64<<20)).Decode(&a); err != nil {
		return nil, nil, &engine.Error{Code: CodeSite, Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	if a.Type == "playlist" || a.Type == "multi_video" {
		// A page with a single video in it is that video.
		if len(a.Entries) == 1 && len(a.Entries[0].Formats) > 0 {
			a = a.Entries[0]
			if a.Site == "HTML5MediaEmbed" { // it numbers what it finds
				a.Title = strings.TrimSuffix(a.Title, " (1)")
			}
		} else {
			return nil, entries(a), noneLeft(a)
		}
	}
	if a.IsLive || a.Live == "is_live" || a.Live == "is_upcoming" || a.Live == "post_live" {
		return nil, nil, &engine.Error{Code: engine.CodeLive, Err: errors.New("the video is a live stream")}
	}
	if a.Site == "Generic" || a.Site == "HTML5MediaEmbed" {
		a.Site = ""
	}
	v := &Video{ID: a.ID, Title: strings.TrimSpace(a.Title), Site: a.Site, Seconds: a.Seconds, Qualities: qualities(a.Formats, merge, a.Seconds)}
	if len(v.Qualities) == 0 {
		drm := truth(a.DRM)
		for _, f := range a.Formats {
			drm = drm || truth(f.Protected)
		}
		if drm {
			return nil, nil, &engine.Error{Code: engine.CodeProtected, Err: errors.New("the video is protected (DRM)")}
		}
		return nil, nil, &engine.Error{Code: CodeNoVideo, Err: errors.New("no quality that can be downloaded")}
	}
	return v, nil, nil
}

func entries(a answer) []Entry {
	var out []Entry
	for _, e := range a.Entries {
		link := e.Page
		if link == "" {
			link = e.URL
		}
		if u, err := url.Parse(link); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			out = append(out, Entry{link, strings.TrimSpace(e.Title)})
		}
	}
	return out
}

func noneLeft(a answer) error {
	if len(entries(a)) == 0 {
		return &engine.Error{Code: CodeNoVideo, Err: errors.New("the list is empty")}
	}
	return nil
}

func (f format) track() *Track {
	t := &Track{ID: f.ID, URL: f.URL, Size: -1, Ext: f.Ext, Chunk: int64(f.Options.Chunk), Headers: map[string]string{}}
	for _, c := range []*string{f.VCodec, f.ACodec} {
		if c != nil && *c != "none" && t.Codec == "" {
			t.Codec = *c
		}
	}
	if f.Size > 0 {
		t.Size = int64(f.Size)
	}
	for k, v := range f.Headers {
		if !strings.ContainsAny(k+v, "\r\n") {
			t.Headers[k] = v
		}
	}
	if u, err := url.Parse(f.URL); err == nil {
		if c := cookiesFor(f.Cookies, u.Hostname()); c != "" {
			t.Headers["Cookie"] = c
		}
	}
	switch f.Protocol {
	case "http", "https":
	case "m3u8", "m3u8_native":
		t.List = true
	case "http_dash_segments":
		for _, p := range f.Fragments {
			link := p.URL
			if link == "" {
				link = f.Base + p.Path
			}
			t.Parts = append(t.Parts, link)
		}
		if len(t.Parts) == 0 {
			return nil
		}
	default:
		return nil // picture sheets, rtmp and other things we do not speak
	}
	for _, link := range append(t.Parts, t.URL) {
		if u, err := url.Parse(link); (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "") && (link != t.URL || t.Parts == nil) {
			return nil
		}
	}
	return t
}

// cookiesFor picks the cookies meant for a host from yt-dlp's notation, which
// is name=value; Domain=…; Path=…; name=value; Domain=…
func cookiesFor(all, host string) string {
	var out []string
	pair, domain := "", ""
	flush := func() {
		d := strings.TrimPrefix(strings.ToLower(domain), ".")
		h := strings.ToLower(host)
		if pair != "" && (d == "" || h == d || strings.HasSuffix(h, "."+d)) && !strings.ContainsAny(pair, "\r\n") {
			out = append(out, pair)
		}
		pair, domain = "", ""
	}
	for _, x := range strings.Split(all, ";") {
		x = strings.TrimSpace(x)
		k, v, has := strings.Cut(x, "=")
		switch strings.ToLower(k) {
		case "domain":
			domain = v
		case "path", "expires", "max-age", "secure", "httponly", "samesite", "version", "comment", "partitioned", "":
		default:
			if has {
				flush()
				pair = x
			}
		}
	}
	flush()
	return strings.Join(out, "; ")
}

func has(c *string) bool { return c == nil || *c != "none" }

// picture and sound report what a format holds. Often only one of the codecs
// is known, or none.
func (f format) picture() bool {
	if f.VCodec != nil {
		return *f.VCodec != "none"
	}
	switch f.Ext {
	case "m4a", "mp3", "aac", "opus", "ogg", "oga", "wav", "flac", "weba", "mhtml":
		return false
	}
	return true
}

func (f format) sound() bool { return has(f.ACodec) && f.Ext != "mhtml" }

func is(c *string, prefixes ...string) bool {
	for _, p := range prefixes {
		if c != nil && strings.HasPrefix(strings.ToLower(*c), p) {
			return true
		}
	}
	return false
}

// rank says how good a format is among those of the same height. Files that
// play everywhere win up to 1080p. Above that nobody offers them, and AV1 is
// half the size of the alternative.
func (f format) rank() float64 {
	r := 0.0
	switch {
	case is(f.VCodec, "avc", "h264"):
		r += 40
	case is(f.VCodec, "av01", "av1"):
		r += 30
	case is(f.VCodec, "vp9", "vp09"):
		r += 20
	case is(f.VCodec, "hev", "hvc", "h265"):
		r += 15
	}
	switch f.Protocol {
	case "http", "https":
		r += 100
	case "http_dash_segments":
		r += 50
	}
	if f.Range != "" && f.Range != "SDR" {
		r -= 35 // looks washed out on ordinary screens
	}
	if f.Size > 0 {
		r += 5
	}
	return r + min(f.Rate, 100_000)/1e5 + f.Prefer/1e3
}

func (f format) soundRank() float64 {
	r := -1000.0
	if f.Language != nil {
		r = *f.Language * 1000
	}
	if strings.HasSuffix(f.ID, "-drc") {
		r -= 200 // the same with flattened loudness
	}
	if f.Channels > 2 {
		r -= 100
	}
	switch f.Protocol {
	case "http", "https":
		r += 300
	case "http_dash_segments":
		r += 150
	}
	if is(f.ACodec, "mp4a.40.2", "aac") {
		r += 60 // goes into an MP4 that plays everywhere
	} else if is(f.ACodec, "mp4a") {
		r += 20
	} else if f.ACodec == nil {
		r -= 50 // may be something that few players know
	}
	return r + min(f.Rate, 1000)/50
}

// lines gives the number people know a quality by. An upright video of
// 1080x1920 is a 1080p video.
func (f format) lines() int {
	if f.Width > 0 && f.Width < f.Height {
		return int(f.Width)
	}
	return int(f.Height)
}

// qualities makes the choices for the user. Without a program to join picture
// and sound (merge) only complete files are offered.
func qualities(fs []format, merge bool, seconds float64) []Quality {
	var sound *format
	for i, f := range fs {
		if f.sound() && !f.picture() && !truth(f.Protected) && f.track() != nil {
			if sound == nil || f.soundRank() > sound.soundRank() {
				sound = &fs[i]
			}
		}
	}
	best := map[int]*format{}
	var order []int
	for i, f := range fs {
		if !f.picture() || truth(f.Protected) || f.track() == nil {
			continue
		}
		if !f.sound() && sound != nil && !merge {
			continue
		}
		n := f.lines()
		if best[n] == nil {
			order = append(order, n)
		}
		if b := best[n]; b == nil || f.rank() > b.rank() {
			best[n] = &fs[i]
		}
	}
	size := func(f *format) int64 {
		switch {
		case f == nil:
			return 0
		case f.Size > 0:
			return int64(f.Size)
		case f.Guess > 0:
			return int64(f.Guess)
		case f.Rate > 0 && seconds > 0:
			return int64(f.Rate * 125 * seconds)
		}
		return -1
	}
	var out []Quality
	// Highest first; what has no known height comes after the rest.
	for len(order) > 0 {
		at := 0
		for i, n := range order {
			if n > order[at] {
				at = i
			}
		}
		n := order[at]
		order = append(order[:at], order[at+1:]...)
		f := best[n]
		q := Quality{Pick: f.ID, Height: n, FPS: int(f.FPS + 0.5), Size: size(f), Rate: int(f.Rate * 1000), Video: f.track()}
		if !f.sound() && sound != nil {
			q.Audio, q.Pick = sound.track(), f.ID+"+"+sound.ID
			q.Rate += int(sound.Rate * 1000)
			if s := size(sound); q.Size > 0 && s > 0 {
				q.Size += s
			}
		}
		out = append(out, q)
	}
	if sound != nil {
		out = append(out, Quality{Pick: sound.ID, Sound: true, Size: size(sound), Rate: int(sound.Rate * 1000), Audio: sound.track()})
	}
	return out
}

// Find returns the quality picked earlier, or the nearest one if the site no
// longer offers it.
func (v *Video) Find(pick string, height int) Quality {
	for _, q := range v.Qualities {
		if q.Pick == pick {
			return q
		}
	}
	for _, q := range v.Qualities {
		if !q.Sound && q.Height > 0 && q.Height <= height {
			return q
		}
	}
	return v.Best(0)
}

// Best returns the highest quality, but not above limit lines (0 = no limit).
func (v *Video) Best(limit int) Quality {
	for _, q := range v.Qualities {
		if !q.Sound && (limit == 0 || q.Height <= limit) {
			return q
		}
	}
	// Everything is above the limit, or there is only sound.
	last := v.Qualities[0]
	for _, q := range v.Qualities {
		if !q.Sound {
			last = q
		}
	}
	return last
}

// SoundOnly returns the sound without the picture, or the smallest video if
// the site does not offer that.
func (v *Video) SoundOnly() Quality {
	last := v.Qualities[len(v.Qualities)-1]
	for _, q := range v.Qualities {
		if q.Sound {
			return q
		}
	}
	return last
}

// SoundExt is the file type for a quality that is sound only.
func (q Quality) SoundExt() string {
	if q.Audio == nil {
		return ""
	}
	switch c := strings.ToLower(q.Audio.Codec); {
	case strings.HasPrefix(c, "mp4a"), strings.HasPrefix(c, "aac"), q.Audio.Ext == "m4a", q.Audio.Ext == "mp4":
		return ".m4a"
	case strings.HasPrefix(c, "mp3"), q.Audio.Ext == "mp3":
		return ".mp3"
	case strings.HasPrefix(c, "opus"):
		return ".opus"
	}
	if e := path.Ext("x." + q.Audio.Ext); len(e) > 1 {
		return e
	}
	return ".m4a"
}
