// editions packs the browser extension for the places that hand it out:
//
//	barq-firefox-<version>.zip  for Mozilla, which signs it
//	barq-chrome-<version>.zip   for the stores of Chrome and Edge
//
// Run it from the project folder: go run ./cmd/editions <folder>
package main

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FirefoxID is known to Mozilla from the first signing on and must stay.
// The program lets it in, see browser_windows.go.
const FirefoxID = "{5f88d072-7dd3-4592-8c4b-aede8c33cf47}"

type manifest = map[string]any

func firefox(m manifest) {
	delete(m, "key")
	delete(m, "minimum_chrome_version")
	m["background"] = manifest{"scripts": []string{"background.js"}, "type": "module"}
	m["browser_specific_settings"] = manifest{"gecko": manifest{
		"id": FirefoxID, "strict_min_version": "140.0",
		// Mozilla counts what is given to a program on the same computer:
		// addresses of downloads and pages, cookies that a download needs, and
		// the links and titles of a page.
		"data_collection_permissions": manifest{"required": []string{"authenticationInfo", "browsingActivity", "websiteContent"}},
	}}
}

// store makes the edition for the stores of Chrome and Edge. They give it an
// identity of their own, and do not allow downloading from YouTube.
func store(m manifest) { delete(m, "key") }

func pack(to string, change func(manifest), replace map[string]string) error {
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	err = filepath.WalkDir("extension", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.ToSlash(path), "extension/")
		if s, ok := replace[name]; ok {
			b = []byte(s)
		}
		if name == "manifest.json" {
			var m manifest
			if err := json.Unmarshal(b, &m); err != nil {
				return err
			}
			change(m)
			if b, err = json.MarshalIndent(m, "", "  "); err != nil {
				return err
			}
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err == nil {
			_, err = w.Write(b)
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return f.Close()
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: editions <folder>")
	}
	b, err := os.ReadFile("extension/manifest.json")
	if err != nil {
		log.Fatal(err)
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(os.Args[1], 0o755); err != nil {
		log.Fatal(err)
	}
	for _, e := range []struct {
		name    string
		change  func(manifest)
		replace map[string]string
	}{
		{"firefox", firefox, nil},
		{"chrome", store, map[string]string{"edition.js": "export const STORE = true;\n"}},
	} {
		if err := pack(filepath.Join(os.Args[1], "barq-"+e.name+"-"+m.Version+".zip"), e.change, e.replace); err != nil {
			log.Fatal(err)
		}
	}
}
