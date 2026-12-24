package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"golang.org/x/sys/windows"

	"barq/internal/bt"
	"barq/internal/engine"
	"barq/internal/grab"
	"barq/internal/manager"
	"barq/internal/remote"
	"barq/internal/shell"
	"barq/internal/sites"
	"barq/internal/update"
)

// App is what the UI can call.
type App struct {
	dir   string
	app   *application.App
	main  *application.WebviewWindow
	m     *manager.Manager
	notes *notifications.NotificationService
	tip   func(string)
	speed atomic.Int64

	mu      sync.Mutex
	mini    *application.WebviewWindow
	peeking bool                          // the mini window came up by itself and leaves by itself
	pending map[string]manager.AddRequest // browser requests waiting for an answer
	offers  map[string]offer              // videos whose qualities a page is showing
	browser string                        // the browser whose extension has reached us
	ownCopy string                        // text this program put on the clipboard
	toOpen  *opened                       // what the program was started with

	up       updates
	stopGrab context.CancelFunc
	phoneMu  sync.Mutex
	phone    *remote.Server

	ending atomic.Bool // no more news for the windows
	ended  sync.Once
}

// message is everything pushed to the windows, on one channel.
type message struct {
	manager.Event
	Ask  *ask   `json:"ask,omitempty"`
	Clip string `json:"clip,omitempty"`
	Many string `json:"many,omitempty"`
	Note *note  `json:"note,omitempty"`
	Ext  string `json:"ext,omitempty"`

	Grab *grab.Status `json:"grab,omitempty"`
	Open *opened      `json:"open,omitempty"`

	Update *updateState `json:"update,omitempty"`
}

// opened is something the user opened with this program, such as a .torrent
// file in the file manager.
type opened struct {
	URL  string               `json:"url,omitempty"`
	Info *manager.ProbeResult `json:"info,omitempty"`
	Err  string               `json:"err,omitempty"`

	Updated string `json:"updated,omitempty"` // done or failed: it comes back from an update
}

