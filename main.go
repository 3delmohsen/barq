// Barq is a download manager for Windows.
package main

import (
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"barq/internal/ipc"
	"barq/internal/manager"
	"barq/internal/update"
)

const version = "0.8.0"

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/icon.ico
var icon []byte

func main() {
	if setupWork(os.Args[1:]) || !settleUpdate(os.Args[1:]) {
		return
	}
	dir, err := ipc.DataDir()
	if err != nil {
		log.Fatal(err)
	}
	a := &App{dir: dir, pending: map[string]manager.AddRequest{}, offers: map[string]offer{}, notes: notifications.New()}
	if b, err := os.ReadFile(a.browserFile()); err == nil {
		a.browser = string(b)
	}
	hidden := slices.Contains(os.Args[1:], "--hidden")

	manager.LocalTorrents, manager.Shell = localTorrents(), thisProgram()
	unique := "app.barq.desktop"
	if os.Getenv("BARQ_DATA") != "" {
		unique += fmt.Sprintf(".%x", dir) // test copies do not disturb the real one
	}
	a.app = application.New(application.Options{
		Name:        "Barq",
		Description: "Download manager",
		Icon:        icon,
		Services:    []application.Service{application.NewService(a), application.NewService(a.notes)},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(assets), DisableLogging: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: unique,
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				if a.m == nil || a.main == nil {
					return // still starting
				}
				a.ShowMain()
				if o := a.fromArgs(d.Args, d.WorkingDir); o != nil {
					a.emit(message{Open: o})
				}
			},
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           filepath.Join(dir, "webview"),
			AdditionalBrowserArgs:         browserArgs(),
		},
		OnShutdown: a.shutdown,
	})

	// Only the first Barq comes this far, so nobody else is working on this.
	if err := update.Recover(home()); err != nil {
		log.Printf("after an update: %v", err)
	}
	if a.m, err = manager.New(dir, a.push); err != nil {
		log.Fatal(err)
	}
	a.settleIn(os.Args[1:])
	base, key, local := updateSource()
	a.up.from = update.Source{Base: base, Key: key, Client: a.m.Client(), Agent: "Barq/" + version, Local: local}
	here, _ := os.Getwd()
	a.toOpen = a.fromArgs(os.Args[1:], here)
	a.main = a.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "Barq", URL: "/", Width: 1060, Height: 720, MinWidth: 640, MinHeight: 460,
		Frameless: true, Hidden: hidden, DefaultContextMenuDisabled: true,
		BackgroundColour: application.NewRGB(27, 34, 48),
	})
	a.main.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		a.main.Hide() // downloads go on in the notification area
		e.Cancel()
	})
	a.makeTray()

	l, err := ipc.Serve(a.fromBrowser)
	if err != nil {
		log.Printf("browser link is off: %v", err)
	} else {
		defer l.Close()
	}
	if err := registerHost(dir); err != nil {
		log.Printf("browser helper not registered: %v", err)
	}
	if a.m.Settings().OpenTorrents { // the folder may have been moved
		if err := manager.Shell.Set(true); err != nil {
			log.Printf("not registered for torrents: %v", err)
		}
	}
	a.syncPhone()
	go a.watchUpdates()
	go a.watchClipboard()
	go a.endPeek()

	if err := a.app.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *App) makeTray() {
	ar := a.m.Settings().Lang == "ar"
	t := func(arabic, english string) string {
		if ar {
			return arabic
		}
		return english
	}
	tray := a.app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip("Barq")
	menu := a.app.NewMenu()
	menu.Add(t("افتح برق", "Open Barq")).OnClick(func(*application.Context) { a.ShowMain() })
	menu.Add(t("النافذة الصغيرة", "Mini window")).OnClick(func(*application.Context) { a.ToggleMini() })
	menu.AddSeparator()
	menu.Add(t("إيقاف الكل مؤقتًا", "Pause all")).OnClick(func(*application.Context) { a.PauseAll() })
	menu.Add(t("استكمال الكل", "Resume all")).OnClick(func(*application.Context) { a.ResumeAll() })
	menu.AddSeparator()
	menu.Add(t("خروج", "Quit")).OnClick(func(*application.Context) { a.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(a.ShowMain)
	tray.OnRightClick(func() { tray.OpenMenu() })
	a.tip = func(s string) { tray.SetTooltip(s) }
	go func() {
		last := ""
		for range time.Tick(time.Second) {
			s := "Barq"
			if v := a.speed.Load(); v > 0 {
				s = fmt.Sprintf("Barq  %.1f MB/s", float64(v)/(1<<20))
			}
			if s != last {
				last = s
				a.tip(s)
			}
		}
	}()
}
