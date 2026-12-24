// Package ipc connects the browser helper to the running program through a
// Unix socket inside the user's own profile folder. Unlike a TCP port it is
// not reachable from web pages or from other Windows users.
package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

const MaxMessage = 8 << 20

// DataDir is where the program keeps its list and settings.
func DataDir() (string, error) {
	if d := os.Getenv("BARQ_DATA"); d != "" {
		return d, nil
	}
	base, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Barq"), nil
}

func socketPath() (string, error) {
	d, err := DataDir()
	return filepath.Join(d, "barq.sock"), err
}

// Serve answers messages until the listener is closed.
func Serve(handle func(json.RawMessage) any) (net.Listener, error) {
	p, err := socketPath()
	if err != nil {
		return nil, err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", p)
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			c, err := l.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			go serve(c, handle)
		}
	}()
	return l, nil
}

func serve(c net.Conn, handle func(json.RawMessage) any) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(nil, MaxMessage)
	for sc.Scan() {
		if !json.Valid(sc.Bytes()) {
			return
		}
		out, err := json.Marshal(handle(append(json.RawMessage(nil), sc.Bytes()...)))
		if err != nil {
			return
		}
		_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.Write(append(out, '\n')); err != nil {
			return
		}
	}
}

// Client talks to the running program.
type Client struct {
	c  net.Conn
	sc *bufio.Scanner
}

func Dial() (*Client, error) {
	p, err := socketPath()
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("unix", p, 2*time.Second)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(nil, MaxMessage)
	return &Client{c, sc}, nil
}

func (c *Client) Close() { c.c.Close() }

// Call sends one message and waits for its answer.
func (c *Client) Call(msg json.RawMessage, timeout time.Duration) (json.RawMessage, error) {
	var line []byte
	var v any
	if err := json.Unmarshal(msg, &v); err != nil {
		return nil, err
	}
	line, _ = json.Marshal(v) // guarantees a single line
	_ = c.c.SetDeadline(time.Now().Add(timeout))
	if _, err := c.c.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("the program closed the connection")
	}
	return append(json.RawMessage(nil), c.sc.Bytes()...), nil
}
