package testsrv

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// SeedFile is a file inside a torrent. A torrent of one file without a path
// is a single file.
type SeedFile struct {
	Path []string
	Data []byte
}

// Seeder is somebody on this computer who has a torrent and gives it away.
// Nobody outside this computer can reach it, and it asks nobody.
type Seeder struct {
	Magnet  string
	File    []byte // the .torrent, it names a tracker that knows the seeder
	tracker *httptest.Server
	t       *torrent.Torrent
	cl      *torrent.Client
	disk    storage.ClientImplCloser
}

// Seed keeps the data in the folder dir. The magnet link tells where the
// seeder can be found.
func Seed(dir, name string, files ...SeedFile) (*Seeder, error) {
	const piece = 256 << 10
	info := metainfo.Info{Name: name, PieceLength: piece}
	var all []byte
	for _, f := range files {
		all = append(all, f.Data...)
		if len(files) == 1 && f.Path == nil {
			info.Length = int64(len(f.Data))
		} else {
			info.Files = append(info.Files, metainfo.FileInfo{Path: f.Path, Length: int64(len(f.Data))})
		}
	}
	for at := 0; at < len(all); at += piece {
		h := sha1.Sum(all[at:min(at+piece, len(all))])
		info.Pieces = append(info.Pieces, h[:]...)
	}
	raw, err := bencode.Marshal(info)
	if err != nil {
		return nil, err
	}
	c := torrent.NewDefaultClientConfig()
	c.ListenHost, c.ListenPort, c.NoDHT, c.Seed, c.NoDefaultPortForwarding, c.DisableWebtorrent = torrent.LoopbackListenHost, 0, true, true, true, true
	n := 0
	s := &Seeder{disk: storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: dir, FilePathMaker: func(storage.FilePathMakerOpts) string {
		n++ // any name will do, and some of the tests use impossible ones
		if n <= len(files) {
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprint(n)), files[n-1].Data, 0o600)
		}
		return fmt.Sprint(n)
	}})}
	c.DefaultStorage = s.disk
	if s.cl, err = torrent.NewClient(c); err != nil {
		return nil, err
	}
	s.tracker = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		peer := binary.BigEndian.AppendUint16([]byte{127, 0, 0, 1}, uint16(s.cl.LocalPort()))
		_, _ = fmt.Fprintf(w, "d8:intervali60e5:peers6:%se", peer)
	}))
	mi := metainfo.MetaInfo{InfoBytes: raw}
	if s.t, err = s.cl.AddTorrent(&mi); err == nil {
		err = s.t.VerifyData()
	}
	if err == nil && s.t.BytesCompleted() != int64(len(all)) {
		err = errors.New("the seeder does not have everything")
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	var b bytes.Buffer
	mi.Announce = s.tracker.URL + "/announce"
	_ = mi.Write(&b)
	s.File = b.Bytes()
	s.Magnet = fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s&x.pe=127.0.0.1:%d", mi.HashInfoBytes().HexString(), url.QueryEscape(name), s.cl.LocalPort())
	return s, nil
}

// Given is how much was sent to others.
func (s *Seeder) Given() int64 {
	st := s.t.Stats()
	return st.BytesWrittenData.Int64()
}

func (s *Seeder) Close() {
	s.tracker.Close()
	s.cl.Close()
	_ = s.disk.Close()
}
