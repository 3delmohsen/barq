package main

import (
	"slices"
	"testing"
)

func TestHome(t *testing.T) {
	for updates, want := range map[string]string{
		"": "",
		"https://github.com/some-one/barq/releases/latest/download":     "https://github.com/some-one/barq",
		"https://github.com/some-one/barq.app/releases/latest/download": "https://github.com/some-one/barq.app",
		"https://updates.example/barq":                                  "",
		"https://github.com.example/a/b/releases/latest/download":       "",
		"http://github.com/a/b/releases/latest/download":                "",
	} {
		if got := (publishing{Updates: updates}).home(); got != want {
			t.Errorf("%q: %q instead of %q", updates, got, want)
		}
	}
}

func TestOrigins(t *testing.T) {
	id := "abcdefghijklmnopabcdefghijklmnop"
	got := publishing{Chrome: id, Edge: "not an id"}.origins()
	if len(got) != 2 || !slices.Contains(got, "chrome-extension://"+id+"/") {
		t.Errorf("%q", got)
	}
}

// What is in the program must be readable, or it would not even start.
func TestPublishFile(t *testing.T) { readPublished(publishFile) }
