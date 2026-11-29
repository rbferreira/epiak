// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/locales"
)

// TestErrorCodesHaveMessages: every error code the API answers with has a message in the
// catalogs, so a person never reads a bare code (Principle IX). It reads this package's sources,
// so a new code without a message fails here, not in front of a user.
func TestErrorCodesHaveMessages(t *testing.T) {
	catalog, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, c := range catalog.Codes() {
		have[c] = true
	}
	re := regexp.MustCompile(`(?:Errorf\(http\.[A-Za-z]+, |fieldError\("[a-z_]+", )"([a-z_]+)"`)
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			if !have[m[1]] {
				t.Errorf("%s: code %q has no message in the catalogs", e.Name(), m[1])
			}
		}
	}
}