type ask struct {
	Token string `json:"token"`
	URL   string `json:"url"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Video bool   `json:"video"`
}

type note struct {
	Kind string `json:"kind"` // added, relinked
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *App) emit(m message) { a.app.Event.Emit("barq", m) }

// push receives events from the manager.
func (a *App) push(e manager.Event) {
	if a.ending.Load() {
		return
	}
	if e.Progress != nil || e.Items != nil {
		var sum float64
		for _, p := range e.Progress {
			sum += p.Speed
		}
		a.speed.Store(int64(sum))
	}
	a.emit(message{Event: e})
	s := a.m
	if s == nil || (e.Finished == nil && e.Failed == nil) || !s.Settings().Notify {
		return
	}
	if a.main != nil && a.main.IsVisible() && a.main.IsFocused() {
		return // the user is already looking at it
	}
	ar := s.Settings().Lang == "ar"
	title, v := "Download finished", e.Finished
	if ar {
		title = "اكتمل التنزيل"
	}
	if e.Failed != nil {
		v, title = e.Failed, "Download needs your attention"
		if ar {
			title = "تنزيل يحتاج إليك"
		}
	}
	go func() {
		_ = a.notes.SendNotification(notifications.NotificationOptions{ID: v.ID, Title: title, Body: v.Name})
	}()
}

// shutdown puts the downloads away. Whoever comes second waits for the first.
func (a *App) shutdown() {
	if a.m == nil {
		return
	}
	a.ending.Store(true)
	a.ended.Do(func() {
		a.phoneMu.Lock()
		if a.phone != nil {
			a.phone.Close()
		}
		a.phoneMu.Unlock()
		a.m.Close()
	})
}

// Quit ends the program. The downloads are put away before the thread of the
// windows is asked to end: they may need it themselves, to report that one of
// them has just finished.
func (a *App) Quit() {
	go func() {
		a.shutdown()
		// Everything is saved now, so windows that don't manage to close may
		// not keep the program alive either.
		time.AfterFunc(5*time.Second, func() { os.Exit(0) })
		a.app.Quit()
	}()
}

// oops gives the UI "code|details" so that it can show a translated message.
func oops(err error) error {
	if err == nil {
		return nil
	}
	var e *engine.Error
	if errors.As(err, &e) {
		return errors.New(string(e.Code) + "|" + err.Error())
	}
	return errors.New("other|" + err.Error())
}

// unlessGone says nothing when the window has stopped waiting for the answer.
func unlessGone(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return oops(err)
}

// codeOf is the part of an error that programs understand.
func codeOf(err error) string {
	code, _, _ := strings.Cut(oops(err).Error(), "|")
	return code
}

type boot struct {
	Items    []manager.View   `json:"items"`
	Settings manager.Settings `json:"settings"`
	Power    string           `json:"power"`
	Version  string           `json:"version"`
	FFmpeg   string           `json:"ffmpeg"`
	Browser  string           `json:"browser"`

	Sites  map[string]string `json:"sites"`  // where a link means a video and not a file
	Tool   bool              `json:"tool"`   // yt-dlp is there
	Script bool              `json:"script"` // and what it needs for all of YouTube's qualities

	Home    bool        `json:"home"`    // Barq has a page on GitHub
	Updates bool        `json:"updates"` // there is a place that new versions come from
	Update  updateState `json:"update"`
}

func (a *App) Boot() boot {
	a.mu.Lock()
	b := a.browser
	a.mu.Unlock()
	tool, script := a.m.VideoTool()
	a.up.mu.Lock()
	up := a.up.state
	a.up.mu.Unlock()
	return boot{
		Home: published.home() != "", Updates: a.up.from.On(), Update: up,
		Items: a.m.List(), Settings: a.m.Settings(), Power: a.m.Power(), Version: version, FFmpeg: a.m.FFmpeg(), Browser: b,
		Sites: sites.Pages, Tool: tool, Script: script,
	}
}

func (a *App) headersOf(token string) map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pending[token].Headers
}

func (a *App) Probe(ctx context.Context, link, token string) (manager.ProbeResult, error) {
	r, err := a.m.Probe(ctx, link, a.headersOf(token))
	return r, unlessGone(ctx, err)
}

// Look searches a web page for a video.
func (a *App) Look(ctx context.Context, link string) (manager.ProbeResult, error) {
	r, err := a.m.Look(ctx, link)
	return r, unlessGone(ctx, err)
}

// OpenTorrent lets the user choose a .torrent file. The answer is empty when
// the user changed their mind.
func (a *App) OpenTorrent() (*manager.ProbeResult, error) {
	p, err := a.app.Dialog.OpenFile().CanChooseFiles(true).AddFilter("Torrent", "*.torrent").AttachToWindow(a.main).PromptForSingleSelection()
	if err != nil || p == "" {
		return nil, oops(err)
	}
	return a.readTorrentFile(p)
}

func (a *App) readTorrentFile(p string) (*manager.ProbeResult, error) {
	r, err := a.m.ReadTorrentFile(p)
	if err != nil {
		return nil, oops(err)
	}
	return &r, nil
}

// ReadTorrent takes a .torrent file that was dropped on the window.
func (a *App) ReadTorrent(data string) (manager.ProbeResult, error) {
	if len(data) > base64.StdEncoding.EncodedLen(bt.MaxFile) {
		return manager.ProbeResult{}, errors.New(string(bt.CodeBad) + "|")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return manager.ProbeResult{}, errors.New(string(bt.CodeBad) + "|")
	}
	r, err := a.m.ReadTorrent(b)
	return r, oops(err)
}

// Inside describes a .torrent file that was downloaded like any other file.
func (a *App) Inside(id string) (*manager.ProbeResult, error) {
	v, _ := a.m.Get(id)
	if _, err := os.Stat(v.Path); v.Path == "" || err != nil {
		return nil, errors.New("missing|")
	}
	return a.readTorrentFile(v.Path)
}

// Opened hands over, once, what the program was started with.
func (a *App) Opened() *opened {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := a.toOpen
	a.toOpen = nil
	return o
}

// fromArgs looks for a link or a .torrent file among the words the program
// was started with. This is how "Open with" works.
func (a *App) fromArgs(args []string, dir string) *opened {
	switch {
	case slices.Contains(args, update.DoneFlag):
		return &opened{Updated: "done"}
	case slices.Contains(args, update.FailedFlag):
		return &opened{Updated: "failed"}
	}
	if i := slices.Index(args, shell.LinkFlag); i >= 0 {
		// The link may come from any web page: nothing else is taken from here.
		if i+1 < len(args) && bt.IsMagnet(args[i+1]) {
			return &opened{URL: args[i+1]}
		}
		return &opened{Err: string(engine.CodeBadLink)}
	}
	for _, s := range args {
		if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ftp") || bt.IsMagnet(s) {
			return &opened{URL: s}
		}
		if !strings.EqualFold(filepath.Ext(s), ".torrent") {
			continue
		}
		if !filepath.IsAbs(s) {
			s = filepath.Join(dir, s)
		}
		r, err := a.m.ReadTorrentFile(s)
		if err != nil {
			return &opened{Err: codeOf(err)}
		}
		return &opened{URL: r.Torrent.Link, Info: &r}
	}
	return nil
}

func (a *App) Add(r manager.AddRequest, token string) (manager.AddResult, error) {
	if token != "" {
		a.mu.Lock()
		if p, ok := a.pending[token]; ok {
			r.Headers, r.Page = p.Headers, p.Page
			delete(a.pending, token)
		}
		a.mu.Unlock()
	}
	res, err := a.m.Add(r)
	return res, oops(err)
}

// Forget drops a browser request the user cancelled, with its cookies.
func (a *App) Forget(token string) {
	a.mu.Lock()
	delete(a.pending, token)
	a.mu.Unlock()
}

func (a *App) Expand(text string) ([]string, error) {
	l, err := manager.Expand(text)
	if err != nil {
		return nil, errors.New(err.Error() + "|")
	}
	return l, nil
}

type manyRequest struct {
	Links []string `json:"links"`
	Dir   string   `json:"dir"`
	Page  string   `json:"page"` // where they were found, if anywhere
	Later bool     `json:"later"`

	// For the videos of a list on a site.
	Videos bool     `json:"videos"`
	Titles []string `json:"titles"`
	Height int      `json:"height"` // the highest quality that is wanted
	Sound  bool     `json:"sound"`  // only the sound
}

// AddMany adds several links and reports how many of them were new.
func (a *App) AddMany(q manyRequest) int {
	n := 0
	for i, l := range q.Links {
		r := manager.AddRequest{URL: l, Dir: q.Dir, Page: q.Page, Later: q.Later}
		if q.Videos {
			r.Stream = &manager.Stream{URL: l, Site: true, Best: true, Height: q.Height, Sound: q.Sound}
			if i < len(q.Titles) {
				r.Name = q.Titles[i]
			}
		}
		if res, err := a.m.Add(r); err == nil && res.ID != "" {
			n++
		}
	}
	return n
}

func (a *App) Pause(ids []string)            { a.m.Pause(ids...) }
func (a *App) Resume(now bool, ids []string) { a.m.Resume(now, ids...) }
func (a *App) PauseAll()                     { a.m.Pause(a.m.IDs(manager.Running, manager.Queued, manager.Waiting)...) }
func (a *App) ResumeAll()                    { a.m.Resume(false, a.m.IDs(manager.Paused, manager.Waiting)...) }
func (a *App) Restart(id string) error       { return oops(a.m.Restart(id)) }
func (a *App) Remove(files bool, ids []string) {
	a.m.Remove(files, ids...)
}
func (a *App) Undo(ids []string) int             { return a.m.Undo(ids...) }
func (a *App) Move(id, before string)            { a.m.Move(id, before) }
func (a *App) SetItemLimit(id string, bps int64) { a.m.SetItemLimit(id, bps) }
func (a *App) SetPower(action string)            { a.m.SetPower(action) }
func (a *App) SetSettings(s manager.Settings) error {
	err := a.m.SetSettings(s)
	a.syncPhone()
	return oops(err)
}
func (a *App) Relink(ctx context.Context, id, link string) error {
	return oops(a.m.Relink(ctx, id, link, nil))
}
func (a *App) Hash(ctx context.Context, id, algo string) (string, error) {
	h, err := a.m.Hash(ctx, id, algo)
	return h, oops(err)
}

// ---- files and folders ----------------------------------------------------

func (a *App) OpenFile(id string) error {
	v, _ := a.m.Get(id)
	if _, err := os.Stat(v.Path); v.Path == "" || err != nil {
		return errors.New("missing|")
	}
	return oops(a.app.Browser.OpenFile(v.Path))
}

func (a *App) ShowFile(id string) error {
	v, _ := a.m.Get(id)
	if v.Path != "" {
		if _, err := os.Stat(v.Path); err == nil {
			return oops(a.app.Env.OpenFileManager(v.Path, true))
		}
	}
	if _, err := os.Stat(v.Dir); v.Dir == "" || err != nil {
		return errors.New("missing|")
	}
	return oops(a.app.Env.OpenFileManager(v.Dir, false))
}

// aboutPages are the pages about Barq itself, below its home on GitHub.
var aboutPages = map[string]string{"code": "", "problem": "/issues/new/choose", "privacy": "/blob/HEAD/PRIVACY.md"}

// OpenAbout opens one of them, or the licenses that lie next to the program.
func (a *App) OpenAbout(what string) error {
	if what == "licenses" {
		f := filepath.Join(home(), "licenses.txt")
		if _, err := os.Stat(f); err != nil {
			return errors.New("missing|")
		}
		return oops(a.app.Browser.OpenFile(f))
	}
	path, ok := aboutPages[what]
	if at := published.home(); ok && at != "" {
		return oops(a.app.Browser.OpenURL(at + path))
	}
	return errors.New("bad_link|")
}

func (a *App) PickFolder(start string) (string, error) {
	d := a.app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(a.main)
	if _, err := os.Stat(start); start != "" && err == nil {
		d.SetDirectory(start)
	}
	p, err := d.PromptForSingleSelection()
	return p, oops(err)
}

func (a *App) OpenPage(id string) error {
	v, _ := a.m.Get(id)
	link := v.Page
	if link == "" {
		link = v.URL
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("bad_link|")
	}
	return oops(a.app.Browser.OpenURL(u.String()))
}

func (a *App) Copy(text string) {
	a.mu.Lock()
	a.ownCopy = text
	a.mu.Unlock()
	a.app.Clipboard.SetText(text)
}

func (a *App) Paste() string {
	s, _ := a.app.Clipboard.Text()
	return s
}

// ---- windows --------------------------------------------------------------

func (a *App) Minimise()       { a.main.Minimise() }
func (a *App) ToggleMaximise() { a.main.ToggleMaximise() }
func (a *App) CloseWindow()    { a.main.Hide() }

func (a *App) ShowMain() {
	if a.main.IsMinimised() {
		a.main.UnMinimise()
	}
	a.main.Show()
	a.main.Focus()
}

func (a *App) ToggleMini() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.peeking = false
	if a.mini != nil && a.mini.IsVisible() {
		a.mini.Hide()
		return
	}
	a.showMini()
}

// peek shows the mini window for a download that began in the browser while
// the main window is out of sight, so that it does not vanish silently.
func (a *App) peek() {
	if !a.m.Settings().Peek || (a.main.IsVisible() && !a.main.IsMinimised()) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mini == nil || !a.mini.IsVisible() {
		a.peeking = true
		a.showMini()
	}
}

// endPeek puts the mini window away once everything is finished.
func (a *App) endPeek() {
	idle := 0
	for range time.Tick(time.Second) {
		if len(a.m.IDs(manager.Running, manager.Queued, manager.Waiting)) > 0 {
			idle = 0
			continue
		}
		idle++
		a.mu.Lock()
		if a.peeking && idle >= 5 {
			a.peeking = false
			a.mini.Hide()
		}
		a.mu.Unlock()
	}
}

// showMini opens the mini window next to the clock. Caller holds a.mu.
func (a *App) showMini() {
	const width, height, gap = 268, 76, 14
	if a.mini == nil {
		where := application.WebviewWindowOptions{InitialPosition: application.WindowCentered}
		if s := a.app.Screen.GetPrimary(); s != nil {
			where.InitialPosition, where.Screen = application.WindowXY, s
			where.X, where.Y = s.WorkArea.Width-width-gap, s.WorkArea.Height-height-gap
		}
		a.mini = a.app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: "mini", Title: "Barq", URL: "/?mini=1", Width: width, Height: height,
			InitialPosition: where.InitialPosition, Screen: where.Screen, X: where.X, Y: where.Y,
			Frameless: true, AlwaysOnTop: true, DisableResize: true, DefaultContextMenuDisabled: true,
			BackgroundColour: application.NewRGB(27, 34, 48),
			Windows:          application.WindowsWindow{HiddenOnTaskbar: true},
		})
		return
	}
	a.mini.Show()
}

// ---- clipboard ------------------------------------------------------------

var clipboardSeq = windows.NewLazySystemDLL("user32.dll").NewProc("GetClipboardSequenceNumber")

// worthOffering reports whether a copied text is a link that people copy in
// order to download something.
func worthOffering(s string) bool {
	if len(s) > 4096 || strings.ContainsAny(s, " \n\t") {
		return false
	}
	if bt.IsMagnet(s) || sites.Known(s) {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ftp") && manager.CategoryOf(u.Path) != "Other"
}

// watchClipboard offers to download links the user copies. It is off unless
// the user turns it on, and only looks at links to known file types, videos
// and torrents.
func (a *App) watchClipboard() {
	last, _, _ := clipboardSeq.Call()
	for range time.Tick(700 * time.Millisecond) {
		seq, _, _ := clipboardSeq.Call()
		if seq == last {
			continue
		}
		last = seq
		if !a.m.Settings().Clipboard {
			continue
		}
		s, ok := a.app.Clipboard.Text()
		s = strings.TrimSpace(s)
		a.mu.Lock()
		own := s == a.ownCopy
		a.mu.Unlock()
		if ok && !own && worthOffering(s) {
			a.emit(message{Clip: s})
		}
	}
}

// ---- browser --------------------------------------------------------------

type browserMessage struct {
	N       any               `json:"n"`
	Type    string            `json:"type"`
	Browser string            `json:"browser"`
	URL     string            `json:"url"`
	Name    string            `json:"name"`
	Size    int64             `json:"size"`
	Page    string            `json:"page"`
	Title   string            `json:"title"`
	Mime    string            `json:"mime"`
	Video   bool              `json:"video"`
	Ask     bool              `json:"ask"`
	Links   []string          `json:"links"`
	Token   string            `json:"token"`  // from the answer to "look"
	Choice  int               `json:"choice"` // which of its qualities
	Headers map[string]string `json:"headers"`
}

// isTorrent reports whether the browser sent a torrent. The user wants what is
// inside, and must choose which files.
func (b *browserMessage) isTorrent() bool {
	return bt.IsMagnet(b.URL) || strings.HasPrefix(b.Mime, "application/x-bittorrent") || strings.EqualFold(filepath.Ext(b.Name), ".torrent")
}

// browserFile remembers that the extension works, so that the setup steps are
// not shown again after a restart.
func (a *App) browserFile() string { return filepath.Join(a.dir, "browser.txt") }

func (a *App) fromBrowser(raw json.RawMessage) any {
	var b browserMessage
	if err := json.Unmarshal(raw, &b); err != nil {
		return map[string]any{"ok": false, "error": "bad_message"}
	}
	reply := map[string]any{"n": b.N, "ok": true}
	no := func(err error) any {
		return map[string]any{"n": b.N, "ok": false, "error": codeOf(err)}
	}
	added := func(v manager.View, err error) any {
		if err != nil {
			return no(err)
		}
		if v.ID != "" {
			a.emit(message{Note: &note{"added", v.ID, v.Name}})
			a.peek()
		}
		return reply
	}
	switch b.Type {
	case "hello":
		a.mu.Lock()
		fresh := a.browser != b.Browser && b.Browser != ""
		if fresh {
			a.browser = b.Browser
		}
		a.mu.Unlock()
		if fresh {
			_ = os.WriteFile(a.browserFile(), []byte(b.Browser), 0o600)
			a.emit(message{Ext: b.Browser})
		}
		s := a.m.Settings()
		reply["version"], reply["lang"] = version, s.Lang
		reply["catch"], reply["minKB"], reply["skip"], reply["sites"] = s.Catch, s.CatchMinKB, s.SkipSites, map[string]string{}
		if tool, _ := a.m.VideoTool(); tool {
			reply["sites"] = sites.Pages
		}
	case "show":
		a.ShowMain()
	case "quit": // the setup is about to replace the program
		a.quitSoon()
	case "many":
		if len(b.Links) == 0 {
			return no(errors.New("no links"))
		}
		a.ShowMain()
		a.emit(message{Many: strings.Join(b.Links, "\n")})
	case "look":
		r := manager.AddRequest{URL: b.URL, Page: b.Page, Headers: b.Headers}
		if b.Title != "" {
			r.Name = engine.SafeName(b.Title)
		}
		found, err := a.look(context.Background(), r)
		if err != nil {
			return no(err)
		}
		maps.Copy(reply, found)
	case "take":
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return added(a.take(ctx, b.Token, b.Choice))
	case "add":
		r := manager.AddRequest{URL: b.URL, Name: b.Name, Size: b.Size, Page: b.Page, Headers: b.Headers, Mime: b.Mime}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if id, ok := a.m.Revive(ctx, r); ok {
			a.emit(message{Note: &note{"relinked", id, b.Name}})
			return reply
		}
		if b.Video || b.Ask || b.isTorrent() || a.m.Settings().Ask {
			token := time.Now().Format("150405.000000000")
			if b.Video && b.Title != "" {
				r.Name = engine.SafeName(b.Title)
			}
			a.mu.Lock()
			a.pending[token] = r
			a.mu.Unlock()
			a.ShowMain()
			a.emit(message{Ask: &ask{token, b.URL, r.Name, b.Size, b.Video}})
			return reply
		}
		return added(a.m.TakeOver(ctx, r))
	default:
		return map[string]any{"n": b.N, "ok": false, "error": "unknown"}
	}
	return reply
}

// ExtensionFolder is where the browser extension lies next to the program.
func (a *App) ExtensionFolder() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "extension")
	if _, err := os.Stat(filepath.Join(p, "manifest.json")); err != nil {
		return ""
	}
	return p
}

// OpenExtensions opens the browser's extensions page. Browsers refuse such
// addresses from links, so it is passed on the command line.
func (a *App) OpenExtensions(browser string) error {
	exe, page := "chrome.exe", "chrome://extensions/"
	if browser == "edge" {
		exe, page = "msedge.exe", "edge://extensions/"
	}
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
		for _, sub := range []string{`Google\Chrome\Application`, `Microsoft\Edge\Application`} {
			p := filepath.Join(base, sub, exe)
			if _, err := os.Stat(p); err == nil {
				cmd := exec.Command(p, page)
				cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008}
				return oops(cmd.Start())
			}
		}
	}
	return errors.New("no_browser|")
}

// MagnetOpener tells which program Windows starts for magnet links.
func (a *App) MagnetOpener() shell.Opener { return manager.Shell.Opener() }

// ChooseOpener opens the page of Windows where that is decided.
func (a *App) ChooseOpener() error { return oops(shell.Choose()) }

func (a *App) OpenFolder(p string) error {
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return errors.New("missing|")
	}
	return oops(a.app.Env.OpenFileManager(p, false))
}
