//go:build !production

package main

import (
	"os"
	"strings"
	"time"
)

// browserArgs lets tests drive the window. Release builds do not contain it.
func browserArgs() []string {
	if p := os.Getenv("BARQ_DEBUG_PORT"); p != "" {
		return []string{"--remote-debugging-port=" + p}
	}
	return nil
}

// phoneHost lets tests stay on this computer, so that Windows does not ask
// about the firewall.
func phoneHost() string { return os.Getenv("BARQ_PHONE_HOST") }

// registryRoot is a throw-away key that stands for the user's Software key.
func registryRoot() string { return os.Getenv("BARQ_REGISTRY") }

// updateDelay is how long after the start the first look for updates comes.
var updateDelay = func() time.Duration {
	if os.Getenv("BARQ_UPDATES") != "" {
		return 2 * time.Second
	}
	return 20 * time.Second
}()

// updateSource lets tests hand out versions on this computer, with a key of
// their own: "http://127.0.0.1:1234/files|key".
func updateSource() (base, key string, local bool) {
	base, key, _ = strings.Cut(os.Getenv("BARQ_UPDATES"), "|")
	return base, key, true
}

// localTorrents does the same for torrents.
func localTorrents() bool { return os.Getenv("BARQ_LOCAL_TORRENTS") != "" }
