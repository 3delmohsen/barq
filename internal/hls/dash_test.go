package hls

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"barq/internal/engine"
)

// pics is a checksum of every decoded picture. ffmpeg never ends on some
// manifests, so there is a time limit.
func pics(t *testing.T, ff, src string, track int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ff, "-hide_banner", "-loglevel", "error", "-i", src, "-map", fmt.Sprintf("0:v:%d", track), "-f", "md5", "-").Output() // warnings go elsewhere
	if err != nil || len(out) == 0 {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// TestRealDASH downloads videos that ffmpeg packed in several ways and
// compares every decoded picture with the original.
func TestRealDASH(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	for name, c := range map[string]struct {
		video, audio string
		opts         []string
		fix          func(string) string
	}{
		"timeline":    {"libx264", "aac", []string{"-use_timeline", "1"}, nil},
		"numbers":     {"libx264", "aac", []string{"-use_timeline", "0"}, nil},
		"single file": {"libx264", "aac", []string{"-single_file", "1"}, nil},
		"whole file": {"libx264", "aac", []string{"-single_file", "1"}, func(m string) string {
			// The way most on-demand videos are published: only the address.
			return regexp.MustCompile(`(?s)<SegmentList.*?</SegmentList>`).ReplaceAllString(m, `<SegmentBase indexRange="0-1"/>`)
		}},
		"webm": {"libvpx-vp9", "libopus", []string{"-dash_segment_type", "webm"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := t.TempDir()
			args := []string{"-hide_banner", "-loglevel", "error",
				"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=5", "-f", "lavfi", "-i", "sine=duration=5",
				"-map", "0:v", "-map", "0:v", "-map", "1:a", "-c:v", c.video, "-c:a", c.audio, "-g", "25",
				"-b:v:0", "500k", "-b:v:1", "150k", "-s:v:1", "320x180", "-adaptation_sets", "id=0,streams=v id=1,streams=a", "-seg_duration", "1"}
			if c.video == "libx264" {
				args = append(args, "-preset", "ultrafast")
			} else {
				args = append(args, "-deadline", "realtime", "-cpu-used", "8")
			}
			cmd := exec.Command(ff, append(append(args, c.opts...), "-f", "dash", "m.mpd")...)
			cmd.Dir = src
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if c.fix != nil {
				f := filepath.Join(src, "m.mpd")
				b, _ := os.ReadFile(f)
				if err := os.WriteFile(f, []byte(c.fix(string(b))), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := httptest.NewServer(http.FileServer(http.Dir(src)))
			defer s.Close()
			cl := engine.NewClient(nil)
			vs, err := Inspect(context.Background(), cl, s.URL+"/m.mpd", nil)
			if err != nil || len(vs) != 2 || vs[0].Height != 360 || vs[1].Height != 180 || vs[0].Audio == "" {
				t.Fatalf("%+v %v", vs, err)
			}
			for i, v := range vs {
				j := &Job{Client: cl, Headers: http.Header{}, URL: v.URL, Audio: v.Audio, Dir: t.TempDir(), Name: "clip", FFmpeg: ff}
				p, err := j.Run(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				info, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,height:format=duration", "-of", "csv=p=0", p).CombinedOutput()
				if err != nil || !strings.Contains(string(info), fmt.Sprint(v.Height)) || !strings.Contains(string(info), "audio") || !strings.Contains(string(info), "5.0") {
					t.Fatalf("ffprobe: %v\n%s", err, info)
				}
				want, track := filepath.Join(src, "m.mpd"), i
				if one, _ := filepath.Glob(filepath.Join(src, fmt.Sprintf("m-stream%d.*", i))); len(one) == 1 {
					want, track = one[0], 0
				}
				if a, b := pics(t, ff, p, 0), pics(t, ff, want, track); a != b {
					t.Fatalf("pictures differ: %s %s", a, b)
				}
			}
		})
	}
}

func TestMPDAddresses(t *testing.T) {
	base, _ := url.Parse("https://a.com/v/m.mpd?t=1")
	parse := func(body string) ([]string, error) {
		ts, err := parseMPD(body, base)
		if err != nil {
			return nil, err
		}
		m, err := ts[0].media(context.Background(), nil, nil)
		if err != nil {
			return nil, err
		}
		var out []string
		if m.init != nil {
			out = append(out, m.init.uri)
		}
		for _, p := range m.parts {
			out = append(out, p.uri)
		}
		return out, nil
	}
	head := `<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT1M0.5S">`
	for body, want := range map[string]string{
		// Attributes from three levels, padded numbers, a base address.
		head + `<BaseURL>../b/</BaseURL><Period><AdaptationSet mimeType="video/mp4"><SegmentTemplate timescale="10" duration="200" startNumber="0" initialization="$RepresentationID$/i.mp4"/>
			<Representation id="v$1" bandwidth="9"><SegmentTemplate media="$RepresentationID$/$Number%03d$-$Bandwidth$-$$.m4s"/></Representation></AdaptationSet></Period></MPD>`: "https://a.com/b/v$1/i.mp4 https://a.com/b/v$1/000-9-$.m4s https://a.com/b/v$1/001-9-$.m4s https://a.com/b/v$1/002-9-$.m4s https://a.com/b/v$1/003-9-$.m4s",
		// A timeline with a gap, a repeat, and an open end.
		head + `<Period duration="PT10S"><AdaptationSet contentType="video"><Representation id="1"><SegmentTemplate media="t$Time$"><SegmentTimeline>
			<S t="2" d="2" r="1"/><S t="7" d="1" r="-1"/></SegmentTimeline></SegmentTemplate></Representation></AdaptationSet></Period></MPD>`: "https://a.com/v/t2 https://a.com/v/t4 https://a.com/v/t7 https://a.com/v/t8 https://a.com/v/t9",
	} {
		got, err := parse(body)
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%v\n got %v\nwant %s", err, got, want)
		}
	}
	set := `<Period><AdaptationSet mimeType="video/mp4">%s<Representation id="1"><SegmentTemplate media="%s" duration="%s"/></Representation></AdaptationSet></Period></MPD>`
	for body, want := range map[string]error{
		head + fmt.Sprintf(set, `<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011"/>`, "$Number$", "10"): ErrProtected,
		strings.Replace(head, "static", "dynamic", 1) + fmt.Sprintf(set, "", "$Number$", "10"):                           ErrLive,
		head + `<Period/><Period/></MPD>`: errDASH,
		strings.Replace(head, "PT1M0.5S", "P9999D", 1) + fmt.Sprintf(set, "", "$Number$", "1"): errDASH, // hundreds of millions of pieces
	} {
		if _, err := parse(body); !errors.Is(err, want) {
			t.Errorf("%.60s…: %v, want %v", body[len(head):], err, want)
		}
	}
	if _, err := parse(head + fmt.Sprintf(set, "", "file:///C:/secret$Number$", "10")); err == nil {
		t.Error("a manifest may point at local files")
	}
}
