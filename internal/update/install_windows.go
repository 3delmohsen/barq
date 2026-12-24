package update

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// The new version is unpacked into a folder next to the old one. Then the new
// Barq.exe is started from there, waits until the old one has ended, and
// exchanges the files. Barq.exe itself comes last and in a single step, so at
// every moment there is one that starts, and that one knows how to go on:
//
//	no .barq-old                     nothing has been exchanged yet
//	.barq-old, and .barq-new/Barq.exe  it broke off in the middle: go back
//	.barq-old alone                  it is done: tidy up
const (
	program  = "Barq.exe"
	newDir   = ".barq-new"
	oldDir   = ".barq-old"
	lockName = ".barq-lock"
	none     = ".none" // stands in .barq-old for something the old version did not have

	inPackage = "Barq/" // the folder inside the package

	InstallFlag = "--install" // folder and process id follow
	DoneFlag    = "--updated"
	FailedFlag  = "--update-failed"
)

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// stubborn is how long a file may be in use by something, such as a virus
// scanner, before it counts as an error.
var stubborn = 15 * time.Second

func insist(do func() error) error {
	end := time.Now().Add(stubborn)
	for {
		err := do()
		if err == nil || errors.Is(err, fs.ErrNotExist) || time.Now().After(end) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func rename(from, to string) error { return insist(func() error { return os.Rename(from, to) }) }
func remove(p string) error        { return insist(func() error { return os.RemoveAll(p) }) }

// Unpack puts the content of a checked package next to the program.
func Unpack(file, app string) (err error) {
	if err := errors.Join(remove(filepath.Join(app, oldDir)), remove(filepath.Join(app, newDir))); err != nil {
		return errors.Join(ErrFolder, err)
	}
	dir := filepath.Join(app, newDir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return errors.Join(ErrFolder, err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	z, err := zip.OpenReader(file)
	if err != nil {
		return errors.Join(ErrPackage, err)
	}
	defer z.Close()
	room := int64(2 << 30)
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, inPackage)
		if ok && name == "" {
			continue
		}
		local := filepath.FromSlash(name)
		if !ok || strings.Contains(name, `\`) || !filepath.IsLocal(local) || strings.HasPrefix(name, ".barq-") {
			return fmt.Errorf("%w: %q", ErrPackage, f.Name)
		}
		to := filepath.Join(dir, local)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
			continue
		}
		n, err := extract(f, to, room)
		if err != nil {
			return err
		}
		if room -= n; room <= 0 {
			return fmt.Errorf("%w: too large", ErrPackage)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, program)); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: no %s", ErrPackage, program)
	}
	return nil
}

func extract(f *zip.File, to string, room int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return 0, err
	}
	r, err := f.Open()
	if err != nil {
		return 0, errors.Join(ErrPackage, err)
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, io.LimitReader(r, room))
	return n, errors.Join(err, w.Close())
}

// step is called before every change on the disk, so that tests can let the
// power fail there.
var step = func(string) error { return nil }

// exchange puts the unpacked version in place. Barq must not be running.
func exchange(app string) error {
	fresh, old := filepath.Join(app, newDir), filepath.Join(app, oldDir)
	if !exists(filepath.Join(fresh, program)) {
		return ErrPackage
	}
	list, err := os.ReadDir(fresh)
	if err != nil {
		return err
	}
	if err := step("begin"); err != nil {
		return err
	}
	if err := os.Mkdir(old, 0o755); err != nil {
		return err
	}
	for _, e := range list {
		name := e.Name()
		if name == program {
			continue
		}
		if err := step("away " + name); err != nil {
			return err
		}
		if exists(filepath.Join(app, name)) {
			err = rename(filepath.Join(app, name), filepath.Join(old, name))
		} else {
			err = os.WriteFile(filepath.Join(old, name+none), nil, 0o644)
		}
		if err != nil {
			return err
		}
		if err := step("in " + name); err != nil {
			return err
		}
		if err := rename(filepath.Join(fresh, name), filepath.Join(app, name)); err != nil {
			return err
		}
	}
	if err := step("program"); err != nil {
		return err
	}
	return rename(filepath.Join(fresh, program), filepath.Join(app, program)) // replaces it in one step
}

// Recover tidies up after an update, or goes back to the old version if it
// broke off. Every start of the program calls it.
func Recover(app string) error {
	fresh, old := filepath.Join(app, newDir), filepath.Join(app, oldDir)
	if !exists(old) {
		if exists(fresh) {
			return os.RemoveAll(fresh)
		}
		return nil
	}
	if exists(filepath.Join(fresh, program)) {
		list, err := os.ReadDir(old)
		if err != nil {
			return err
		}
		for _, e := range list {
			name, added := strings.CutSuffix(e.Name(), none)
			if exists(filepath.Join(app, name)) { // the new one
				if err := rename(filepath.Join(app, name), filepath.Join(fresh, name)); err != nil {
					return err
				}
			}
			if added {
				err = os.Remove(filepath.Join(old, e.Name()))
			} else {
				err = rename(filepath.Join(old, name), filepath.Join(app, name))
			}
			if err != nil {
				return err
			}
		}
	}
	// What a browser still uses stays until the next start.
	return errors.Join(os.RemoveAll(old), os.RemoveAll(fresh))
}

// StepAside makes way for a new version of a file that is running and so cannot
// be written to. One of the next starts removes the old one.
func StepAside(app, name string) error {
	if exists(filepath.Join(app, newDir, program)) {
		_ = Recover(app) // an update broke off here
	}
	p := filepath.Join(app, name)
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err == nil {
		return f.Close()
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	old := filepath.Join(app, oldDir)
	if err := os.MkdirAll(old, 0o755); err != nil {
		return err
	}
	return os.Rename(p, filepath.Join(old, name+"."+strconv.FormatInt(time.Now().UnixNano(), 36)))
}

// Sweep removes what updates have left in the program's folder.
func Sweep(app string) error {
	return errors.Join(remove(filepath.Join(app, newDir)), remove(filepath.Join(app, oldDir)))
}

// lock is held while files are exchanged. Windows gives it back by itself when
// the program that holds it ends, however it ends.
func lock(app string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(filepath.Join(app, lockName))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
}

// Busy reports whether the files of the program are being exchanged now.
func Busy(app string) bool {
	if !exists(filepath.Join(app, lockName)) {
		return false
	}
	h, err := lock(app)
	if err == nil {
		_ = windows.CloseHandle(h)
	}
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func launch(exe, dir string, args ...string) error {
	run := func(flags uint32) error {
		c := exec.Command(exe, args...)
		c.Dir = dir
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		return c.Start()
	}
	// A browser may have started us, and ends everything it has started.
	const detached, breakaway = 0x00000008, 0x01000000
	if run(detached|breakaway) == nil {
		return nil
	}
	return run(detached)
}

// Begin starts the unpacked version, which waits for this process to end. If
// it does not get to work, everything stays as it is.
func Begin(app string) error {
	if err := launch(filepath.Join(app, newDir, program), app, InstallFlag, app, strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	for range 100 {
		if Busy(app) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the new version did not start")
}

// Install is what the new Barq.exe does when it is started with InstallFlag.
func Install(args []string) error {
	if len(args) != 2 {
		return errors.New("folder and process id are missing")
	}
	app := args[0]
	pid, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil || !filepath.IsAbs(app) {
		return errors.New("folder or process id is wrong")
	}
	h, err := lock(app)
	if err != nil {
		return err
	}
	if p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
		_, _ = windows.WaitForSingleObject(p, 60_000)
		_ = windows.CloseHandle(p)
	}
	flag := DoneFlag
	if err = exchange(app); err != nil {
		flag, err = FailedFlag, errors.Join(err, Recover(app))
	}
	_ = windows.CloseHandle(h)
	return errors.Join(err, launch(filepath.Join(app, program), app, flag))
}
