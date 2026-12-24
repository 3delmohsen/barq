// bench measures Barq's engine against one ordinary connection (curl) on a
// server inside this computer. Nothing is downloaded from the internet.
//
//	go run ./cmd/bench          compare
//	go run ./cmd/bench -h3      compare HTTP/3 with what is used otherwise
//	go run ./cmd/bench -serve   only run a server, for trying the program by hand
package main

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"barq/internal/engine"
	"barq/internal/testsrv"
)

const mb = 1 << 20

func main() {
	serve := flag.Bool("serve", false, "only run the server")
	size := flag.Int("size", 100, "file size in MB")
	rate := flag.Float64("rate", 0, "MB/s for each connection, 0 = unlimited")
	most := flag.Int64("max", 0, "connections allowed at the same time, 0 = any")
	drop := flag.Int("drop", 0, "cut every connection after this many MB")
	name := flag.String("name", "", "file name the server gives")
	ftp := flag.String("ftp", "", "with -serve: an FTP server for this user:password")
	h3 := flag.Bool("h3", false, "HTTP/3: compare, or with -serve offer it")
	wait := flag.Duration("wait", 0, "time before every answer")
	seed := flag.String("seed", "", "with -serve: give away a torrent of this name")
	flag.Parse()
	if *seed != "" && *serve {
		giveAway(*seed, *size)
		return
	}
	if *h3 && !*serve {
		compareH3()
		return
	}
	if user, pass, ok := strings.Cut(*ftp, ":"); ok && *serve {
		data := testsrv.Data(*size*mb, 7)
		s := testsrv.NewFTP(testsrv.FTPOptions{Files: map[string][]byte{"/file.bin": data}, User: user, Pass: pass, ConnRate: int(*rate * mb)})
		fmt.Println("ftp://"+s.Addr+"/file.bin", testsrv.Sum(data))
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	if *serve {
		o := testsrv.Options{
			Data: testsrv.Data(*size*mb, 7), ETag: `"v1"`, Name: *name, ConnRate: int(*rate * mb),
			MaxConns: *most, RefuseWith: http.StatusServiceUnavailable, DropAfter: *drop * mb, DropTimes: 1 << 40, H3: *h3, Latency: *wait,
		}
		s := testsrv.New(o)
		fmt.Println(s.URL+"/file.bin", testsrv.Sum(o.Data))
		_, _ = io.Copy(io.Discard, os.Stdin) // until the parent goes away
		return
	}
	dir, err := os.MkdirTemp("", "barq-bench")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	fmt.Printf("%-46s %14s %14s %8s\n", "server", "curl", "Barq", "faster")
	for _, c := range []struct {
		title string
		args  []string
		size  int
	}{
		{"no limits (one connection fills the link)", []string{"-size", "400"}, 400},
		{"5 MB/s for each connection", []string{"-size", "100", "-rate", "5"}, 100},
		{"5 MB/s each, at most 4 connections", []string{"-size", "60", "-rate", "5", "-max", "4"}, 60},
		{"cuts every connection after 20 MB", []string{"-size", "100", "-rate", "40", "-drop", "20"}, 100},
	} {
		a, b := compare(dir, c.args)
		x := "-"
		if a > 0 && b > 0 {
			x = fmt.Sprintf("%.1fx", a.Seconds()/b.Seconds())
		}
		fmt.Printf("%-46s %14s %14s %8s\n", c.title, show(a, c.size), show(b, c.size), x)
	}
}

// giveAway offers a torrent with three files, of size MB together.
func giveAway(name string, size int) {
	dir, err := os.MkdirTemp("", "barq-seed")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	all := testsrv.Data(size*mb, 7)
	a, b := len(all)*6/10, len(all)*9/10
	s, err := testsrv.Seed(dir, name,
		testsrv.SeedFile{Path: []string{name + " 1.mkv"}, Data: all[:a]},
		testsrv.SeedFile{Path: []string{"extra", "sound.mp3"}, Data: all[a:b]},
		testsrv.SeedFile{Path: []string{"readme.txt"}, Data: all[b:]})
	if err != nil {
		panic(err)
	}
	defer s.Close()
	fmt.Println(s.Magnet, testsrv.Sum(all[a:b]), base64.StdEncoding.EncodeToString(s.File))
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// compareH3 downloads the same file from the same server over HTTPS and over
// HTTP/3, three times each, and shows the middle one.
func compareH3() {
	known := testsrv.New(testsrv.Options{Data: []byte("x"), H3: true}) // all test servers have the same certificate
	roots := x509.NewCertPool()
	roots.AddCert(known.Certificate())
	known.Close()
	dir, err := os.MkdirTemp("", "barq-bench")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	fmt.Printf("%-46s %14s %14s\n", "server", "HTTPS", "HTTP/3")
	for _, c := range []struct {
		title string
		args  []string
		size  int
	}{
		{"no limits", []string{"-size", "400"}, 400},
		{"5 MB/s for each connection", []string{"-size", "80", "-rate", "5"}, 80},
		{"answers after 150 ms", []string{"-size", "200", "-wait", "150ms"}, 200},
	} {
		self, _ := os.Executable()
		srv := exec.Command(self, append([]string{"-serve", "-h3"}, c.args...)...)
		in, _ := srv.StdinPipe()
		out, _ := srv.StdoutPipe()
		if err := srv.Start(); err != nil {
			panic(err)
		}
		first, _ := bufio.NewReader(out).ReadString('\n')
		link, sum, _ := strings.Cut(strings.TrimSpace(first), " ")
		run := func(h3 bool) time.Duration {
			client := engine.NewClientWith(engine.ClientOptions{HTTP3: func() bool { return h3 }, Roots: roots})
			_, _ = engine.Probe(context.Background(), client, link, nil) // brings the offer
			defer client.CloseIdleConnections()
			began := time.Now()
			p, err := engine.New(engine.Config{State: engine.State{URLs: []string{link}, Dir: dir, Size: -1}, Client: client}).Run(context.Background())
			d := time.Since(began)
			if err != nil {
				fmt.Println(err)
				return 0
			}
			f, err := os.Open(p)
			if err != nil {
				return 0
			}
			defer func() { f.Close(); os.Remove(p) }()
			if h, err := engine.HashReader(context.Background(), f, "sha256"); err != nil || h != sum {
				return 0
			}
			return d
		}
		var got [2][]time.Duration
		for range 3 {
			got[0] = append(got[0], run(false))
			got[1] = append(got[1], run(true))
		}
		slices.Sort(got[0])
		slices.Sort(got[1])
		fmt.Printf("%-46s %14s %14s\n", c.title, show(got[0][1], c.size), show(got[1][1], c.size))
		in.Close()
		_ = srv.Wait()
	}
}

func show(d time.Duration, size int) string {
	if d <= 0 {
		return "failed"
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

func compare(dir string, args []string) (curl, barq time.Duration) {
	self, _ := os.Executable()
	srv := exec.Command(self, append([]string{"-serve"}, args...)...)
	in, _ := srv.StdinPipe()
	out, _ := srv.StdoutPipe()
	if err := srv.Start(); err != nil {
		panic(err)
	}
	defer func() { in.Close(); _ = srv.Wait() }()
	first, _ := bufio.NewReader(out).ReadString('\n')
	link, sum, _ := strings.Cut(strings.TrimSpace(first), " ")

	check := func(p string) bool {
		f, err := os.Open(p)
		if err != nil {
			return false
		}
		defer func() { f.Close(); os.Remove(p) }()
		h, err := engine.HashReader(context.Background(), f, "sha256")
		return err == nil && h == sum
	}

	p := filepath.Join(dir, "curl.bin")
	began := time.Now()
	err := exec.Command("curl.exe", "-s", "-f", "--noproxy", "*", "-o", p, link).Run()
	// Barq finishes only when the file is safely on the disk; wait for curl's too.
	if f, e := os.OpenFile(p, os.O_RDWR, 0); e == nil {
		_ = f.Sync()
		f.Close()
	}
	curl = time.Since(began)
	if ok := check(p); err != nil || !ok {
		curl = 0
	}

	began = time.Now()
	t := engine.New(engine.Config{
		State:  engine.State{URLs: []string{link}, Dir: dir, Size: -1},
		Client: engine.NewClient(func(*http.Request) (*url.URL, error) { return nil, nil }),
	})
	p, err = t.Run(context.Background())
	barq = time.Since(began)
	if ok := check(p); err != nil || !ok {
		fmt.Println(err)
		barq = 0
	}
	return curl, barq
}
