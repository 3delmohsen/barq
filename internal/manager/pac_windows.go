package manager

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Automatic proxy scripts (PAC) are JavaScript. Windows evaluates them for us
// in its own restricted process, so no script ever runs inside this program.
//
// The older function WinHttpGetProxyForUrl would be simpler, but it leaves out
// SOCKS proxies and answers "connect directly" instead.
var (
	winhttp            = windows.NewLazySystemDLL("winhttp.dll")
	winHTTPOpen        = winhttp.NewProc("WinHttpOpen")
	winHTTPClose       = winhttp.NewProc("WinHttpCloseHandle")
	winHTTPSetTimeouts = winhttp.NewProc("WinHttpSetTimeouts")
	winHTTPSetCallback = winhttp.NewProc("WinHttpSetStatusCallback")
	winHTTPNewResolver = winhttp.NewProc("WinHttpCreateProxyResolver")
	winHTTPProxyForURL = winhttp.NewProc("WinHttpGetProxyForUrlEx")
	winHTTPGetResult   = winhttp.NewProc("WinHttpGetProxyResult")
	winHTTPFreeResult  = winhttp.NewProc("WinHttpFreeProxyResult")

	pacSession = sync.OnceValues(func() (uintptr, error) {
		const noProxy, async = 1, 0x10000000
		h, _, err := winHTTPOpen.Call(0, noProxy, 0, 0, async)
		if h == 0 {
			return 0, err
		}
		_, _, _ = winHTTPSetTimeouts.Call(h, 5000, 5000, 5000, 8000)
		return h, nil
	})
	pacCallback = sync.OnceValue(func() uintptr { return windows.NewCallback(pacDone) })

	pacMu    sync.Mutex
	pacKnown = map[string]pacAnswer{}
	pacWait  = map[uintptr]chan error{} // questions Windows is working on
	pacCount uintptr
)

const (
	pacComplete = 0x01000000 // WINHTTP_CALLBACK_STATUS_GETPROXYFORURL_COMPLETE
	pacFailed   = 0x00200000 // WINHTTP_CALLBACK_STATUS_REQUEST_ERROR
)

// pacDone is called by Windows, on one of its own threads.
func pacDone(_, question uintptr, status uint32, info unsafe.Pointer, _ uint32) uintptr {
	pacMu.Lock()
	ch := pacWait[question]
	pacMu.Unlock()
	if ch == nil {
		return 0
	}
	var err error
	switch status {
	case pacComplete:
	case pacFailed:
		err = windows.Errno((*struct {
			result uintptr
			code   uint32
		})(info).code)
	default:
		return 0
	}
	select {
	case ch <- err:
	default:
	}
	return 0
}

type pacAnswer struct {
	proxy *url.URL
	err   error
	until time.Time
}

// pacProxy asks the script which proxy to use for an address.
func pacProxy(script string, u *url.URL) (*url.URL, error) {
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return nil, nil
	}
	ask := *u
	ask.User, ask.Fragment = nil, ""
	if ask.Scheme == "ftp" {
		ask.Scheme = "http" // Windows only answers for web addresses
	}
	key, now := script+" "+ask.String(), time.Now()
	pacMu.Lock()
	a, ok := pacKnown[key]
	pacMu.Unlock()
	if ok && now.Before(a.until) {
		return a.proxy, a.err
	}
	a.proxy, a.err = askPAC(script, ask.String())
	a.until = now.Add(time.Minute)
	if a.err != nil {
		a.until = now.Add(10 * time.Second)
	}
	pacMu.Lock()
	if len(pacKnown) > 1000 {
		clear(pacKnown)
	}
	pacKnown[key] = a
	pacMu.Unlock()
	return a.proxy, a.err
}

func askPAC(script, link string) (*url.URL, error) {
	fail := func(err error) (*url.URL, error) { return nil, fmt.Errorf("proxy script: %w", err) }
	h, err := pacSession()
	if err != nil {
		return fail(err)
	}
	s, err := windows.UTF16PtrFromString(script)
	if err != nil {
		return fail(err)
	}
	l, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return fail(err)
	}
	var res uintptr
	if e, _, _ := winHTTPNewResolver.Call(h, uintptr(unsafe.Pointer(&res))); e != 0 {
		return fail(windows.Errno(e))
	}
	defer winHTTPClose.Call(res)
	_, _, _ = winHTTPSetCallback.Call(res, pacCallback(), pacComplete|pacFailed, 0)

	done := make(chan error, 1)
	pacMu.Lock()
	pacCount++
	question := pacCount
	pacWait[question] = done
	pacMu.Unlock()
	defer func() {
		pacMu.Lock()
		delete(pacWait, question)
		pacMu.Unlock()
	}()
	const configURL = 2 // WINHTTP_AUTOPROXY_CONFIG_URL
	opt := struct {
		flags, detect uint32
		script        *uint16
		reserved      uintptr
		reserved2     uint32
		autoLogon     int32 // off: a script server must not learn the Windows login
	}{flags: configURL, script: s}
	if e, _, _ := winHTTPProxyForURL.Call(res, uintptr(unsafe.Pointer(l)), uintptr(unsafe.Pointer(&opt)), question); e != 0 && windows.Errno(e) != windows.ERROR_IO_PENDING {
		return fail(windows.Errno(e))
	}
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		err = errors.New("no answer in time")
	}
	runtime.KeepAlive(s) // Windows may read these until it has answered
	runtime.KeepAlive(l)
	runtime.KeepAlive(&opt)
	if err != nil {
		return fail(err)
	}

	type entry struct {
		proxy, bypass int32
		scheme        int32
		host          *uint16
		port          uint16
	}
	var out struct {
		n    uint32
		list *entry
	}
	if e, _, _ := winHTTPGetResult.Call(res, uintptr(unsafe.Pointer(&out))); e != 0 {
		return fail(windows.Errno(e))
	}
	defer winHTTPFreeResult.Call(uintptr(unsafe.Pointer(&out)))
	if out.n == 0 || out.list == nil || out.list.proxy == 0 {
		return nil, nil // connect directly
	}
	first := out.list // the others are only for when this one is down
	scheme := map[int32]string{1: "http", 2: "https", 4: "socks5"}[first.scheme]
	if scheme == "" || first.host == nil {
		return fail(fmt.Errorf("unknown proxy type %d", first.scheme))
	}
	return &url.URL{Scheme: scheme, Host: net.JoinHostPort(windows.UTF16PtrToString(first.host), strconv.Itoa(int(first.port)))}, nil
}

// systemProxy follows the proxy settings of Windows: the automatic script
// first, then the fixed address. Searching the network for a script (WPAD) is
// left out on purpose, because any device on the network could answer.
func systemProxy(r *http.Request) (*url.URL, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil, nil
	}
	defer k.Close()
	if script, _, err := k.GetStringValue("AutoConfigURL"); err == nil && script != "" {
		if p, err := pacProxy(script, r.URL); err == nil {
			return p, nil
		}
		// Windows also goes on with the fixed address when the script is gone.
	}
	if on, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || on == 0 {
		return nil, nil
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	skip, _, _ := k.GetStringValue("ProxyOverride")
	return pickProxy(server, skip, r.URL)
}
