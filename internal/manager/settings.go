package manager

import (
	"path/filepath"
	"strings"
	"time"
)

type Proxy struct {
	Mode string `json:"mode"` // system, none, manual, pac
	URL  string `json:"url"`
}

type Schedule struct {
	On   bool   `json:"on"`
	From string `json:"from"` // "HH:MM"
	To   string `json:"to"`
	Days []int  `json:"days"` // 0 = Sunday; the day the window opens
}

type Settings struct {
	Lang          string   `json:"lang"`  // ar, en
	Theme         string   `json:"theme"` // system, light, dark
	Dir           string   `json:"dir"`
	UseCategories bool     `json:"useCategories"`
	MaxActive     int      `json:"maxActive"`
	Conns         int      `json:"conns"` // 0 = automatic
	LimitOn       bool     `json:"limitOn"`
	Limit         int64    `json:"limit"` // bytes per second
	Ask           bool     `json:"ask"`   // ask before downloads that come from the browser
	Catch         bool     `json:"catch"` // take over browser downloads
	Peek          bool     `json:"peek"`  // show the mini window when one arrives
	CatchMinKB    int64    `json:"catchMinKB"`
	SkipSites     []string `json:"skipSites"`
	Clipboard     bool     `json:"clipboard"`
	Notify        bool     `json:"notify"`
	Autostart     bool     `json:"autostart"`
	Remote        bool     `json:"remote"` // page for the phone
	Proxy         Proxy    `json:"proxy"`
	Schedule      Schedule `json:"schedule"`
	FFmpeg        string   `json:"ffmpeg"`
	Welcomed      bool     `json:"welcomed"`
	UploadKB      int64    `json:"uploadKB"`     // given to others per second while a torrent runs, 0 = nothing
	HTTP3         bool     `json:"http3"`        // try it with servers that offer it
	OpenTorrents  bool     `json:"openTorrents"` // Windows opens magnet links and .torrent files with us
	Updates       bool     `json:"updates"`      // look for newer versions of Barq
}

func (s *Settings) upload() int64 { return s.UploadKB << 10 }

func defaults() Settings {
	return Settings{
		Lang: "ar", Theme: "system", Dir: downloadsDir(), UseCategories: true,
		MaxActive: 3, Limit: 2 << 20, Catch: true, Peek: true, CatchMinKB: 1024, Notify: true,
		SkipSites: []string{}, Proxy: Proxy{Mode: "system"}, UploadKB: 256, Updates: true,
		Schedule: Schedule{From: "02:00", To: "08:00", Days: []int{0, 1, 2, 3, 4, 5, 6}},
	}
}

// clean repairs values that would break something.
func (s *Settings) clean() {
	d := defaults()
	if s.Lang != "en" {
		s.Lang = "ar"
	}
	if s.Theme != "light" && s.Theme != "dark" {
		s.Theme = "system"
	}
	if !filepath.IsAbs(s.Dir) {
		s.Dir = d.Dir
	}
	s.MaxActive = min(max(s.MaxActive, 1), 20)
	s.Conns = min(max(s.Conns, 0), 64)
	s.Limit = max(s.Limit, 10<<10)
	s.CatchMinKB = max(s.CatchMinKB, 0)
	s.UploadKB = min(max(s.UploadKB, 0), 1<<20)
	switch s.Proxy.Mode {
	case "none", "manual", "pac":
	default:
		s.Proxy.Mode = "system"
	}
	if _, ok := clock(s.Schedule.From); !ok {
		s.Schedule.From = d.Schedule.From
	}
	if _, ok := clock(s.Schedule.To); !ok {
		s.Schedule.To = d.Schedule.To
	}
	if s.SkipSites == nil {
		s.SkipSites = []string{}
	}
	if s.Schedule.Days == nil {
		s.Schedule.Days = []int{}
	}
}

func clock(s string) (minutes int, ok bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil
}

// Open reports whether the queue may run at the given time. A window such as
// 22:00-06:00 crosses midnight and belongs to the day it opened.
func (s Schedule) Open(now time.Time) bool {
	if !s.On {
		return true
	}
	from, ok1 := clock(s.From)
	to, ok2 := clock(s.To)
	if !ok1 || !ok2 {
		return true
	}
	has := func(d time.Weekday) bool {
		for _, x := range s.Days {
			if time.Weekday(x) == d {
				return true
			}
		}
		return false
	}
	at := now.Hour()*60 + now.Minute()
	switch {
	case from == to:
		return has(now.Weekday())
	case from < to:
		return has(now.Weekday()) && at >= from && at < to
	case at >= from:
		return has(now.Weekday())
	case at < to:
		return has((now.Weekday() + 6) % 7)
	}
	return false
}

// Categories in display order. The key doubles as the folder name.
var Categories = []string{"Video", "Music", "Images", "Documents", "Programs", "Compressed", "Other"}

var byExt = map[string]string{}

func init() {
	for cat, list := range map[string]string{
		"Video":      "mp4 mkv avi mov wmv flv webm m4v mpg mpeg ts m2ts 3gp vob ogv m3u8",
		"Music":      "mp3 wav flac aac ogg m4a wma opus aiff mid",
		"Images":     "jpg jpeg png gif webp bmp svg tif tiff heic avif psd ai ico",
		"Documents":  "pdf doc docx xls xlsx ppt pptx txt rtf csv epub mobi odt ods md json xml",
		"Programs":   "exe msi msix apk appx bat cmd ps1 jar dmg pkg deb rpm iso img",
		"Compressed": "zip rar 7z tar gz bz2 xz zst cab tgz",
	} {
		for _, e := range strings.Fields(list) {
			byExt["."+e] = cat
		}
	}
}

func CategoryOf(name string) string {
	if c := byExt[strings.ToLower(filepath.Ext(name))]; c != "" {
		return c
	}
	return "Other"
}
