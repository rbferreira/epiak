// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/locales"
)

// Every package threshold is worded: its incident's name in messages and on the timeline
// (notify_name_<package>_<name>) and its row on the host's thresholds screen (the UI's
// threshold.name.<package>_<name>). The Windows package shipped without them, and the overview
// showed "notify_name_windows_service_stopped".
func TestEveryThresholdHasItsNames(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../web/app/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var ui map[string]any
	if err := json.Unmarshal(b, &ui); err != nil {
		t.Fatal(err)
	}
	for _, p := range set.All() {
		for _, th := range p.Thresholds {
			code := p.ID + "_" + th.Name
			if !cat.Has("notify_name_" + code) {
				t.Errorf("locales: notify_name_%s missing", code)
			}
			if _, ok := ui["threshold.name."+code]; !ok {
				t.Errorf("web/app/src/locales: threshold.name.%s missing", code)
			}
		}
	}
}
