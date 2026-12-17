// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestScreensAreTheInterfaces: every screen has an address the interface serves and the words the
// person reads there, and every section of Settings is on the map.
func TestScreensAreTheInterfaces(t *testing.T) {
	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile("../../web/app/src/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var en, pt map[string]string
	if json.Unmarshal(read("locales/en.json"), &en) != nil || json.Unmarshal(read("locales/pt-BR.json"), &pt) != nil {
		t.Fatal("the interface's catalogues are not readable")
	}
	app := string(read("App.tsx"))
	screens := Screens()
	if len(screens) < 30 {
		t.Fatalf("%d screens", len(screens))
	}
	for _, s := range screens {
		path, _, _ := strings.Cut(s.Path, "?")
		last := path[strings.LastIndex(path, "/")+1:]
		if !strings.Contains(app, `path="`+path+`"`) && !strings.Contains(app, `path="`+last+`"`) {
			t.Errorf("%s is not an address of the interface", s.Path)
		}
		if s.EN != en[s.NameKey] || s.PT != pt[s.NameKey] {
			t.Errorf("%s is called %q and %q, not %q and %q", s.Path, en[s.NameKey], pt[s.NameKey], s.EN, s.PT)
		}
		if s.AboutKey != "" && (s.AboutEN != en[s.AboutKey] || s.AboutPT != pt[s.AboutKey]) {
			t.Errorf("%s: the interface's sentence %s changed", s.Path, s.AboutKey)
		}
		if s.AboutEN == "" || s.AboutPT == "" {
			t.Errorf("%s does not say what it holds", s.Path)
		}
	}
	for _, m := range regexp.MustCompile(`\{ to: "([^"]+)"`).FindAllStringSubmatch(string(read("routes/settings/sections.ts")), -1) {
		if !slices.ContainsFunc(screens, func(s Screen) bool { return s.Path == m[1] }) {
			t.Errorf("%s is a section of Settings and is not on the map", m[1])
		}
	}
}
