package manager

import (
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	shell32         = windows.NewLazySystemDLL("shell32.dll")
	powrprof        = windows.NewLazySystemDLL("powrprof.dll")
	shFileOperation = shell32.NewProc("SHFileOperationW")
	setSuspendState = powrprof.NewProc("SetSuspendState")
)

func downloadsDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

// fileVersion is the version that Windows shows for a program, 0 if it has none.
func fileVersion(path string) uint64 {
	n, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || n == 0 {
		return 0
	}
	b := make([]byte, n)
	var v *windows.VS_FIXEDFILEINFO
	var size uint32
	if windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&b[0])) != nil ||
		windows.VerQueryValue(unsafe.Pointer(&b[0]), `\`, unsafe.Pointer(&v), &size) != nil || v == nil {
		return 0
	}
	return uint64(v.FileVersionMS)<<32 | uint64(v.FileVersionLS)
}

// protect encrypts cookies and logins so that only this Windows user can read
// them back.
func protect(plain []byte) (string, error) {
	if len(plain) == 0 {
		return "", nil
	}
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return base64.StdEncoding.EncodeToString(unsafe.Slice(out.Data, out.Size)), nil
}

func unprotect(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil, err
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

// recycle moves a file to the Recycle Bin, never deleting it for good.
func recycle(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // the list ends with an empty string
	op := struct {
		hwnd   uintptr
		fn     uint32
		from   *uint16
		to     *uint16
		flags  uint16
		abort  int32
		names  uintptr
		titles *uint16
	}{fn: 3 /* FO_DELETE */, from: &from[0], flags: 0x40 | 0x10 | 0x4 | 0x400 | 0x4000}
	// ALLOWUNDO | NOCONFIRMATION | SILENT | NOERRORUI | WANTNUKEWARNING
	if r, _, _ := shFileOperation.Call(uintptr(unsafe.Pointer(&op))); r != 0 || op.abort != 0 {
		return errors.New("could not move the file to the Recycle Bin")
	}
	return nil
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func setAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue("Barq"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("Barq", `"`+exe+`" --hidden`)
}

// Autostart lets Windows start this program, wherever it lies now.
func Autostart(on bool) error { return setAutostart(on) }

// ForgetAutostart does nothing if Windows starts another copy of the program.
func ForgetAutostart(exe string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if s, _, _ := k.GetStringValue("Barq"); !strings.HasPrefix(strings.ToLower(s), strings.ToLower(`"`+exe+`"`)) {
		return nil
	}
	return setAutostart(false)
}

// PowerOff performs the action chosen for the end of the queue.
func PowerOff(action string) error {
	switch action {
	case "sleep", "hibernate":
		h := uintptr(0)
		if action == "hibernate" {
			h = 1
		}
		if r, _, err := setSuspendState.Call(h, 0, 0); r == 0 {
			return err
		}
	case "shutdown":
		cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe"), "/s", "/t", "0")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Run()
	}
	return nil
}

func pickProxy(server, skip string, u *url.URL) (*url.URL, error) {
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return nil, nil
	}
	for _, p := range strings.Split(skip, ";") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "<local>" && !strings.Contains(host, ".") {
			return nil, nil
		}
		if ok, _ := filepath.Match(p, host); ok && p != "" {
			return nil, nil
		}
	}
	pick := ""
	for _, p := range strings.Split(server, ";") {
		scheme, addr, ok := strings.Cut(strings.TrimSpace(p), "=")
		switch {
		case !ok && scheme != "":
			pick = scheme
		case strings.EqualFold(scheme, u.Scheme):
			pick = addr
		case strings.EqualFold(scheme, "socks") && pick == "":
			pick = "socks5://" + addr
		}
	}
	if pick == "" {
		return nil, nil
	}
	if !strings.Contains(pick, "://") {
		pick = "http://" + pick
	}
	return url.Parse(pick)
}

func findFFmpeg(set string) string {
	if set != "" {
		if fi, err := os.Stat(set); err == nil && !fi.IsDir() {
			return set
		}
	}
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), "ffmpeg.exe"); exists(p) {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg.exe"); err == nil {
		return p
	}
	found, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WinGet\Packages\Gyan.FFmpeg*\*\bin\ffmpeg.exe`))
	if len(found) > 0 {
		return found[len(found)-1]
	}
	return ""
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
