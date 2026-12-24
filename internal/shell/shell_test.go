package shell

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The test program also plays the program that Windows starts, and a second
// copy of itself that opens a link.
func TestMain(m *testing.M) {
	if f := os.Getenv("SHELL_TEST_ARGS"); f != "" && os.Getenv("SHELL_TEST_ROOT") == "" {
		b, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(f+".tmp", b, 0o600)
		_ = os.Rename(f+".tmp", f)
		return
	}
	if root := os.Getenv("SHELL_TEST_ROOT"); root != "" {
		asWindows(root)
		return
	}
	os.Exit(m.Run())
}

func testApp(t *testing.T) App {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := App{Root: fmt.Sprintf(`Software\Barq-test-%d`, time.Now().UnixNano()), Exe: exe, opener: func(string) string { return "" }}
	t.Cleanup(func() { wipe(t, a.Root) })
	return a
}

// wipe removes a test key and everything in it.
func wipe(t *testing.T, path string) {
	if !strings.HasPrefix(path, `Software\Barq-test-`) {
		t.Fatal("not a test key: ", path)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		return
	}
	subs, _ := k.ReadSubKeyNames(-1)
	k.Close()
	for _, s := range subs {
		wipe(t, path+`\`+s)
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
		t.Error(err)
	}
}

// dump lists everything below a key.
func dump(root, path string) []string {
	k, err := registry.OpenKey(registry.CURRENT_USER, root+path, registry.READ)
	if err != nil {
		return nil
	}
	defer k.Close()
	out := []string{path}
	names, _ := k.ReadValueNames(-1)
	for _, n := range names {
		s, _, _ := k.GetStringValue(n)
		out = append(out, path+" ["+n+"] "+s)
	}
	subs, _ := k.ReadSubKeyNames(-1)
	for _, s := range subs {
		out = append(out, dump(root, path+`\`+s)...)
	}
	return out
}

func TestOnAndOff(t *testing.T) {
	other := `"C:\Other\other.exe" "%1"`
	for name, before := range map[string][][3]string{
		"nothing there": {{``, "", ""}},
		"another program is the one": {
			{`\Classes\magnet`, "", "URL:Magnet"}, {`\Classes\magnet`, "URL Protocol", ""}, {`\Classes\magnet` + command, "", other},
			{`\Classes\.torrent`, "", "Other.File"}, {openWith, "Other.File", ""}, {registered, "Other", `Software\Other\Capabilities`},
			{`\Barq`, "something", "else"},
		},
		"a type without a program": {{`\Classes\magnet`, "URL Protocol", ""}, {`\Classes\.torrent`, "Content Type", "application/x-bittorrent"}},
	} {
		a := testApp(t)
		for _, v := range append(before, [3]string{registered, `Other two`, `x`}, [3]string{`\Classes\.other`, "", "x"}) { // these always exist
			if err := a.write(v[0], v[1], v[2]); err != nil {
				t.Fatal(err)
			}
		}
		was := strings.Join(dump(a.Root, ""), "\n")
		taken := a.has(`\Classes\magnet`)
		if err := a.Set(true); err != nil {
			t.Fatal(name, err)
		}
		first := strings.Join(dump(a.Root, ""), "\n")
		if got := a.read(`\Classes\magnet` + command); taken == strings.Contains(got, a.Exe) {
			t.Errorf("%s: magnet links run %q", name, got)
		}
		if !strings.Contains(first, `\Classes\Barq.magnet`+command+` [] "`+a.Exe+`" --link "%1"`) || !strings.Contains(first, `[Barq] `+a.Root+`\Barq\Capabilities`) {
			t.Errorf("%s: not registered\n%s", name, first)
		}

		// The folder was moved, and the program starts again.
		moved := a
		moved.Exe = `D:\New place\Barq.exe`
		if err := moved.Set(true); err != nil {
			t.Fatal(name, err)
		}
		if now := strings.Join(dump(a.Root, ""), "\n"); now != strings.ReplaceAll(first, a.Exe, moved.Exe) {
			t.Errorf("%s: after moving\n%s", name, now)
		}

		for range 2 { // the second time there is nothing to do
			if err := moved.Set(false); err != nil {
				t.Fatal(name, err)
			}
			if now := strings.Join(dump(a.Root, ""), "\n"); now != was {
				t.Errorf("%s: not as before\n%s\n-- was\n%s", name, now, was)
			}
		}
	}
}

// TestInstalledForEverybody: the other program is not in the user's part of
// the registry, where our entry would quietly take its place.
func TestInstalledForEverybody(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other.exe")
	for _, there := range []bool{true, false} {
		if there {
			if err := os.WriteFile(other, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(other); err != nil { // removed, but its entry stayed
			t.Fatal(err)
		}
		a := testApp(t)
		a.opener = func(string) string { return other }
		if err := a.Set(true); err != nil {
			t.Fatal(err)
		}
		if a.has(`\Classes\magnet`) == there || (a.read(`\Classes\.torrent`) == torrentID) == there {
			t.Errorf("other program there: %v\n%s", there, strings.Join(dump(a.Root, ""), "\n"))
		}
		if a.read(registered) != "" || a.read(`\Classes\`+magnetID+command) == "" {
			t.Error("Barq cannot be chosen in Windows")
		}
		a.opener = func(string) string { return a.Exe } // chosen there, next start
		if err := a.Set(true); err != nil || !a.has(`\Classes\magnet`) {
			t.Error("chosen, but not complete", err)
		}
	}
	// What Windows says about types that every PC has, and one that none has.
	if x, y, z := ask("http", 2), ask(".txt", 2), ask(".barq-none", 2); !strings.Contains(strings.ToLower(x+y), ".exe") || z != "" {
		t.Errorf("%q %q %q", x, y, z)
	}
}

// TestTakenLater: another program made itself the one after us.
func TestTakenLater(t *testing.T) {
	a := testApp(t)
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	other := `"C:\Other\other.exe" "%1"`
	_ = a.write(`\Classes\magnet`+command, "", other)
	_ = a.write(`\Classes\.torrent`, "", "Other.File")
	if err := a.Set(true); err != nil || a.read(`\Classes\magnet`+command) != other || a.read(`\Classes\.torrent`) != "Other.File" {
		t.Error("taken back without asking", err)
	}
	if err := a.Set(false); err != nil || a.read(`\Classes\magnet`+command) != other || a.read(`\Classes\.torrent`) != "Other.File" {
		t.Error("removed what is not ours", err)
	}
	if left := strings.Join(dump(a.Root, ""), "\n"); strings.Contains(left, "Barq.") {
		t.Error("left behind:\n", left)
	}
}

func TestLeaveWindowsAlone(t *testing.T) {
	if err := (App{Exe: "x"}).Set(true); err != nil {
		t.Fatal(err)
	}
}

// TestWindowsStartsIt lets Windows itself read what was written and start the
// program. Finding the type by its name is left out: that needs the real key.
func TestWindowsStartsIt(t *testing.T) {
	a := testApp(t)
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	// Windows starts it with the long name, and TEMP may hold a short one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a b & ملف.torrent")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=a%20b"
	for _, c := range []struct{ what, class, want string }{
		{link, magnetID, `["--link","` + link + `"]`},
		{link, "magnet", `["--link","` + link + `"]`},
		{file, torrentID, ""},
	} {
		if c.want == "" {
			b, _ := json.Marshal([]string{file})
			c.want = string(b)
		} else {
			b, _ := json.Marshal([]string{LinkFlag, link})
			c.want = string(b)
		}
		out := filepath.Join(dir, fmt.Sprint(time.Now().UnixNano()))
		cmd := exec.Command(a.Exe)
		cmd.Env = append(os.Environ(), "SHELL_TEST_ROOT="+a.Root, "SHELL_TEST_ARGS="+out, "SHELL_TEST_OPEN="+c.what, "SHELL_TEST_CLASS="+c.class)
		said, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", c.class, err, said)
		}
		if !strings.Contains(string(said), a.Exe) {
			t.Errorf("Windows does not name our program: %s", said)
		}
		var got []byte
		for range 100 {
			if got, err = os.ReadFile(out); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if string(got) != c.want {
			t.Errorf("%s: started with %s, want %s", c.class, got, c.want)
		}
	}
}

// asWindows opens a link or a file with one of the types that were written.
func asWindows(root string) {
	fail := func(err error) {
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, root+`\Classes\`+os.Getenv("SHELL_TEST_CLASS"), registry.READ)
	fail(err)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	r, _, _ := shlwapi.NewProc("AssocQueryStringByKeyW").Call(0, 2 /* ASSOCSTR_EXECUTABLE */, uintptr(k), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	fmt.Println(r, windows.UTF16ToString(buf))
	what, _ := windows.UTF16PtrFromString(os.Getenv("SHELL_TEST_OPEN"))
	fail(os.Unsetenv("SHELL_TEST_ROOT")) // the started copy only writes down its words
	info := struct {
		size, mask  uint32
		hwnd        uintptr
		verb, file  *uint16
		params, dir *uint16
		show        int32
		inst        uintptr
		list        uintptr
		class       *uint16
		key         uintptr
		hot         uint32
		icon        uintptr
		process     uintptr
	}{mask: 0x3 | 0x100 | 0x400, file: what, key: uintptr(k)} // CLASSKEY, NOASYNC, NO_UI
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		fail(err)
	}
}
