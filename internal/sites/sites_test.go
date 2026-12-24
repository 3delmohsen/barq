package sites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"barq/internal/engine"
)

// The test program plays yt-dlp: it prints what the "page" at the link says.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--ignore-config" {
		fake(os.Args[len(os.Args)-1])
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "--child" {
		for {
			f, _ := os.OpenFile(os.Args[2], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			fmt.Fprint(f, ".")
			f.Close()
			time.Sleep(30 * time.Millisecond)
		}
	}
	os.Exit(m.Run())
}

func fake(link string) {
	u, _ := url.Parse(link)
	if beat := u.Query().Get("beat"); beat != "" {
		_ = exec.Command(os.Args[0], "--child", beat).Run()
		return
	}
	if u.Path == "/args" {
		in, _ := io.ReadAll(os.Stdin)
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"title": strings.Join(os.Args[1:], " ") + " | " + string(in),
			"formats": []any{map[string]any{"format_id": "1", "url": "http://h/1", "protocol": "http"}}})
		return
	}
	resp, err := http.Get(link)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprint(os.Stderr, "WARNING: something else\n"+string(b)+"\n")
		os.Exit(1)
	}
	os.Stdout.Write(b)
}

func TestKnown(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]bool{
		"https://www.youtube.com/watch?v=aqz-KE-bpKQ": true, "https://youtu.be/aqz-KE-bpKQ?si=1": true, "https://m.youtube.com/shorts/abc": true,
		"https://www.youtube.com/playlist?list=PL1": true, "https://www.youtube.com/": false, "https://www.youtube.com/feed/history": false,
		"https://www.facebook.com/watch/?v=1": true, "https://www.facebook.com/reel/1": true, "https://www.facebook.com/someone": false,
		"https://www.facebook.com/page/videos/123/": true, "https://www.instagram.com/reel/Cx/": true, "https://www.instagram.com/someone/": false,
		"https://www.tiktok.com/@a.b/video/123": true, "https://vm.tiktok.com/ZMabcdefg/": true, "https://www.tiktok.com/@a.b": false,
		"https://x.com/a/status/123": true, "https://x.com/a": false, "https://vimeo.com/76979871": true, "https://vimeo.com/about": false,
		"https://evilyoutube.com/watch?v=1": false, "https://youtube.com.evil.test/watch?v=1": false, "ftp://youtube.com/watch?v=1": false,
		"https://example.com/watch": false, "magnet:?xt=urn:btih:1": false, "https://clips.twitch.tv/Abc": true, "https://www.twitch.tv/someone": false,
	} {
		if Known(link) != want {
			t.Errorf("%s: %v", link, !want)
		}
	}
}

// A page shaped like the ones YouTube gives: picture and sound apart, the same
// height in several formats, dubbed and flattened sound, picture sheets.
const page = `{"id":"abc","title":" فيديو: تجربة? ","extractor_key":"Youtube","duration":100,"live_status":"not_live","_type":"video","formats":[
{"format_id":"sb0","ext":"mhtml","protocol":"mhtml","url":"https://h/sb","vcodec":"none","acodec":"none","width":320,"height":180},
{"format_id":"140","ext":"m4a","protocol":"https","url":"https://h/140","vcodec":"none","acodec":"mp4a.40.2","filesize":1000,"tbr":129,"audio_channels":2,"language_preference":10},
{"format_id":"140-drc","ext":"m4a","protocol":"https","url":"https://h/140d","vcodec":"none","acodec":"mp4a.40.2","filesize":1000,"tbr":130,"audio_channels":2,"language_preference":10},
{"format_id":"140-1","ext":"m4a","protocol":"https","url":"https://h/1401","vcodec":"none","acodec":"mp4a.40.2","filesize":1000,"tbr":131,"audio_channels":2,"language_preference":-1},
{"format_id":"233","ext":"mp4","protocol":"m3u8_native","url":"https://h/233","vcodec":"none","acodec":null},
{"format_id":"773","ext":"m4a","protocol":"https","url":"https://h/773","vcodec":null,"acodec":null,"filesize":26687260,"tbr":336},
{"format_id":"258","ext":"m4a","protocol":"https","url":"https://h/258","vcodec":"none","acodec":"mp4a.40.2","filesize":3000,"tbr":387,"audio_channels":6,"language_preference":10},
{"format_id":"251","ext":"webm","protocol":"https","url":"https://h/251","vcodec":"none","acodec":"opus","filesize":1100,"tbr":128,"audio_channels":2,"language_preference":10},
{"format_id":"312","ext":"mp4","protocol":"m3u8_native","url":"https://h/312","vcodec":"avc1.64002A","acodec":"none","width":1920,"height":1080,"tbr":7206},
{"format_id":"299","ext":"mp4","protocol":"https","url":"https://h/299","vcodec":"avc1.64002A","acodec":"none","width":1920,"height":1080,"fps":59.94,"filesize":28000,"tbr":3557,
 "http_headers":{"User-Agent":"UA","X-Bad":"a\nb"},"cookies":"a=1; Domain=.h; Path=/; Secure; b=\"2=3\"; Domain=other.test; Path=/","downloader_options":{"http_chunk_size":10485760}},
{"format_id":"303","ext":"webm","protocol":"https","url":"https://h/303","vcodec":"vp9","acodec":"none","width":1920,"height":1080,"filesize":26000,"tbr":3289},
{"format_id":"400","ext":"mp4","protocol":"https","url":"https://h/400","vcodec":"av01.0.12M.08","acodec":"none","width":2560,"height":1440,"filesize":32000,"tbr":4110},
{"format_id":"700","ext":"mp4","protocol":"https","url":"https://h/700","vcodec":"av01.0.12M.10","acodec":"none","width":2560,"height":1440,"filesize":35000,"tbr":5110,"dynamic_range":"HDR10"},
{"format_id":"308","ext":"webm","protocol":"https","url":"https://h/308","vcodec":"vp9","acodec":"none","width":2560,"height":1440,"filesize":52000,"tbr":6579},
{"format_id":"18","ext":"mp4","protocol":"https","url":"https://h/18","vcodec":"avc1.42001E","acodec":"mp4a.40.2","width":640,"height":360,"tbr":379},
{"format_id":"9","ext":"mp4","protocol":"https","url":"https://h/9","vcodec":"avc1.42001E","acodec":"none","width":640,"height":480,"has_drm":true}]}`

