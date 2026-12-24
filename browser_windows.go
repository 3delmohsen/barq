package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"barq/internal/shell"
)

const (
	hostName = "app.barq.host"
	// extensionID follows from the "key" in extension/manifest.json.
	extensionID = "gfbdldaipoikkclcmnncbplapicnikmf"
	// firefoxID is the one that cmd/editions writes into the edition for Firefox.
	firefoxID = "{5f88d072-7dd3-4592-8c4b-aede8c33cf47}"
)

// thisProgram is what Windows may be told to start.
func thisProgram() shell.App {
	exe, err := os.Executable()
	if err != nil {
		return shell.App{}
	}
	if os.Getenv("BARQ_DATA") != "" {
		return shell.App{Root: registryRoot(), Exe: exe} // test copies leave the registry alone
	}
	return shell.App{Root: "Software", Exe: exe}
}

type link struct {
	file, who string // Firefox has another word for who may come in
	ids       []string
	browsers  []string
}

func links() []link {
	return []link{
		{hostName + ".json", "allowed_origins", published.origins(), []string{`Google\Chrome`, `Microsoft\Edge`}},
		{hostName + ".firefox.json", "allowed_extensions", []string{firefoxID}, []string{"Mozilla"}},
	}
}

// forgetHost takes back what registerHost did, if it did it for the helper in
// this folder.
func forgetHost(dir, app string) error {
	root := thisProgram().Root
	var errs error
	for _, x := range links() {
		manifest := filepath.Join(dir, x.file)
		var m struct{ Path string }
		if b, err := os.ReadFile(manifest); err != nil || json.Unmarshal(b, &m) != nil || !strings.EqualFold(filepath.Dir(m.Path), filepath.Clean(app)) {
			continue
		}
		for _, browser := range x.browsers {
			key := root + `\` + browser + `\NativeMessagingHosts\` + hostName
			k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
			if root == "" || err != nil {
				continue
			}
			at, _, _ := k.GetStringValue("")
			k.Close()
			if at == manifest {
				errs = errors.Join(errs, registry.DeleteKey(registry.CURRENT_USER, key))
			}
		}
		errs = errors.Join(errs, os.Remove(manifest))
	}
	return errs
}

// registerHost tells Chrome, Edge and Firefox where the helper is. It runs at
// every start, so moving the program's folder repairs itself.
func registerHost(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	host := filepath.Join(filepath.Dir(exe), "barq-host.exe")
	if _, err := os.Stat(host); err != nil {
		return err
	}
	root := "Software"
	if os.Getenv("BARQ_DATA") != "" {
		root = registryRoot() // test copies leave the registry alone
	}
	var errs error
	for _, x := range links() {
		manifest := filepath.Join(dir, x.file)
		b, _ := json.MarshalIndent(map[string]any{
			"name": hostName, "description": "Barq download manager", "path": host, "type": "stdio", x.who: x.ids,
		}, "", "  ")
		if err := os.WriteFile(manifest, b, 0o644); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		for _, browser := range x.browsers {
			if root == "" {
				continue
			}
			k, _, err := registry.CreateKey(registry.CURRENT_USER, root+`\`+browser+`\NativeMessagingHosts\`+hostName, registry.SET_VALUE)
			if err == nil {
				err = k.SetStringValue("", manifest)
				k.Close()
			}
			errs = errors.Join(errs, err)
		}
	}
	return errs
}
