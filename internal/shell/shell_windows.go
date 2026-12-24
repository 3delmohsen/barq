// Package shell makes Windows open torrents with this program, once the user
// has asked for it, and takes all of it back when they change their mind.
package shell

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// LinkFlag stands before a link that Windows hands over. Web pages can start
// the program this way, so what follows is a magnet link and never a file.
const LinkFlag = "--link"

const (
	name       = "Barq"
	magnetID   = "Barq.magnet"
	torrentID  = "Barq.torrent"
	command    = `\shell\open\command`
	openWith   = `\Classes\.torrent\OpenWithProgids`
	registered = `\RegisteredApplications`
)

// App is this program as Windows should know it.
type App struct {
	Root string // the user's Software key; tests have their own, "" = leave Windows alone
	Exe  string

	// opener returns the program Windows starts for "magnet" or ".torrent",
	// nil = ask Windows, which also knows programs installed for everybody.
	opener func(what string) string
}

// free reports that no other program opens these. One that was removed and
// left its entry behind does not count.
func (a App) free(what string) bool {
	exe := ""
	if a.opener != nil {
		exe = a.opener(what)
	} else {
		exe = ask(what, 2 /* ASSOCSTR_EXECUTABLE */)
	}
	if exe == "" || strings.EqualFold(filepath.Clean(exe), filepath.Clean(a.Exe)) {
		return true
	}
	_, err := os.Stat(exe)
	return err != nil
}