func TestQualities(t *testing.T) {
	t.Parallel()
	v, _, err := parse([]byte(page), true)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, q := range v.Qualities {
		got += fmt.Sprintf("%s/%d/%d/%d ", q.Pick, q.Height, q.FPS, q.Size)
	}
	if want := "400+140/1440/0/33000 299+140/1080/60/29000 18/360/0/4737500 140/0/0/1000 "; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	q := v.Find("299+140", 1080)
	if h := q.Video.Headers; h["Cookie"] != "a=1" || h["User-Agent"] != "UA" || h["X-Bad"] != "" {
		t.Errorf("headers %q", h)
	}
	if q.Video.Chunk != 10485760 || q.Audio == nil || q.Audio.ID != "140" {
		t.Errorf("%+v", q)
	}
	if v.Best(1080).Height != 1080 || v.Best(0).Height != 1440 || v.Best(100).Height != 360 {
		t.Error("best")
	}
	if v.Find("gone", 720).Height != 360 || v.Find("gone", 1440).Height != 1440 || !v.Find("140", 0).Sound {
		t.Error("nearest")
	}
	if last := v.Qualities[3]; last.SoundExt() != ".m4a" {
		t.Error(last.SoundExt())
	}
	// Most pages say nothing certain about the language.
	v, _, _ = parse([]byte(strings.ReplaceAll(page, `"language_preference":10`, `"language_preference":-1`)), true)
	if a := v.Qualities[0].Audio.ID; a != "140-1" && a != "140" {
		t.Error("sound", a)
	}
	// Without ffmpeg only the complete file and the sound are of use.
	v, _, _ = parse([]byte(page), false)
	if len(v.Qualities) != 2 || v.Qualities[0].Pick != "18" || !v.Qualities[1].Sound {
		t.Errorf("%+v", v.Qualities)
	}
}

