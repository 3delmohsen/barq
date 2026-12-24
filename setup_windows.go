package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"barq/internal/ipc"
	"barq/internal/manager"
	"barq/internal/update"
)

// What Barq-Setup.exe (scripts/installer.iss) asks of Barq.exe. None of these
// open a window.
const (
	quitFlag   = "--quit"      // a folder follows: make room there for new files
	removeFlag = "--uninstall" // take back everything Windows and the browsers were told
	eraseFlag  = "--erase"     // with it: the list and the settings too
	langFlag   = "--lang"      // the language of the setup follows, for the first start
)

const (
	// setupID is the AppId in scripts/installer.iss.
	setupID     = "{6B0E4C1D-93A7-4F5C-8E21-7D5A0B9C3F42}"
	uninstaller = "unins000.exe"
	program     = "Barq.exe"
	helper      = "barq-host.exe"
)

// packed is what lies next to Barq.exe. An update may bring files that the
// setup has never heard of, so Barq itself removes them. scripts/build.ps1
// checks that nothing is missing here.
var packed = []string{helper, "extension", "yt-dlp", "README.txt", "LICENSE.txt", "licenses.txt"}

// setupWork does what the setup asks for, and answers false if that was not
// why the program was started.
func setupWork(args []string) bool {
	var err error
	if i := slices.Index(args, quitFlag); i >= 0 {
		if i+1 >= len(args) || !filepath.IsAbs(args[i+1]) {
			err = errors.New("the folder is missing")
		} else {
			err = makeRoom(args[i+1])
		}
	} else if slices.Contains(args, removeFlag) {
		err = uninstall(home(), slices.Contains(args, eraseFlag))
	} else {
		return false
	}
	if err != nil {
		log.Printf("setup: %v", err)
		os.Exit(1)
	}
	return true
}

// within reports whether a file lies in a folder or below it.
func within(dir, file string) bool {
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(dir)), strings.ToLower(filepath.Clean(file)))
	return err == nil && filepath.IsLocal(rel)
}

func imageOf(p windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// endBarq lets the Barq that works on this list quit, from whatever folder it
// was started: a second one would only bring the first to the front. Its
// downloads are saved and go on with the next start. If only is given, a Barq
// from another folder is left alone, and running tells about it.
func endBarq(only string) (running bool, err error) {
	c, err := ipc.Dial()
	if err != nil {
		return false, nil // there is none
	}
	defer c.Close()
	pid, err := c.PID()
	if err != nil {
		return true, err
	}
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return true, err
	}
	defer windows.CloseHandle(p)
	exe := imageOf(p)
	if name := strings.TrimSuffix(filepath.Base(exe), "~"); !strings.EqualFold(name, program) {
		return true, errors.New("not Barq: " + exe)
	}
	if only != "" && !within(only, exe) {
		return true, nil
	}
	patience := uint32(0)
	if b, err := c.Call(json.RawMessage(`{"type":"quit"}`), 5*time.Second); err == nil {
		var a struct{ OK bool }
		if json.Unmarshal(b, &a) == nil && a.OK {
			patience = 15_000
		}
	}
	// Up to 0.6.0 it does not know the word. The list is saved all the time and
	// made for power failures, so ending it does no harm.
	if r, _ := windows.WaitForSingleObject(p, patience); r != windows.WAIT_OBJECT_0 {
		if err := windows.TerminateProcess(p, 1); err != nil {
			return true, err
		}
		if r, _ := windows.WaitForSingleObject(p, 10_000); r != windows.WAIT_OBJECT_0 {
			return true, errors.New("Barq does not end")
		}
	}
	return false, nil
}

// endHelpers ends what was started from the program's folder and accepted by
// want, which sees the path below that folder in lower case.
func endHelpers(app string, want func(rel string) bool) {
	s, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(s)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(s, &e); err == nil; err = windows.Process32Next(s, &e) {
		if e.ProcessID == windows.GetCurrentProcessId() {
			continue
		}
		p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		if exe := imageOf(p); exe != "" && within(app, exe) {
			rel, _ := filepath.Rel(strings.ToLower(filepath.Clean(app)), strings.ToLower(exe))
			if want(rel) && windows.TerminateProcess(p, 1) == nil {
				_, _ = windows.WaitForSingleObject(p, 5000)
			}
		}
		_ = windows.CloseHandle(p)
	}
}

