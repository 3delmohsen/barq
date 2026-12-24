package engine

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// ftpTransport answers GET requests for ftp:// links the way a web server
// would: Range becomes REST, and replies become status codes. That way the
// rest of the engine treats both kinds of server alike.
type ftpTransport struct {
	dial  dialFunc
	proxy func(*http.Request) (*url.URL, error)
}

// ftpReply is an answer that is not success.
type ftpReply struct {
	code int
	text string
}

func (e *ftpReply) Error() string { return fmt.Sprintf("FTP %d %s", e.code, e.text) }

// status translates a reply for the engine.
func (e *ftpReply) status() int {
	text := strings.ToLower(e.text)
	switch {
	case e.code == 0:
		return http.StatusRequestedRangeNotSatisfiable
	case e.code == 421, e.code == 425, e.code == 434, e.code == 450,
		e.code == 530 && (strings.Contains(text, "too many") || strings.Contains(text, "maximum") || strings.Contains(text, "limit")):
		return http.StatusServiceUnavailable // no more connections now
	case e.code == 530, e.code == 532, e.code == 332:
		return http.StatusUnauthorized
	case e.code >= 550 && e.code <= 553:
		return http.StatusNotFound
	}
	return http.StatusBadGateway
}

func (t *ftpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	user, pass, ok := req.BasicAuth()
	if !ok {
		user, pass = "anonymous", "anonymous@"
	}
	name := strings.TrimPrefix(req.URL.Path, "/")
	if strings.ContainsAny(name+user+pass, "\r\n\x00") {
		return nil, fatal(CodeBadLink, errors.New("line break in an FTP address"))
	}
	if name == "" || strings.HasSuffix(name, "/") {
		return nil, fatal(CodeBadLink, errors.New("the link is a folder, not a file"))
	}
	from, to, ranged := parseRange(req.Header.Get("Range"))

	resp, err := t.get(req, user, pass, name, from, to, ranged)
	var r *ftpReply
	if errors.As(err, &r) {
		resp = answer(req, r.status(), nil)
		if resp.StatusCode == http.StatusUnauthorized {
			resp.Header.Set("WWW-Authenticate", `Basic realm="FTP"`)
		}
		return resp, nil
	}
	return resp, err
}

func parseRange(v string) (from, to int64, ok bool) {
	a, b, _ := strings.Cut(strings.TrimPrefix(v, "bytes="), "-")
	from, err := strconv.ParseInt(a, 10, 64)
	if err != nil {
		return 0, -1, false
	}
	if to, err = strconv.ParseInt(b, 10, 64); err != nil {
		return from, -1, true
	}
	return from, to + 1, true
}

func answer(req *http.Request, status int, body io.ReadCloser) *http.Response {
	if body == nil {
		body = http.NoBody
	}
	return &http.Response{
		Status: http.StatusText(status), StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{}, Body: body, ContentLength: -1, Request: req,
	}
}

