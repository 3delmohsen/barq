package remote

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const key = "abcdefghijklmnopqrstuvwx"

type fake struct{ log []string }

func (f *fake) Lang() string { return "ar" }
func (f *fake) Items() []Item {
	return []Item{{ID: "1", Name: "ملف.zip", Status: "running", Size: 10, Bytes: 5}}
}
func (f *fake) Add(l string) error {
	if !strings.HasPrefix(l, "http") {
		return errors.New("no")
	}
	f.log = append(f.log, "add "+l)
	return nil
}
func (f *fake) Act(a, id string) error { f.log = append(f.log, a+" "+id); return nil }

func TestAddresses(t *testing.T) {
	got := rank([]adapter{
		{name: "singbox_tun", about: "sing-tun Tunnel", gateway: true, metric: 0, ips: []string{"172.18.0.1"}},
		{name: "VMware Network Adapter VMnet8", metric: 35, ips: []string{"192.168.253.1"}},
		{name: "Ethernet", metric: 25, ips: []string{"192.168.10.100"}},
		{name: "Ethernet 2", gateway: true, metric: 70, ips: []string{"10.0.0.9"}},
		{name: "Wi-Fi", gateway: true, metric: 50, ips: []string{"172.20.10.3"}},
	})
	if s := strings.Join(got, " "); s != "172.20.10.3 10.0.0.9 192.168.10.100" {
		t.Error(s)
	}
	for _, a := range adapters() {
		t.Logf("%+v", a)
	}
	t.Log("this computer:", Addresses())
}

func TestRemote(t *testing.T) {
	f := &fake{}
	s, err := Serve(f, "127.0.0.1", key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", s.Port())
	ask := func(method, path, k, host, body string) (int, string) {
		r, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		if k != "" {
			r.Header.Set("Authorization", "Bearer "+k)
		}
		if host != "" {
			r.Host = host
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, c := range []struct {
		method, path, key, host, body string
		want                          int
		has                           string
	}{
		{"GET", "/", "", "", "", 200, "<!doctype html>"},
		{"GET", "/", "", "evil.example", "", 403, ""}, // DNS rebinding
		{"GET", "/api/list", key, "evil.example:8787", "", 403, ""},
		{"GET", "/api/list", "", "", "", 401, ""},
		{"GET", "/api/list", key[:23] + "y", "", "", 401, ""},
		{"GET", "/api/list", key, "", "", 200, `"name":"ملف.zip"`},
		{"POST", "/api/add", "", "", `{"url":"http://x/a.zip"}`, 401, ""},
		{"POST", "/api/add", key, "", `{"url":"http://x/a.zip"}`, 200, `"ok":true`},
		{"POST", "/api/add", key, "", `{"url":"file:///c:/x"}`, 422, `"ok":false`},
		{"POST", "/api/act", key, "", `{"action":"pause","id":"1"}`, 200, `"ok":true`},
		{"POST", "/api/act", key, "", `{"action":"shutdown","id":"1"}`, 400, ""},
		{"POST", "/api/add", key, "", `{"url":"http://x/` + strings.Repeat("a", 20000) + `"}`, 400, ""},
		{"GET", "/api/act", key, "", "", 405, ""},
		{"GET", "/barq.json", key, "", "", 404, ""},
	} {
		if code, body := ask(c.method, c.path, c.key, c.host, c.body); code != c.want || !strings.Contains(strings.ToLower(body), strings.ToLower(c.has)) {
			t.Errorf("%s %s %.40s: %d %.80s", c.method, c.path, c.body, code, body)
		}
	}
	if got := strings.Join(f.log, "; "); got != "add http://x/a.zip; pause 1" {
		t.Errorf("did: %s", got)
	}
	// Someone far away is not answered, even with the right key.
	r := httptest.NewRequest("GET", "http://192.168.1.2/api/list", nil)
	r.RemoteAddr = "8.8.8.8:1234"
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	if s.srv.Handler.ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("stranger got %d", w.Code)
	}
	for range 150 {
		ask("GET", "/api/list", "wrong", "", "")
	}
	if code, _ := ask("GET", "/api/list", key, "", ""); code != 401 {
		t.Error("guessing is not slowed down")
	}
}
