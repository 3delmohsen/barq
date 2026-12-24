package main

import (
	_ "embed"
	"encoding/json"
	"regexp"
)

//go:embed build/publish.json
var publishFile []byte

// published says where Barq is handed out. All of it is empty until its owner
// has made a page for updates or put the extension into a store; what is empty
// is switched off. scripts/publish-setup.ps1 fills it in.
var published = readPublished(publishFile)

type publishing struct {
	Updates string `json:"updates"` // folder on the web that holds update.json and the package
	Key     string `json:"key"`     // what update.json is signed with
	Chrome  string `json:"chrome"`  // the extension's id in the store of Chrome
	Edge    string `json:"edge"`    // and in that of Edge
}

func readPublished(b []byte) (p publishing) {
	if err := json.Unmarshal(b, &p); err != nil {
		panic("build/publish.json: " + err.Error()) // seen by the first start after the build
	}
	return p
}

var gitHub = regexp.MustCompile(`^(https://github\.com/[\w-]+/[\w.-]+)/releases/`)

// home is the project's page on GitHub, or empty if updates come from elsewhere.
func (p publishing) home() string {
	if m := gitHub.FindStringSubmatch(p.Updates); m != nil {
		return m[1]
	}
	return ""
}

var storeID = regexp.MustCompile(`^[a-p]{32}$`)

// origins are the extensions that may talk to Barq in Chrome and Edge.
func (p publishing) origins() []string {
	list := []string{"chrome-extension://" + extensionID + "/"}
	for _, id := range []string{p.Chrome, p.Edge} {
		if storeID.MatchString(id) {
			list = append(list, "chrome-extension://"+id+"/")
		}
	}
	return list
}
