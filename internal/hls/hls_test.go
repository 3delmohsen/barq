package hls

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"barq/internal/engine"
	"barq/internal/testsrv"
)

func encrypt(b, key []byte, seq uint64) []byte {
	pad := aes.BlockSize - len(b)%aes.BlockSize
	b = append(bytes.Clone(b), bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], seq)
	c, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(b, b)
	return b
}

func TestDownloadEncryptedPlaylist(t *testing.T) {
	t.Parallel()
	const parts = 30
	data := testsrv.Data(parts*50_000, 1)
	key := testsrv.Data(16, 2)
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nlow.m3u8\n"+
			"#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080,CODECS=\"avc1.640028,mp4a.40.2\"\nhd/index.m3u8?t=1\n")
	})
	mux.HandleFunc("/hd/index.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		var b strings.Builder
		b.WriteString("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:7\n#EXT-X-KEY:METHOD=AES-128,URI=\"../key\"\n")
		for i := range parts {
			fmt.Fprintf(&b, "#EXTINF:4.0,\nseg/%d\n", i)
		}
		b.WriteString("#EXT-X-ENDLIST\n")
		fmt.Fprint(w, b.String())
	})
	mux.HandleFunc("/key", func(w http.ResponseWriter, _ *http.Request) { w.Write(key) })
	mux.HandleFunc("/hd/seg/{n}", func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1)%7 == 0 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var n int
		fmt.Sscan(r.PathValue("n"), &n)
		w.Write(encrypt(data[n*50_000:(n+1)*50_000], key, uint64(7+n)))
	})
	s := httptest.NewServer(mux)
	defer s.Close()

	c := engine.NewClient(nil)
	vs, err := Inspect(context.Background(), c, s.URL+"/master.m3u8", nil)
	if err != nil || len(vs) != 2 || vs[0].Height != 1080 {
		t.Fatalf("qualities: %+v, %v", vs, err)
	}
	j := &Job{Client: c, Headers: http.Header{}, URL: vs[0].URL, Dir: t.TempDir(), Name: "فيديو [1080p]"}
	p, err := j.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, data) {
		t.Fatalf("content differs: %d of %d bytes", len(got), len(data))
	}
	if _, err := os.Stat(j.WorkDir()); !os.IsNotExist(err) {
		t.Fatal("temporary files left behind")
	}
}

// TestContinues stops a video in the middle; the pieces already on the disk
// must not be downloaded again.
func TestContinues(t *testing.T) {
	t.Parallel()
	const parts, size = 60, 20_000
	data := testsrv.Data(parts*size, 3)
	var hits atomic.Int64
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	mux := http.NewServeMux()
	mux.HandleFunc("/v.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "#EXTM3U\n")
		for i := range parts {
			fmt.Fprintf(w, "#EXTINF:4.0,\nseg/%d\n", i)
		}
		fmt.Fprint(w, "#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/seg/{n}", func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 25 {
			stop()
		}
		var n int
		fmt.Sscan(r.PathValue("n"), &n)
		w.Write(data[n*size : (n+1)*size])
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	dir := t.TempDir()
	job := func() *Job {
		return &Job{Client: engine.NewClient(nil), Headers: http.Header{}, URL: s.URL + "/v.m3u8", Dir: dir, Name: "v", Conns: 4}
	}
	first := job()
	if _, err := first.Run(ctx); err == nil {
		t.Fatal("was not stopped")
	}
	have, _ := filepath.Glob(filepath.Join(first.WorkDir(), "v-??????"))
	if len(have) < 10 || len(have) >= parts {
		t.Fatalf("%d pieces on the disk", len(have))
	}
	hits.Store(1000)
	p, err := job().Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
	if again := int(hits.Load() - 1000); again != parts-len(have) {
		t.Fatalf("asked for %d pieces, %d were missing", again, parts-len(have))
	}
}

func TestRefusesProtectedAndLive(t *testing.T) {
	t.Parallel()
	base, _ := url.Parse("https://example.com/a/")
	for _, k := range []string{`METHOD=SAMPLE-AES,URI="skd://x"`, `METHOD=AES-128,URI="k",KEYFORMAT="com.widevine"`} {
		if _, err := parseMedia("#EXTM3U\n#EXT-X-KEY:"+k+"\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST", base); err != ErrProtected {
			t.Errorf("%s: %v", k, err)
		}
	}
	m, err := parseMedia("#EXTM3U\n#EXTINF:1,\na.ts\n", base)
	if err != nil || m.ended {
		t.Errorf("live playlist not recognised: %+v %v", m, err)
	}
	if _, err := parseMedia("#EXTM3U\n#EXTINF:1,\nfile:///C:/secret.txt\n#EXT-X-ENDLIST", base); err == nil {
		t.Error("playlist may point at local files")
	}
}

// TestRealVideo makes a short video with separate sound and puts it back
// together, checking the result with ffprobe.
func TestRealVideo(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	src := t.TempDir()
	cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=6", "-f", "lavfi", "-i", "sine=duration=6",
		"-map", "0:v", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-f", "hls", "-hls_time", "1", "-hls_list_size", "0",
		"-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "vinit.mp4", "v.m3u8",
		"-map", "1:a", "-c:a", "aac", "-f", "hls", "-hls_time", "1", "-hls_list_size", "0", "a.m3u8")
	cmd.Dir = src // ffmpeg writes the init file next to its working directory
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	master := "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"g\",NAME=\"ar\",DEFAULT=YES,URI=\"a.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360,AUDIO=\"g\"\nv.m3u8\n"
	if err := os.WriteFile(filepath.Join(src, "master.m3u8"), []byte(master), 0o644); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.FileServer(http.Dir(src)))
	defer s.Close()
	c := engine.NewClient(nil)
	vs, err := Inspect(context.Background(), c, s.URL+"/master.m3u8", nil)
	if err != nil || len(vs) != 1 || vs[0].Audio == "" {
		t.Fatalf("%+v %v", vs, err)
	}
	j := &Job{Client: c, Headers: http.Header{}, URL: vs[0].URL, Audio: vs[0].Audio, Dir: t.TempDir(), Name: "clip", FFmpeg: ff}
	p, err := j.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	info, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type:format=duration", "-of", "csv=p=0", p).CombinedOutput()
	if err != nil || !strings.Contains(string(info), "video") || !strings.Contains(string(info), "audio") || !strings.Contains(string(info), "6.0") {
		t.Fatalf("ffprobe: %v\n%s", err, info)
	}
}
