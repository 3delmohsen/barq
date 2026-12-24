// publish makes what the updates of Barq need:
//
//	publish key <file>                        makes the key once, and prints its public half
//	publish sign <file> <package> <folder>    puts the package and a signed update.json into a folder
//
// The key file must stay on its owner's computer: whoever has it can give
// every Barq another program. scripts/publish-setup.ps1 and scripts/publish.ps1
// use this.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"barq/internal/update"
)

func load(file string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s is not a key", file)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func public(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

func makeKey(file string) error {
	k, err := load(file)
	if errors.Is(err, fs.ErrNotExist) {
		var f *os.File
		if _, k, err = ed25519.GenerateKey(rand.Reader); err != nil {
			return err
		}
		if f, err = os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err != nil {
			return err
		}
		_, err = f.WriteString(base64.StdEncoding.EncodeToString(k.Seed()) + "\n")
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		return err
	}
	fmt.Println(public(k))
	return nil
}

func sign(file, pack, folder string) error {
	k, err := load(file)
	if err != nil {
		return err
	}
	var built struct{ Key string }
	b, err := os.ReadFile("build/publish.json")
	if err == nil {
		err = json.Unmarshal(b, &built)
	}
	if err != nil {
		return err
	}
	if built.Key != public(k) {
		return errors.New("this is not the key that Barq was built with: every Barq would refuse the update")
	}
	// The name says no version, so that a link to the newest one can stay as it is.
	const name = "Barq-windows-x64.zip"
	v := regexp.MustCompile(`^Barq-(\d+\.\d+\.\d+)\.zip$`).FindStringSubmatch(filepath.Base(pack))
	if v == nil {
		return fmt.Errorf("%s does not look like Barq-1.2.3.zip", pack)
	}
	body, err := os.ReadFile(pack)
	if err != nil {
		return err
	}
	r := update.Release{Version: v[1], File: name, Size: int64(len(body))}
	h := sha256.Sum256(body)
	r.SHA256 = hex.EncodeToString(h[:])
	if b, err = os.ReadFile("build/notes.json"); err != nil {
		return err
	}
	var notes map[string]map[string]string // version -> language -> text
	if err := json.Unmarshal(b, &notes); err != nil {
		return fmt.Errorf("build/notes.json: %w", err)
	}
	if r.Notes = notes[r.Version]; r.Notes["ar"] == "" || r.Notes["en"] == "" {
		return fmt.Errorf("build/notes.json says nothing about %s", r.Version)
	}
	out, err := update.Sign(r, k)
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(folder, 0o755), os.WriteFile(filepath.Join(folder, name), body, 0o644), os.WriteFile(filepath.Join(folder, "update.json"), out, 0o644))
}

func main() {
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "key":
		err = makeKey(os.Args[2])
	case len(os.Args) == 5 && os.Args[1] == "sign":
		err = sign(os.Args[2], os.Args[3], os.Args[4])
	default:
		err = errors.New("usage: publish key <file> | publish sign <file> <package> <folder>")
	}
	if err != nil {
		log.Fatal(err)
	}
}
