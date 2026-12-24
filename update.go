package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"barq/internal/update"
)

// updateState is what the UI shows about a newer version.
type updateState struct {
	Step    string            `json:"step"` // "" = this is the newest, ready, loading, installing
	Version string            `json:"version"`
	Notes   map[string]string `json:"notes"`
	Size    int64             `json:"size"`
	Done    int64             `json:"done"`
	Err     string            `json:"err"`   // why the last try did not work
	Fresh   bool              `json:"fresh"` // found by itself just now: worth a word
}

type updates struct {
	mu    sync.Mutex
	from  update.Source
	found *update.Release
	state updateState
	told  string // the version the user has heard of
}

// home is the folder that the program lies in.
func home() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// settleUpdate finishes what an update has left. It answers false if the
// program must not start now, because its files are being exchanged. The new
// version is started when that is done.
func settleUpdate(args []string) bool {
	if i := slices.Index(args, update.InstallFlag); i >= 0 {
		if err := update.Install(args[i+1:]); err != nil {
			log.Printf("update: %v", err)
		}
		return false
	}
	return !update.Busy(home())
}

func (a *App) setUpdate(change func(*updateState)) updateState {
	a.up.mu.Lock()
	change(&a.up.state)
	s := a.up.state
	a.up.state.Fresh = false
	a.up.mu.Unlock()
	a.emit(message{Update: &s})
	return s
}

func updateCode(err error) string {
	switch {
	case errors.Is(err, update.ErrSignature), errors.Is(err, update.ErrPackage), errors.Is(err, update.ErrUnsafe):
		return "upd_bad"
	case errors.Is(err, update.ErrFolder):
		return "upd_folder"
	}
	return "upd_net"
}

func (a *App) findUpdate(ctx context.Context, byItself bool) (updateState, error) {
	a.up.mu.Lock()
	s := a.up.state
	a.up.mu.Unlock()
	if s.Step == "loading" || s.Step == "installing" {
		return s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	r, err := a.up.from.Check(ctx, version)
	if err != nil {
		return s, err
	}
	a.up.mu.Lock()
	defer a.up.mu.Unlock()
	if s := a.up.state.Step; s == "loading" || s == "installing" {
		return a.up.state, nil // the user was faster
	}
	a.up.found, a.up.state = r, updateState{}
	if r != nil {
		a.up.state = updateState{Step: "ready", Version: r.Version, Notes: r.Notes, Size: r.Size, Fresh: byItself && a.up.told != r.Version}
		a.up.told = r.Version
	}
	s = a.up.state
	a.up.state.Fresh = false
	return s, nil
}

// CheckUpdate is for the button.
func (a *App) CheckUpdate(ctx context.Context) (updateState, error) {
	s, err := a.findUpdate(ctx, false)
	if err != nil {
		log.Printf("update: %v", err)
		return s, errors.New(updateCode(err) + "|" + err.Error())
	}
	return s, nil
}

// watchUpdates looks for a newer version now and then. It only tells: nothing
// is installed unless the user asks for it.
func (a *App) watchUpdates() {
	if !a.up.from.On() {
		return
	}
	next := time.Now().Add(updateDelay)
	for range time.Tick(time.Second) {
		if !a.m.Settings().Updates || time.Now().Before(next) {
			continue
		}
		s, err := a.findUpdate(context.Background(), true)
		if err != nil {
			next = time.Now().Add(time.Hour) // no network, perhaps
			continue
		}
		next = time.Now().Add(24 * time.Hour)
		if s.Fresh {
			a.emit(message{Update: &s})
		}
	}
}

// InstallUpdate fetches the version that was found, puts it in place and
// starts it. Downloads go on after that by themselves.
func (a *App) InstallUpdate() {
	a.up.mu.Lock()
	r := a.up.found
	if r == nil || a.up.state.Step != "ready" {
		a.up.mu.Unlock()
		return
	}
	a.up.state.Step, a.up.state.Done, a.up.state.Err = "loading", 0, ""
	a.up.mu.Unlock()
	a.setUpdate(func(*updateState) {})
	go func() {
		err := a.installUpdate(*r)
		if err == nil {
			a.app.Quit()
			return
		}
		log.Printf("update: %v", err)
		a.setUpdate(func(s *updateState) { s.Step, s.Err = "ready", updateCode(err) })
	}()
}

func (a *App) installUpdate(r update.Release) error {
	file := filepath.Join(a.dir, "update.zip")
	defer os.Remove(file)
	var told time.Time
	err := a.up.from.Download(context.Background(), r, file, func(done int64) {
		if time.Since(told) > 200*time.Millisecond {
			told = time.Now()
			a.setUpdate(func(s *updateState) { s.Done = done })
		}
	})
	if err != nil {
		return err
	}
	a.setUpdate(func(s *updateState) { s.Step, s.Done = "installing", r.Size })
	if err := update.Unpack(file, home()); err != nil {
		return err
	}
	if err := update.Begin(home()); err != nil {
		return errors.Join(update.ErrFolder, err, update.Recover(home()))
	}
	return nil
}
