package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"barq/internal/grab"
	"barq/internal/manager"
	"barq/internal/remote"
)

// ---- logins ---------------------------------------------------------------

func (a *App) Login(link, user, pass string) error { return oops(a.m.SetLogin(link, user, pass)) }
func (a *App) Logins() []manager.SiteLogin         { return a.m.Logins() }
func (a *App) ForgetLogin(site string)             { a.m.ForgetLogin(site) }

// ---- files of a whole site ------------------------------------------------

type grabRequest struct {
	URL   string   `json:"url"`
	Depth int      `json:"depth"`
	Kinds []string `json:"kinds"`
	Below bool     `json:"below"`
}

// Grab collects the file links of a site. StopGrab ends it early, and what was
// found until then is the result.
func (a *App) Grab(ctx context.Context, r grabRequest) ([]string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	if a.stopGrab != nil {
		a.stopGrab()
	}
	a.stopGrab = cancel
	a.mu.Unlock()
	files, err := a.m.Grab(ctx, grab.Options{URL: r.URL, Depth: min(max(r.Depth, 0), 5), Kinds: r.Kinds, Below: r.Below}, func(s grab.Status) {
		a.emit(message{Grab: &s})
	})
	return files, oops(err)
}

func (a *App) StopGrab() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopGrab != nil {
		a.stopGrab()
	}
}

// ---- phone ----------------------------------------------------------------

// phone is what a paired phone may do.
type phone struct{ m *manager.Manager }

func (p phone) Lang() string { return p.m.Settings().Lang }

func (p phone) Items() []remote.Item {
	speed := map[string]float64{}
	for _, x := range p.m.Live() {
		speed[x.ID] = x.Speed
	}
	list := p.m.List()
	out := []remote.Item{}
	done := 0
	for i := len(list) - 1; i >= 0; i-- { // newest first
		v := list[i]
		if v.Status == manager.Done {
			if done++; done > 30 {
				continue
			}
		}
		out = append(out, remote.Item{ID: v.ID, Name: v.Name, Status: v.Status, Err: v.Err, Size: v.Size, Bytes: v.Bytes, Speed: speed[v.ID]})
	}
	return out
}

func (p phone) Add(link string) error {
	if u, err := url.Parse(link); err != nil || u.User != nil {
		return errors.New("bad link") // logins are only entered at the PC
	}
	_, err := p.m.Add(manager.AddRequest{URL: link})
	return err
}

func (p phone) Act(action, id string) error {
	one := func(all ...string) []string {
		if id != "" {
			return []string{id}
		}
		return p.m.IDs(all...)
	}
	switch action {
	case "pause":
		p.m.Pause(one(manager.Running, manager.Queued, manager.Waiting)...)
	case "resume":
		p.m.Resume(false, one(manager.Paused, manager.Waiting)...)
	case "remove":
		if id == "" {
			return errors.New("which one?")
		}
		p.m.Remove(false, id) // finished files stay on the disk
	}
	return nil
}

type phoneInfo struct {
	On    bool     `json:"on"`
	Links []string `json:"links"` // the best one first
	Error bool     `json:"error"`
}

// syncPhone starts or stops the page for the phone to match the settings.
func (a *App) syncPhone() {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	on := a.m.Settings().Remote
	if a.phone != nil && !on {
		a.phone.Close()
		a.phone = nil
	}
	if a.phone == nil && on {
		if key, err := a.m.RemoteKey(false); err == nil {
			a.phone, _ = remote.Serve(phone{a.m}, phoneHost(), key)
		}
	}
}

// Phone tells the settings page how to reach this computer.
func (a *App) Phone() (phoneInfo, error) {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	info := phoneInfo{On: a.m.Settings().Remote, Links: []string{}}
	if !info.On {
		return info, nil
	}
	if a.phone == nil {
		info.Error = true
		return info, nil
	}
	key, err := a.m.RemoteKey(false)
	if err != nil {
		return info, oops(err)
	}
	hosts := remote.Addresses()
	if h := phoneHost(); h != "" {
		hosts = []string{h}
	}
	for _, h := range hosts {
		info.Links = append(info.Links, fmt.Sprintf("http://%s:%d/#k=%s", h, a.phone.Port(), key))
	}
	return info, nil
}

// RenewPhone makes a new key, so that phones paired before are shut out.
func (a *App) RenewPhone() (phoneInfo, error) {
	if _, err := a.m.RemoteKey(true); err != nil {
		return phoneInfo{}, oops(err)
	}
	a.phoneMu.Lock()
	if a.phone != nil {
		a.phone.Close()
		a.phone = nil
	}
	a.phoneMu.Unlock()
	a.syncPhone()
	return a.Phone()
}
