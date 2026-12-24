package manager

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type storeFile struct {
	Version  int      `json:"version"`
	Settings Settings `json:"settings"`
	Items    []*Item  `json:"items"`

	Logins    map[string]string `json:"logins,omitempty"`    // site -> encrypted name and password
	RemoteKey string            `json:"remoteKey,omitempty"` // encrypted
}

// writeAtomic replaces a file so that a crash leaves either the old or the
// new version, never half of one.
func writeAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// load reads the list, falling back to the previous copy if the file is
// damaged. A damaged file is kept for inspection, not overwritten.
func load(dir string) storeFile {
	main := filepath.Join(dir, "barq.json")
	for _, p := range []string{main, main + ".bak"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := storeFile{Settings: defaults()}
		if json.Unmarshal(b, &s) == nil {
			if p == main {
				_ = os.WriteFile(main+".bak", b, 0o600)
			}
			s.Settings.clean()
			return s
		}
		_ = os.Rename(p, p+".damaged")
	}
	return storeFile{Settings: defaults()}
}