func (t *ftpTransport) get(req *http.Request, user, pass, name string, from, to int64, ranged bool) (_ *http.Response, err error) {
	ctx := req.Context()
	var via *url.URL
	if t.proxy != nil {
		if via, err = t.proxy(req); err != nil {
			return nil, err
		}
	}
	host, port := req.URL.Hostname(), req.URL.Port()
	if port == "" {
		port = "21"
	}
	conn, err := dialVia(ctx, t.dial, via, net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	c := &ftpConn{conn: conn, r: bufio.NewReader(conn)}
	stop := context.AfterFunc(ctx, c.close)
	defer func() {
		if err != nil {
			stop()
			c.close()
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
		}
	}()

	code, _, err := c.read(220)
	for err == nil && code == 120 {
		code, _, err = c.read(220) // "ready in a few minutes"
	}
	if err != nil {
		return nil, err
	}
	if code, _, err = c.ask(0, "USER %s", user); err != nil {
		return nil, err
	}
	switch code {
	case 230:
	case 331:
		if _, _, err = c.ask(230, "PASS %s", pass); err != nil {
			return nil, err
		}
	default:
		return nil, &ftpReply{530, "login refused"}
	}
	if _, _, err = c.ask(200, "TYPE I"); err != nil {
		return nil, err
	}
	for _, r := range name {
		if r > 126 {
			_, _, _ = c.ask(0, "OPTS UTF8 ON")
			break
		}
	}

	// The path is relative to the folder the login starts in. Some servers
	// mean the root of the disk instead.
	size := int64(-1)
	code, text, err := c.ask(0, "SIZE %s", name)
	if err == nil && code == 550 && !strings.HasPrefix(name, "/") {
		if code, text, err = c.ask(0, "SIZE /%s", name); code == 213 {
			name = "/" + name
		}
	}
	if err != nil {
		return nil, err
	}
	if code == 213 {
		if n, e := strconv.ParseInt(strings.TrimSpace(text), 10, 64); e == nil && n >= 0 {
			size = n
		}
	}
	modified := ""
	if code, text, err = c.ask(0, "MDTM %s", name); err != nil {
		return nil, err
	} else if at, e := time.Parse("20060102150405", strings.SplitN(strings.TrimSpace(text), ".", 2)[0]); code == 213 && e == nil {
		modified = at.UTC().Format(http.TimeFormat)
	}

	partial := ranged && size > 0
	if partial && from >= size {
		return nil, &ftpReply{0, "beyond the end"}
	}
	if partial && from == 0 {
		// Find out whether the server can continue files at all.
		if code, _, err = c.ask(0, "REST 1"); err != nil {
			return nil, err
		}
		if partial = code == 350; partial {
			if _, _, err = c.ask(350, "REST 0"); err != nil {
				return nil, err
			}
		}
	}
	if !partial {
		from, to = 0, -1
	}

	if err = t.openData(ctx, c, via, host); err != nil {
		return nil, err
	}
	if partial && from > 0 {
		// Last, because some servers forget it when the data connection is set up.
		if _, _, err = c.ask(350, "REST %d", from); err != nil {
			return nil, err
		}
	}
	if code, text, err = c.ask(0, "RETR %s", name); err != nil {
		return nil, err
	}
	if code != 125 && code != 150 {
		return nil, &ftpReply{code, text}
	}

	end := size
	if to > 0 && to < size {
		end = to
	}
	b := &ftpBody{c: c, stop: stop, left: -1}
	resp := answer(req, http.StatusOK, b)
	if size >= 0 {
		b.left = end - from
		resp.ContentLength = b.left
	}
	if modified != "" {
		resp.Header.Set("Last-Modified", modified)
	}
	if partial {
		resp.StatusCode = http.StatusPartialContent
		resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, end-1, size))
	}
	return resp, nil
}

// openData sets up the passive connection the file arrives on. The address
// always is the server itself, whatever it claims, so that a hostile server
// cannot direct us at other machines.
func (t *ftpTransport) openData(ctx context.Context, c *ftpConn, via *url.URL, host string) error {
	if a, ok := c.conn.RemoteAddr().(*net.TCPAddr); ok && via == nil {
		host = a.IP.String()
	}
	port := 0
	code, text, err := c.ask(0, "EPSV")
	if err != nil {
		return err
	}
	if code == 229 {
		if i := strings.Index(text, "(|||"); i >= 0 {
			s, _, _ := strings.Cut(text[i+4:], "|")
			port, _ = strconv.Atoi(s)
		}
	}
	if port == 0 {
		if _, text, err = c.ask(227, "PASV"); err != nil {
			return err
		}
		f := strings.FieldsFunc(text, func(r rune) bool { return r < '0' || r > '9' })
		if len(f) < 6 {
			return &ftpReply{502, "bad PASV answer"}
		}
		hi, _ := strconv.Atoi(f[len(f)-2])
		lo, _ := strconv.Atoi(f[len(f)-1])
		port = hi<<8 | lo&255
	}
	if port <= 0 || port > 65535 {
		return &ftpReply{502, "bad data port"}
	}
	data, err := dialVia(ctx, t.dial, via, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return c.attach(data)
}

type ftpConn struct {
	conn net.Conn
	r    *bufio.Reader

	mu     sync.Mutex
	data   net.Conn
	closed bool
}

func (c *ftpConn) attach(data net.Conn) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		data.Close()
		return net.ErrClosed
	}
	c.data = data
	return nil
}

func (c *ftpConn) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.data != nil {
		c.data.Close()
	}
	c.conn.Close()
}

// ask sends a command. With want = 0 any reply is returned to the caller.
func (c *ftpConn) ask(want int, format string, a ...any) (int, string, error) {
	_ = c.conn.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := fmt.Fprintf(c.conn, format+"\r\n", a...); err != nil {
		return 0, "", err
	}
	return c.read(want)
}