func TestOtherAnswers(t *testing.T) {
	t.Parallel()
	for in, code := range map[string]engine.Code{
		`{"title":"x","is_live":true,"formats":[]}`:                                                         engine.CodeLive,
		`{"title":"x","live_status":"is_upcoming"}`:                                                         engine.CodeLive,
		`{"title":"x","_has_drm":true,"formats":[]}`:                                                        engine.CodeProtected,
		`{"title":"x","formats":[{"format_id":"1","url":"https://h/1","protocol":"https","has_drm":true}]}`: engine.CodeProtected,
		`{"title":"x","formats":[{"format_id":"1","url":"rtmp://h/1","protocol":"rtmp"}]}`:                  CodeNoVideo,
		`{"title":"x","formats":[{"format_id":"1","url":"file:///c:/secret","protocol":"https"}]}`:          CodeNoVideo,
		`{"_type":"playlist","entries":[]}`:                                                                 CodeNoVideo,
		`{"_type":"playlist","entries":[{"url":"file:///c:/secret"}]}`:                                      CodeNoVideo,
		`nonsense`: CodeSite,
	} {
		if v, _, err := parse([]byte(in), true); engine.CodeOf(err) != code || err == nil {
			t.Errorf("%s: %+v %v", in, v, err)
		}
	}
	_, list, err := parse([]byte(`{"_type":"playlist","entries":[{"_type":"url","url":"https://y/1","title":"one"},{"url":"javascript:1"},{"url":"https://y/2"}]}`), true)
	if err != nil || len(list) != 2 || list[0] != (Entry{"https://y/1", "one"}) {
		t.Errorf("%v %v", list, err)
	}
	// Upright video, a whole file of unknown format, and pieces with a base.
	v, _, err := parse([]byte(`{"title":"x","formats":[
		{"format_id":"a","url":"https://h/a.mp4","ext":"mp4","protocol":"https"},
		{"format_id":"b","url":"https://h/b","ext":"mp4","protocol":"https","width":1080,"height":1920,"vcodec":"avc1","acodec":"mp4a"},
		{"format_id":"c","url":"https://h/c.mpd","ext":"mp4","protocol":"http_dash_segments","height":720,"vcodec":"avc1","acodec":"none","fragment_base_url":"https://h/p/","fragments":[{"path":"init"},{"url":"https://h/z/1"}]}]}`), true)
	if err != nil || len(v.Qualities) != 3 || v.Qualities[0].Height != 1080 || v.Qualities[1].Video.Parts[0] != "https://h/p/init" || v.Qualities[2].Pick != "a" {
		t.Fatalf("%+v %v", v, err)
	}
	// A page of no known site, with one video in it.
	v, _, err = parse([]byte(`{"_type":"playlist","title":"Film","extractor_key":"Generic","entries":[{"title":"Film (1)","extractor_key":"HTML5MediaEmbed","formats":[{"format_id":"0","url":"https://h/a.mp4","ext":"mp4","protocol":"https"}]}]}`), true)
	if err != nil || v.Title != "Film" || v.Site != "" {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestReasons(t *testing.T) {
	t.Parallel()
	for note, code := range map[string]engine.Code{
		"ERROR: [youtube] abc: Private video. Sign in if you've been granted access to this video":                            CodeSignIn,
		"ERROR: [youtube] abc: Sign in to confirm your age. This video may be inappropriate for some users. Use --cookies":    CodeSignIn,
		"ERROR: [youtube] abc: Sign in to confirm you’re not a bot. This helps protect our community. Use --cookies":          CodeRobot,
		"ERROR: [x] y: Unable to download JSON metadata: HTTP Error 429: Too Many Requests":                                   CodeRobot,
		"ERROR: Unsupported URL: https://example.com/":                                                                        CodeNoVideo,
		"ERROR: [DRM] The requested site is known to use DRM protection.":                                                     engine.CodeProtected,
		"ERROR: [generic] x: Unable to download webpage: [Errno 11001] getaddrinfo failed (caused by TransportError)":         engine.CodeNetwork,
		"ERROR: [youtube] abc: The uploader has not made this video available in your country; please report this issue on x": CodeSite,
		"ERROR: [youtube] abc: This live event will begin in 3 hours.":                                                        engine.CodeLive,
		"": CodeSite,
	} {
		err := explain("WARNING: old\n"+note, errors.New("exit status 1"))
		if engine.CodeOf(err) != code || strings.Contains(err.Error(), "please report") || strings.Contains(err.Error(), "--cookies") {
			t.Errorf("%q: %v", note, err)
		}
	}
}

func TestRead(t *testing.T) {
	t.Parallel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/no" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, "ERROR: [generic] Unsupported URL: x")
			return
		}
		io.WriteString(w, page)
	}))
	defer s.Close()
	tool := Tool{Exe: os.Args[0], JS: []string{`node:C:\x y\node.exe`}, Cache: t.TempDir()}
	v, _, err := tool.Read(context.Background(), s.URL+"/watch", "", true)
	if err != nil || v.Title != "فيديو: تجربة?" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, _, err = tool.Read(context.Background(), s.URL+"/no", "", true); engine.CodeOf(err) != CodeNoVideo {
		t.Fatal(err)
	}
	if _, _, err = tool.Read(context.Background(), "--exec=calc", "", true); engine.CodeOf(err) != engine.CodeBadLink {
		t.Fatal(err)
	}
	if _, _, err = (Tool{}).Read(context.Background(), s.URL, "", true); engine.CodeOf(err) != CodeNoTool {
		t.Fatal(err)
	}
	// What it is told. A proxy password must not show up in the list of
	// running programs, which everybody on the computer can read.
	if v, _, err = tool.Read(context.Background(), s.URL+"/args", "http://me:TOPSECRET@p.test:1", true); err != nil {
		t.Fatal(err)
	}
	said, stdin, _ := strings.Cut(v.Title, " | ")
	if !strings.Contains(said, "--no-remote-components") || !strings.Contains(said, "--no-plugin-dirs") || !strings.Contains(said, "-- "+s.URL) ||
		strings.Contains(said, "TOPSECRET") || !strings.Contains(stdin, `--proxy "http://me:TOPSECRET@p.test:1"`) {
		t.Error(v.Title)
	}
}

// TestCancel: yt-dlp starts further programs, and none may stay behind.
func TestCancel(t *testing.T) {
	t.Parallel()
	beat := filepath.Join(t.TempDir(), "beat")
	size := func() int64 {
		fi, err := os.Stat(beat)
		if err != nil {
			return 0
		}
		return fi.Size()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := Tool{Exe: os.Args[0]}.Read(ctx, "http://127.0.0.1/?beat="+url.QueryEscape(beat), "", true)
		done <- err
	}()
	for i := 0; size() < 3; i++ {
		if i > 500 {
			t.Fatal("the helper never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("still waiting after the user cancelled")
	}
	time.Sleep(100 * time.Millisecond)
	n := size()
	time.Sleep(300 * time.Millisecond)
	if size() != n {
		t.Fatal("a helper program is still running")
	}
}