// Registered reports whether what is registered under our name starts this
// very program, and not another copy of it.
func (a App) Registered() bool {
	return a.Root != "" && strings.HasPrefix(strings.ToLower(a.read(`\Classes\`+torrentID+command)), strings.ToLower(`"`+a.Exe+`" `))
}

// Set registers the program for magnet links and .torrent files, or removes
// that. What belongs to another program is never touched: if one is already
// chosen, the user picks Barq in the settings of Windows.
func (a App) Set(on bool) error {
	if a.Root == "" {
		return nil
	}
	// The link type itself is ours if it runs what our own entry runs.
	mine := a.read(`\Classes\`+magnetID+command) != "" && a.read(`\Classes\`+magnetID+command) == a.read(`\Classes\magnet`+command)
	var err error
	if on {
		err = a.add(mine || !a.has(`\Classes\magnet`) && a.free("magnet"))
	} else {
		err = a.remove(mine)
	}
	if err == nil && a.Root == `Software` {
		changed.Call(0x08000000 /* SHCNE_ASSOCCHANGED */, 0, 0, 0)
	}
	return err
}

func (a App) add(magnet bool) error {
	link, file := `"`+a.Exe+`" `+LinkFlag+` "%1"`, `"`+a.Exe+`" "%1"`
	icon := `"` + a.Exe + `",0`
	err := errors.Join(
		a.write(`\Classes\`+magnetID, "", "Magnet link"),
		a.write(`\Classes\`+magnetID, "URL Protocol", ""),
		a.write(`\Classes\`+magnetID+`\DefaultIcon`, "", icon),
		a.write(`\Classes\`+magnetID+command, "", link),
		a.write(`\Classes\`+torrentID, "", "Torrent"),
		a.write(`\Classes\`+torrentID+`\DefaultIcon`, "", icon),
		a.write(`\Classes\`+torrentID+command, "", file),
		a.write(openWith, torrentID, ""),
		// With these it is offered in Settings > Default apps.
		a.write(`\Barq\Capabilities`, "ApplicationName", name),
		a.write(`\Barq\Capabilities`, "ApplicationDescription", "Barq download manager"),
		a.write(`\Barq\Capabilities\URLAssociations`, "magnet", magnetID),
		a.write(`\Barq\Capabilities\FileAssociations`, ".torrent", torrentID),
		a.write(registered, name, a.Root+`\Barq\Capabilities`),
	)
	if magnet {
		err = errors.Join(err,
			a.write(`\Classes\magnet`, "", "URL:magnet"),
			a.write(`\Classes\magnet`, "URL Protocol", ""),
			a.write(`\Classes\magnet`+command, "", link),
		)
	}
	if a.read(`\Classes\.torrent`) == "" && a.free(".torrent") {
		err = errors.Join(err, a.write(`\Classes\.torrent`, "", torrentID))
	}
	return err
}

func (a App) remove(magnet bool) error {
	var err error
	tree := func(top string, parts ...string) {
		for _, p := range parts {
			err = errors.Join(err, a.drop(top+p))
		}
	}
	if magnet {
		tree(`\Classes\magnet`, command)
		for _, v := range []string{"", "URL Protocol"} {
			err = errors.Join(err, a.unset(`\Classes\magnet`, v))
		}
		for _, p := range []string{`\shell\open`, `\shell`, ``} {
			a.tidy(`\Classes\magnet` + p)
		}
	}
	for _, id := range []string{magnetID, torrentID} {
		tree(`\Classes\`+id, command, `\shell\open`, `\shell`, `\DefaultIcon`, ``)
	}
	tree(`\Barq`, `\Capabilities\URLAssociations`, `\Capabilities\FileAssociations`, `\Capabilities`)
	a.tidy(`\Barq`)
	err = errors.Join(err, a.unset(registered, name), a.unset(openWith, torrentID))
	if a.read(`\Classes\.torrent`) == torrentID {
		err = errors.Join(err, a.unset(`\Classes\.torrent`, ""))
	}
	a.tidy(openWith)
	a.tidy(`\Classes\.torrent`)
	return err
}

func (a App) has(key string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, a.Root+key, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
	}
	return err == nil
}

// read returns the unnamed value of a key, "" if there is none.
func (a App) read(key string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, a.Root+key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue("")
	return s
}

func (a App) write(key, value, text string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, a.Root+key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(value, text)
}

func (a App) unset(key, value string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, a.Root+key, registry.SET_VALUE)
	if err != nil {
		return unlessMissing(err)
	}
	defer k.Close()
	return unlessMissing(k.DeleteValue(value))
}

func (a App) drop(key string) error {
	return unlessMissing(registry.DeleteKey(registry.CURRENT_USER, a.Root+key))
}

// tidy removes a key if nothing is left in it.
func (a App) tidy(key string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, a.Root+key, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	i, err := k.Stat()
	k.Close()
	if err == nil && i.SubKeyCount == 0 && i.ValueCount == 0 {
		_ = a.drop(key)
	}
}

func unlessMissing(err error) error {
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

var (
	shlwapi = windows.NewLazySystemDLL("shlwapi.dll")
	assoc   = shlwapi.NewProc("AssocQueryStringW")
	changed = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")
)

// Opener is the program that Windows starts for magnet links now.
type Opener struct {
	Mine bool   `json:"mine"`
	Name string `json:"name"` // of the other program, "" = none
}

func (a App) Opener() Opener {
	exe := ask("magnet", 2 /* ASSOCSTR_EXECUTABLE */)
	if strings.EqualFold(filepath.Clean(exe), filepath.Clean(a.Exe)) {
		return Opener{Mine: true}
	}
	n := ask("magnet", 4 /* ASSOCSTR_FRIENDLYAPPNAME */)
	if n == "" && exe != "" {
		n = strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
	}
	return Opener{Name: n}
}

// ask looks up a link type, or a file type if it begins with a dot.
func ask(kind string, what uintptr) string {
	s, err := windows.UTF16PtrFromString(kind)
	if err != nil {
		return ""
	}
	flags := uintptr(0x1000) // ASSOCF_IS_PROTOCOL
	if strings.HasPrefix(kind, ".") {
		flags = 0x400 // ASSOCF_INIT_IGNOREUNKNOWN
	}
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	r, _, _ := assoc.Call(flags, what, uintptr(unsafe.Pointer(s)), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// Choose opens the page of Windows where the user picks Barq.
func Choose() error {
	verb, _ := windows.UTF16PtrFromString("open")
	page, _ := windows.UTF16PtrFromString("ms-settings:defaultapps?registeredAppUser=" + name)
	return windows.ShellExecute(0, verb, page, nil, nil, windows.SW_SHOWNORMAL)
}
