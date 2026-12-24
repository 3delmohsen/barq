package testsrv

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type FTPOptions struct {
	Files      map[string][]byte // by full path, such as "/pub/a.bin"
	User, Pass string            // anonymous if empty
	MaxConns   int64
	NoRest     bool
	NoEPSV     bool
	NoSize     bool
	ConnRate   int
	DropAfter  int // cut the data connection after this many bytes...
	DropTimes  int64
}

// FTP is a small FTP server for tests.
type FTP struct {
	Addr   string
	Opt    FTPOptions
	Peak   atomic.Int64
	Sent   atomic.Int64
	Logins atomic.Int64 // refused ones
	active atomic.Int64
	drops  atomic.Int64
	l      net.Listener
}

func NewFTP(o FTPOptions) *FTP {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	s := &FTP{Addr: l.Addr().String(), Opt: o, l: l}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *FTP) Close() { s.l.Close() }

func (s *FTP) serve(c net.Conn) {
	defer c.Close()
	say := func(f string, a ...any) { fmt.Fprintf(c, f+"\r\n", a...) }
	n := s.active.Add(1)
	defer s.active.Add(-1)
	if s.Opt.MaxConns > 0 && n > s.Opt.MaxConns {
		say("421 Too many connections")
		return
	}
	for p := s.Peak.Load(); n > p && !s.Peak.CompareAndSwap(p, n); p = s.Peak.Load() {
	}
	say("220-Welcome\r\n220-  to the test\r\n 220 not the end yet\r\n220 ready")
	in := bufio.NewScanner(c)
	var data net.Listener
	defer func() {
		if data != nil {
			data.Close()
		}
	}()
	user, in2, rest, cwd := "", false, int64(0), "/"
	path := func(p string) string {
		if !strings.HasPrefix(p, "/") {
			p = cwd + p
		}
		return p
	}
	for in.Scan() {
		cmd, arg, _ := strings.Cut(in.Text(), " ")
		cmd = strings.ToUpper(cmd)
		if !in2 && cmd != "USER" && cmd != "PASS" && cmd != "QUIT" {
			say("530 Please log in")
			continue
		}
		switch cmd {
		case "USER":
			user = arg
			say("331 Password please")
		case "PASS":
			if s.Opt.User != "" && (user != s.Opt.User || arg != s.Opt.Pass) {
				s.Logins.Add(1)
				say("530 Login incorrect")
				continue
			}
			in2 = true
			say("230 Hello")
		case "TYPE", "OPTS", "NOOP":
			say("200 OK")
		case "PWD":
			say(`257 "/" is the folder`)
		case "CWD":
			cwd = strings.TrimSuffix(path(arg), "/") + "/"
			say("250 OK")
		case "SIZE":
			b, ok := s.Opt.Files[path(arg)]
			switch {
			case s.Opt.NoSize:
				say("502 Not implemented")
			case !ok:
				say("550 No such file")
			default:
				say("213 %d", len(b))
			}
		case "MDTM":
			if _, ok := s.Opt.Files[path(arg)]; !ok {
				say("550 No such file")
				continue
			}
			say("213 20260102030405")
		case "REST":
			v, err := strconv.ParseInt(arg, 10, 64)
			if s.Opt.NoRest || err != nil {
				say("502 Not implemented")
				continue
			}
			rest = v
			say("350 Restarting at %d", v)
		case "EPSV", "PASV":
			if cmd == "EPSV" && s.Opt.NoEPSV {
				say("500 What?")
				continue
			}
			if data != nil {
				data.Close()
			}
			var err error
			if data, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
				say("425 No port")
				continue
			}
			p := data.Addr().(*net.TCPAddr).Port
			if cmd == "EPSV" {
				say("229 Entering Extended Passive Mode (|||%d|)", p)
			} else {
				// A wrong address, as servers behind a router often send.
				say("227 Entering Passive Mode (10,9,8,7,%d,%d)", p>>8, p&255)
			}
		case "RETR":
			b, ok := s.Opt.Files[path(arg)]
			if !ok {
				say("550 No such file")
				continue
			}
			if data == nil {
				say("425 Use EPSV first")
				continue
			}
			d, err := data.Accept()
			if err != nil {
				return
			}
			say("150 Here it comes")
			err = s.send(d, b[min(rest, int64(len(b))):])
			d.Close()
			rest = 0
			if err != nil {
				say("426 Broken")
				continue
			}
			say("226 Done")
		case "QUIT":
			say("221 Bye")
			return
		default:
			say("500 Unknown")
		}
	}
}

func (s *FTP) send(d net.Conn, b []byte) error {
	piece := 64 << 10
	if s.Opt.ConnRate > 0 {
		piece = max(1<<10, s.Opt.ConnRate/50)
	}
	start := time.Now()
	for sent := 0; sent < len(b); {
		if s.Opt.DropAfter > 0 && sent >= s.Opt.DropAfter && s.drops.Add(1) <= s.Opt.DropTimes {
			return io.ErrClosedPipe
		}
		n, err := d.Write(b[sent:min(sent+piece, len(b))])
		sent += n
		s.Sent.Add(int64(n))
		if err != nil {
			return err
		}
		if s.Opt.ConnRate > 0 {
			time.Sleep(time.Until(start.Add(time.Duration(float64(sent) / float64(s.Opt.ConnRate) * float64(time.Second)))))
		}
	}
	return nil
}