// isPart is true for Barq itself, in case it did not answer, and for yt-dlp.
func isPart(rel string) bool {
	return rel == strings.ToLower(program) || strings.HasPrefix(rel, `yt-dlp\`)
}

func isPartOrHelper(rel string) bool {
	return isPart(rel) || strings.HasPrefix(filepath.Base(rel), helper)
}

// makeRoom prepares a folder for the files of a new version.
func makeRoom(app string) error {
	for end := time.Now().Add(30 * time.Second); update.Busy(app) && time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond) // an update is just being put in place
	}
	_, err := endBarq("")
	endHelpers(app, isPart)
	// A browser keeps its helper running, and may start it again at any moment.
	return errors.Join(err, update.StepAside(app, helper))
}

// uninstall leaves nothing behind in Windows and the browsers. What belongs to
// another copy of Barq stays.
func uninstall(app string, erase bool) error {
	exe := filepath.Join(app, program)
	dir, err := ipc.DataDir()
	if err != nil {
		return err
	}
	other, err := endBarq(app)
	err = errors.Join(err, manager.ForgetAutostart(exe), forgetHost(dir, app))
	if manager.Shell = thisProgram(); manager.Shell.Registered() {
		err = errors.Join(err, manager.Shell.Set(false))
	}
	if thisProgram().Root == "Software" {
		forgetNotes(exe)
	}
	endHelpers(app, isPartOrHelper)
	if erase && !other {
		err = errors.Join(err, eraseData(dir))
	}
	if _, no := os.Stat(filepath.Join(app, uninstaller)); no == nil { // never a folder that was only unpacked
		for _, name := range packed {
			err = errors.Join(err, os.RemoveAll(filepath.Join(app, name)))
		}
		err = errors.Join(err, update.Sweep(app))
	}
	return err
}

// eraseData removes what Barq has written about the user. Everything else in
// that folder stays, and so do the downloaded files.
func eraseData(dir string) error {
	left := []string{
		"barq.json", "barq.json.tmp", "barq.json.bak", "barq.json.damaged", "barq.json.bak.damaged",
		"browser.txt", "barq.sock", "update.zip", hostName + ".json", hostName + ".firefox.json",
		"torrents", "yt-dlp", "webview",
	}
	var err error
	for range 40 { // the window's own processes need a moment to end
		err = nil
		for _, name := range left {
			err = errors.Join(err, os.RemoveAll(filepath.Join(dir, name)))
		}
		if err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	_ = os.Remove(dir) // if it is empty now
	return err
}

// forgetNotes removes what the notifications have registered for this program.
func forgetNotes(exe string) {
	const id = `Software\Classes\AppUserModelId\Barq`
	k, err := registry.OpenKey(registry.CURRENT_USER, id, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	guid, _, _ := k.GetStringValue("CustomActivator")
	k.Close()
	if !strings.HasPrefix(guid, "{") {
		return
	}
	class := `Software\Classes\CLSID\` + guid
	if k, err = registry.OpenKey(registry.CURRENT_USER, class+`\LocalServer32`, registry.QUERY_VALUE); err != nil {
		return
	}
	server, _, _ := k.GetStringValue("")
	k.Close()
	if !strings.Contains(strings.ToLower(server), strings.ToLower(exe)) {
		return
	}
	for _, key := range []string{class + `\LocalServer32`, class, id, `Software\Barq\NotificationCategories`} {
		_ = registry.DeleteKey(registry.CURRENT_USER, key)
	}
	if k, err = registry.OpenKey(registry.CURRENT_USER, `Software\Barq`, registry.QUERY_VALUE); err == nil {
		i, err := k.Stat()
		k.Close()
		if err == nil && i.SubKeyCount == 0 && i.ValueCount == 0 {
			_ = registry.DeleteKey(registry.CURRENT_USER, `Software\Barq`)
		}
	}
}

// tellWindows keeps the version in Windows' list of installed programs right,
// which an update from inside Barq would otherwise leave as it was.
func tellWindows(root, app string) error {
	if root == "" {
		return nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, root+`\Microsoft\Windows\CurrentVersion\Uninstall\`+setupID+`_is1`, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil // it was only unpacked
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if at, _, err := k.GetStringValue("InstallLocation"); err != nil || !strings.EqualFold(filepath.Clean(at), filepath.Clean(app)) {
		return err
	}
	if v, _, _ := k.GetStringValue("DisplayVersion"); v == version {
		return nil
	}
	return k.SetStringValue("DisplayVersion", version)
}

// settleIn repairs what points to the folder of an earlier copy, and takes over
// the language of the setup.
func (a *App) settleIn(args []string) {
	if err := tellWindows(thisProgram().Root, home()); err != nil {
		log.Printf("list of programs: %v", err)
	}
	s := a.m.Settings()
	if s.Autostart && os.Getenv("BARQ_DATA") == "" {
		if err := manager.Autostart(true); err != nil {
			log.Printf("start with Windows: %v", err)
		}
	}
	if i := slices.Index(args, langFlag); i >= 0 && i+1 < len(args) && !s.Welcomed && (args[i+1] == "ar" || args[i+1] == "en") {
		s.Lang = args[i+1]
		if err := a.m.SetSettings(s); err != nil {
			log.Printf("language: %v", err)
		}
	}
}

// quitSoon ends the program after the answer to whoever asked has been sent.
func (a *App) quitSoon() {
	time.AfterFunc(200*time.Millisecond, a.Quit)
}
