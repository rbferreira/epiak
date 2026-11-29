// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guide's complete example is the example plugin's source, word for word, in both languages:
// what a person or an assistant reads is what is built and tested.
func TestGuideCarriesTheExampleSource(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("examples", "jsonapi", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimRight(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	for _, guide := range []string{"guide.md", filepath.Join("pt-BR", "guide.md")} {
		raw, err := os.ReadFile(filepath.Join("..", "docs", "plugins", guide))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.ReplaceAll(string(raw), "\r\n", "\n"), want) {
			t.Errorf("docs/plugins/%s does not carry examples/jsonapi/main.go as it is: regenerate the code block", guide)
		}
	}
}
