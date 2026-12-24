package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// testKey stands for the user's Software key, and BARQ_DATA for the data.
func testKey(t *testing.T) string {
	root := `Software\Barq-test-setup`
	var drop func(string)
	drop = func(p string) {
		if k, err := registry.OpenKey(registry.CURRENT_USER, p, registry.READ); err == nil {
			names, _ := k.ReadSubKeyNames(-1)
			k.Close()
			for _, n := range names {
				drop(p + `\` + n)
			}
			_ = registry.DeleteKey(registry.CURRENT_USER, p)
		}
	}
	drop(root)
	t.Cleanup(func() { drop(root) })
	t.Setenv("BARQ_REGISTRY", root)
	t.Setenv("BARQ_DATA", t.TempDir())
	return root
}

func value(root, key, name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, root+key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(name)
	return s
}

func put(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func names(dir string) string {
	var out []string
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

// TestSetupNames: the setup and the program must speak of the same things.
func TestSetupNames(t *testing.T) {
	b, err := os.ReadFile("scripts/installer.iss")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"{" + setupID + `"`, quitFlag, removeFlag, eraseFlag, langFlag + " {language}"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("installer.iss does not say %s", s)
		}
	}
}

func TestVersionForWindows(t *testing.T) {
	root, app := testKey(t), t.TempDir()
	key := `\Microsoft\Windows\CurrentVersion\Uninstall\` + setupID + `_is1`
	if err := tellWindows(root, app); err != nil || value(root, key, "DisplayVersion") != "" {
		t.Fatal("a copy that was only unpacked is in the list", err)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, root+key, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	_, _ = k.SetStringValue("DisplayVersion", "0.0.1"), k.SetStringValue("InstallLocation", `C:\Elsewhere\`)
	if err := tellWindows(root, app); err != nil || value(root, key, "DisplayVersion") != "0.0.1" {
		t.Error("another copy changed the version", err)
	}
	_ = k.SetStringValue("InstallLocation", app+`\`)
	if err := tellWindows(root, app); err != nil || value(root, key, "DisplayVersion") != version {
		t.Error("the version is not up to date", err)
	}
}

func TestForgetHost(t *testing.T) {
	root := testKey(t)
	dir, app := os.Getenv("BARQ_DATA"), home()
	put(t, app, helper) // next to the test's own program, where it is looked for
	defer os.Remove(filepath.Join(app, helper))
	if err := registerHost(dir); err != nil {
		t.Fatal(err)
	}
	knows := func(browser string) bool {
		return value(root, `\`+browser+`\NativeMessagingHosts\`+hostName, "") != ""
	}
	browsers := []string{`Google\Chrome`, `Microsoft\Edge`, "Mozilla"}
	for _, b := range browsers {
		if !knows(b) {
			t.Fatal(b, "does not know the helper")
		}
	}
	if err := forgetHost(dir, `C:\Elsewhere`); err != nil || !knows(browsers[0]) {
		t.Fatal("removed what belongs to another copy", err)
	}
	if err := forgetHost(dir, app); err != nil {
		t.Fatal(err)
	}
	for _, b := range browsers {
		if knows(b) {
			t.Error(b, "still knows the helper")
		}
	}
	if s := names(dir); s != "" {
		t.Error("left behind:", s)
	}
}

// TestUninstallIsCareful: files of the user, and copies that were only
// unpacked, are not touched.
func TestUninstallIsCareful(t *testing.T) {
	testKey(t)
	app, dir := t.TempDir(), os.Getenv("BARQ_DATA")
	put(t, app, append([]string{program, "extension/manifest.json", "yt-dlp/yt-dlp.exe", "ffmpeg.exe", ".barq-old/barq-host.exe.1"}, helper, "README.txt", "LICENSE.txt", "licenses.txt")...)
	put(t, dir, "barq.json", "barq.json.bak", "browser.txt", "torrents/a", "yt-dlp/b", "webview/c/d", "mine.txt")
	a, d := names(app), names(dir)
	if err := uninstall(app, false); err != nil || names(app) != a || names(dir) != d {
		t.Fatal("changed a folder without an uninstaller:", names(app), names(dir), err)
	}
	put(t, app, uninstaller)
	if err := uninstall(app, true); err != nil || names(app) != "Barq.exe ffmpeg.exe "+uninstaller {
		t.Error(names(app), err)
	}
	if names(dir) != "mine.txt" {
		t.Error("the data:", names(dir))
	}
}

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		dir, file string
		want      bool
	}{
		{`C:\Apps\Barq`, `c:\apps\barq\Barq.exe`, true},
		{`C:\Apps\Barq\`, `C:\Apps\Barq\yt-dlp\yt-dlp.exe`, true},
		{`C:\Apps\Barq`, `C:\Apps\Barq2\Barq.exe`, false},
		{`C:\Apps\Barq`, `C:\Apps\Barq.exe`, false},
		{`C:\Apps\Barq`, `D:\Apps\Barq\Barq.exe`, false},
	} {
		if within(c.dir, c.file) != c.want {
			t.Errorf("%+v", c)
		}
	}
}
