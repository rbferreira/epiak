// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// screensFile maps each write of the API to the source file of the screen that sends it (spec 006,
// research R2).
const screensFile = "../../web/app/src/api/screens.json"

// callOf is how the UI's client sends each method (web/app/src/api/client.ts).
var callOf = map[string]*regexp.Regexp{
	"POST":   regexp.MustCompile(`\b(post|upload)\b|"POST"`),
	"PUT":    regexp.MustCompile(`\bput\b|"PUT"`),
	"PATCH":  regexp.MustCompile(`\bpatch\b|"PATCH"`),
	"DELETE": regexp.MustCompile(`\bdel\b|"DELETE"`),
}

// TestEveryWriteHasAScreen: nothing in Epiak needs the API or a file (Principle III, spec 006
// FR-001). Every write route has a screen listed in screens.json, every entry is a route, and the
// file named sends that method and names every literal part of the path.
func TestEveryWriteHasAScreen(t *testing.T) {
	raw, err := os.ReadFile(screensFile)
	if err != nil {
		t.Fatal(err)
	}
	var screens map[string]string
	if err := json.Unmarshal(raw, &screens); err != nil {
		t.Fatalf("%s: %v", screensFile, err)
	}
	e := newEnv(t, newPassword)
	writes := map[string]bool{}
	for _, r := range e.api.Routes() {
		method, path, _ := strings.Cut(r, " ")
		if callOf[method] != nil {
			writes[method+" "+strings.TrimPrefix(path, Prefix)] = true
		}
	}
	var missing []string
	for w := range writes {
		if screens[w] == "" {
			missing = append(missing, w)
		}
	}
	sort.Strings(missing)
	for w, file := range screens {
		if !writes[w] {
			t.Errorf("%s: listed in screens.json but not a write route", w)
			continue
		}
		// "screen.tsx + shared.tsx": the screen names the route and hands it to a component it
		// shares with another screen, which sends it.
		files := strings.Split(file, " + ")
		var src, screen []byte
		for i, f := range files {
			b, err := os.ReadFile(filepath.Join(filepath.Dir(screensFile), "..", f))
			if err != nil {
				t.Errorf("%s: %v", w, err)
			}
			if i == 0 {
				screen = b
			}
			src = append(src, b...)
		}
		method, path, _ := strings.Cut(w, " ")
		if !callOf[method].Match(src) {
			t.Errorf("%s: %s never sends a %s", w, file, method)
		}
		for _, part := range strings.Split(path, "/") {
			if part != "" && !strings.HasPrefix(part, "{") && !strings.Contains(string(src), part) {
				t.Errorf("%s: %s does not name %q", w, file, part)
			}
		}
		if len(files) > 1 && !strings.Contains(string(screen), strings.Split(strings.TrimPrefix(path, "/"), "/")[0]) {
			t.Errorf("%s: %s, the screen, does not name the route", w, files[0])
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d of %d writes have no screen: %s", len(missing), len(writes), strings.Join(missing, ", "))
	}
}
