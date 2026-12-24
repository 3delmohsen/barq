package engine

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PartSuffix marks a file that is still being downloaded.
const PartSuffix = ".barq"

var reserved = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

// SafeName turns any string into a single valid Windows file name. It never
// returns path separators, so a hostile server cannot escape the folder.
func SafeName(s string) string {
	if !utf8.ValidString(s) {
		s = latin1(s)
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 32 || r == 127:
			return -1
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return '_'
		case r == '\u202e' || r == '\u202d' || r == '\u200e' || r == '\u200f' || (r >= '\u2066' && r <= '\u2069'):
			return -1 // direction overrides can disguise the extension
		case unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r):
			return ' '
		}
		return r
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	ext := filepath.Ext(s)
	stem := strings.TrimSuffix(s, ext)
	if len([]rune(ext)) > 20 {
		stem, ext = s, ""
	}
	if r := []rune(stem); len(r) > 180 {
		stem = strings.TrimSpace(string(r[:180]))
	}
	first, _, _ := strings.Cut(stem, ".")
	if reserved[strings.ToLower(strings.TrimSpace(first))] {
		stem = "_" + stem
	}
	if stem+ext == "" {
		return "download"
	}
	return stem + ext
}

func latin1(s string) string {
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return string(r)
}

// NameFrom picks a file name from the response headers, then the URL.
func NameFrom(h http.Header, u *url.URL) string {
	name := dispositionName(h.Get("Content-Disposition"))
	if name == "" && u != nil {
		if base := path.Base(u.Path); base != "." && base != "/" {
			name = base
		}
		if filepath.Ext(name) == "" {
			// Links such as /get.php?file=report.pdf
			for _, k := range []string{"filename", "file", "name", "title"} {
				if v := u.Query().Get(k); filepath.Ext(v) != "" {
					name = path.Base(strings.ReplaceAll(v, `\`, "/"))
					break
				}
			}
		}
		if name == "" {
			name = u.Hostname()
		}
	}
	name = SafeName(name)
	if ct := extFor(h.Get("Content-Type")); ct != "" {
		switch strings.ToLower(filepath.Ext(name)) {
		case "", ".php", ".asp", ".aspx", ".jsp", ".cgi", ".do":
			if ct != ".html" || filepath.Ext(name) == "" {
				name = strings.TrimSuffix(name, filepath.Ext(name)) + ct
			}
		}
	}
	return name
}

func dispositionName(v string) string {
	if v == "" {
		return ""
	}
	if _, p, err := mime.ParseMediaType(v); err == nil && p["filename"] != "" {
		return decodeName(p["filename"])
	}
	// Many servers send names that are not valid header tokens.
	low := strings.ToLower(v)
	if i := strings.Index(low, "filename*="); i >= 0 {
		s, _, _ := strings.Cut(v[i+len("filename*="):], ";")
		if parts := strings.SplitN(strings.Trim(s, `" `), "'", 3); len(parts) == 3 {
			if d, err := url.PathUnescape(parts[2]); err == nil {
				return d
			}
		}
	}
	if i := strings.Index(low, "filename="); i >= 0 {
		s := strings.TrimSpace(v[i+len("filename="):])
		if strings.HasPrefix(s, `"`) {
			s, _, _ = strings.Cut(s[1:], `"`)
		} else {
			s, _, _ = strings.Cut(s, ";")
		}
		return decodeName(strings.TrimSpace(s))
	}
	return ""
}

func decodeName(s string) string {
	if strings.HasPrefix(s, "=?") {
		if d, err := new(mime.WordDecoder).DecodeHeader(s); err == nil {
			return d
		}
	}
	if strings.Contains(s, "%") {
		if d, err := url.PathUnescape(s); err == nil && utf8.ValidString(d) {
			return d
		}
	}
	return s
}

var typeExt = map[string]string{
	"application/zip": ".zip", "application/pdf": ".pdf", "application/x-7z-compressed": ".7z",
	"application/vnd.rar": ".rar", "application/x-rar-compressed": ".rar", "application/gzip": ".gz",
	"application/x-msdownload": ".exe", "application/vnd.android.package-archive": ".apk",
	"application/json": ".json", "text/html": ".html", "text/plain": ".txt", "text/csv": ".csv",
	"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "image/svg+xml": ".svg",
	"video/mp4": ".mp4", "video/webm": ".webm", "video/x-matroska": ".mkv", "video/quicktime": ".mov", "video/mp2t": ".ts",
	"audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/ogg": ".ogg", "audio/wav": ".wav", "audio/flac": ".flac",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
}

func extFor(contentType string) string {
	t, _, _ := mime.ParseMediaType(contentType)
	return typeExt[t]
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// numbered returns name, "name (1)", "name (2)"... keeping .tar.gz together.
func numbered(name string, n int) string {
	if n == 0 {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if strings.EqualFold(filepath.Ext(stem), ".tar") {
		ext = filepath.Ext(stem) + ext
		stem = strings.TrimSuffix(name, ext)
	}
	return stem + " (" + strconv.Itoa(n) + ")" + ext
}

// createPart reserves a free name in dir and creates its part file.
func createPart(dir, name string) (*os.File, string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	for n := 0; ; n++ {
		cand := numbered(name, n)
		if exists(filepath.Join(dir, cand)) {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, cand+PartSuffix), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		return f, cand, err
	}
}