func (c *ftpConn) read(want int) (int, string, error) {
	_ = c.conn.SetDeadline(time.Now().Add(30 * time.Second))
	first := ""
	for n := 0; ; n++ {
		l, err := c.r.ReadSlice('\n')
		if err != nil {
			return 0, "", err
		}
		line := strings.TrimRight(string(l), "\r\n")
		if n == 0 {
			if len(line) < 3 {
				return 0, "", errors.New("not an FTP server")
			}
			first = line
		}
		if n > 500 {
			return 0, "", errors.New("endless FTP reply")
		}
		// A reply of several lines ends with the same code and a space.
		if n == 0 && len(line) > 3 && line[3] == '-' || n > 0 && !(strings.HasPrefix(line, first[:3]) && (len(line) == 3 || line[3] == ' ')) {
			continue
		}
		code, err := strconv.Atoi(first[:3])
		if err != nil {
			return 0, "", errors.New("not an FTP server")
		}
		text := strings.TrimSpace(line[3:])
		if code == 421 || (want != 0 && code != want && !(want == 220 && code == 120) && !(want == 230 && code == 202)) {
			return code, text, &ftpReply{code, text}
		}
		return code, text, nil
	}
}

type ftpBody struct {
	c    *ftpConn
	stop func() bool
	left int64 // -1 when the size is unknown
}

func (b *ftpBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		return 0, io.EOF
	}
	if b.left > 0 && int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.c.data.Read(p)
	if b.left > 0 {
		b.left -= int64(n)
	}
	if err == io.EOF {
		switch {
		case b.left > 0:
			err = io.ErrUnexpectedEOF
		case b.left < 0:
			// Only the server can tell a finished file from a lost connection.
			if code, _, e := b.c.read(0); e != nil || code/100 != 2 {
				err = io.ErrUnexpectedEOF
			}
		}
	}
	return n, err
}

func (b *ftpBody) Close() error {
	b.stop()
	b.c.close()
	return nil
}

// ---- proxies --------------------------------------------------------------

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// dialVia connects to addr, through an HTTP or SOCKS5 proxy if there is one.
func dialVia(ctx context.Context, dial dialFunc, via *url.URL, addr string) (net.Conn, error) {
	if via == nil {
		return dial(ctx, "tcp", addr)
	}
	port := via.Port()
	if port == "" {
		port = map[string]string{"http": "80", "socks5": "1080", "socks5h": "1080"}[via.Scheme]
	}
	if port == "" {
		return nil, fmt.Errorf("proxy type %q does not work for FTP", via.Scheme)
	}
	c, err := dial(ctx, "tcp", net.JoinHostPort(via.Hostname(), port))
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	pass, _ := via.User.Password()
	out := c
	if via.Scheme == "http" {
		out, err = connectHTTP(c, addr, via.User.Username(), pass)
	} else {
		err = connectSOCKS(c, addr, via.User.Username(), pass)
	}
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("proxy: %w", err)
	}
	_ = c.SetDeadline(time.Time{})
	return out, nil
}

func connectHTTP(c net.Conn, addr, user, pass string) (net.Conn, error) {
	head := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if user != "" {
		head += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass)) + "\r\n"
	}
	if _, err := io.WriteString(c, head+"\r\n"); err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("refused %s: HTTP %d", addr, resp.StatusCode)
	}
	return &bufferedConn{c, r}, nil // the server may have greeted already
}

func connectSOCKS(c net.Conn, addr, user, pass string) error {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(p)
	if err != nil || len(host) > 255 || len(user) > 255 || len(pass) > 255 {
		return errors.New("bad address")
	}
	b := make([]byte, 262)
	hello := []byte{5, 1, 0}
	if user != "" {
		hello = []byte{5, 2, 0, 2}
	}
	if _, err := c.Write(hello); err != nil {
		return err
	}
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return err
	}
	switch {
	case b[0] != 5:
		return errors.New("not a SOCKS5 proxy")
	case b[1] == 2 && user != "":
		m := append([]byte{1, byte(len(user))}, user...)
		m = append(append(m, byte(len(pass))), pass...)
		if _, err := c.Write(m); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, b[:2]); err != nil {
			return err
		}
		if b[1] != 0 {
			return errors.New("wrong proxy password")
		}
	case b[1] != 0:
		return errors.New("the proxy wants a login")
	}
	m := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip == nil {
		m = append(append(m, 3, byte(len(host))), host...)
	} else if v4 := ip.To4(); v4 != nil {
		m = append(append(m, 1), v4...)
	} else {
		m = append(append(m, 4), ip.To16()...)
	}
	if _, err := c.Write(append(m, byte(port>>8), byte(port))); err != nil {
		return err
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return err
	}
	if b[1] != 0 {
		return fmt.Errorf("refused %s (%d)", addr, b[1])
	}
	n := 4 // the address the proxy uses; not needed
	switch b[3] {
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return err
		}
		n = int(b[0])
	case 4:
		n = 16
	}
	_, err = io.ReadFull(c, b[:n+2])
	return err
}
