package manager

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"sort"

	"barq/internal/engine"
	"barq/internal/grab"
)

// SiteLogin is a saved login as shown in the settings, without the password.
type SiteLogin struct {
	Site string `json:"site"`
	User string `json:"user"`
}

type secretLogin struct {
	User string `json:"u"`
	Pass string `json:"p"`
}

// login finds the saved name and password for an address.
func (m *Manager) login(u *url.URL) (user, pass string, ok bool) {
	m.mu.Lock()
	s := m.logins[engine.SiteOf(u)]
	m.mu.Unlock()
	l, ok := openLogin(s)
	return l.User, l.Pass, ok
}

func openLogin(s string) (l secretLogin, ok bool) {
	if s == "" {
		return l, false
	}
	b, err := unprotect(s)
	return l, err == nil && json.Unmarshal(b, &l) == nil
}

// SetLogin saves a login for the site of a link, encrypted for this Windows
// user, and continues the downloads that were waiting for it.
func (m *Manager) SetLogin(raw, user, pass string) error {
	u, err := checkURL(raw)
	if err != nil {
		return err
	}
	if user == "" {
		return errors.New("no user name")
	}
	b, _ := json.Marshal(secretLogin{user, pass})
	s, err := protect(b)
	if err != nil {
		return err
	}
	site := engine.SiteOf(u)
	m.mu.Lock()
	m.logins[site], m.unsaved = s, true
	var again []string
	for id, it := range m.items {
		if it.Status == Failed && it.Err == string(engine.CodeLogin) && len(it.State.URLs) > 0 {
			if o, err := url.Parse(it.State.URLs[0]); err == nil && engine.SiteOf(o) == site {
				again = append(again, id)
			}
		}
	}
	m.mu.Unlock()
	m.Resume(false, again...)
	return nil
}

func (m *Manager) ForgetLogin(site string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.logins, site)
	m.unsaved = true
}

func (m *Manager) Logins() []SiteLogin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []SiteLogin{}
	for site, s := range m.logins {
		if l, ok := openLogin(s); ok {
			out = append(out, SiteLogin{site, l.User})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Site < out[b].Site })
	return out
}

// takeLogin checks a link. A name and password written inside it move to the
// encrypted logins, so that they are neither stored nor shown as plain text.
func (m *Manager) takeLogin(raw string) (*url.URL, error) {
	u, err := checkURL(raw)
	if err != nil || u.User == nil {
		return u, err
	}
	name := u.User.Username()
	pass, _ := u.User.Password()
	u.User = nil
	if name == "" {
		return u, nil
	}
	return u, m.SetLogin(u.String(), name, pass)
}

// RemoteKey is the secret a paired phone sends. It is made when first needed.
func (m *Manager) RemoteKey(renew bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.remoteKey != "" && !renew {
		if b, err := unprotect(m.remoteKey); err == nil {
			return string(b), nil
		}
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	key := base64.RawURLEncoding.EncodeToString(b)
	s, err := protect([]byte(key))
	if err != nil {
		return "", err
	}
	m.remoteKey, m.unsaved = s, true
	return key, nil
}

// Grab collects the files a web site links to, with the proxy and logins of
// the user.
func (m *Manager) Grab(ctx context.Context, o grab.Options, tell func(grab.Status)) ([]string, error) {
	u, err := m.takeLogin(o.URL)
	if err != nil {
		return nil, err
	}
	o.URL, o.Category = u.String(), CategoryOf
	return grab.Run(ctx, m.client, o, tell)
}

// Live is the progress of everything that is running now.
func (m *Manager) Live() []Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Progress
	for id, j := range m.jobs {
		if p, ok := progress(id, j); ok {
			p.Segs = nil
			out = append(out, p)
		}
	}
	return out
}
