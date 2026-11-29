// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package i18n

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/rbferreira/epiak/locales"
)

func catalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load(fstest.MapFS{
		"en.json":    {Data: []byte(`{"greet": "Hello, {name}. You have {n} alerts.", "bye": "Bye"}`)},
		"pt-BR.json": {Data: []byte(`{"greet": "Olá, {name}. Você tem {n} alertas.", "bye": "Tchau"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestShippedCatalogs guards the real files: they load, so every language has the same codes.
func TestShippedCatalogs(t *testing.T) {
	c, err := Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"en", "pt-BR"} {
		if !slices.Contains(c.Languages(), want) {
			t.Errorf("languages %v lack %s", c.Languages(), want)
		}
	}
}

func TestLoadRejectsMismatchedCatalogs(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"missing code": {"en.json": {Data: []byte(`{"a": "A", "b": "B"}`)}, "pt-BR.json": {Data: []byte(`{"a": "A"}`)}},
		"extra code":   {"en.json": {Data: []byte(`{"a": "A"}`)}, "pt-BR.json": {Data: []byte(`{"a": "A", "z": "Z"}`)}},
		"no default":   {"pt-BR.json": {Data: []byte(`{"a": "A"}`)}},
		"bad json":     {"en.json": {Data: []byte(`{"a": `)}},
	} {
		if _, err := Load(fsys); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestMessage(t *testing.T) {
	c := catalog(t)
	params := map[string]any{"name": "Ana", "n": 3}
	for _, tc := range []struct{ lang, code, want string }{
		{"en", "greet", "Hello, Ana. You have 3 alerts."},
		{"pt-BR", "greet", "Olá, Ana. Você tem 3 alertas."},
		{"fr", "greet", "Hello, Ana. You have 3 alerts."},
		{"pt-BR", "unknown_code", "unknown_code"},
	} {
		if got := c.Message(tc.lang, tc.code, params); got != tc.want {
			t.Errorf("Message(%s, %s) = %q, want %q", tc.lang, tc.code, got, tc.want)
		}
	}
	if got := c.Message("pt-BR", "bye", nil); got != "Tchau" {
		t.Errorf("no params: %q", got)
	}
}

func TestNegotiate(t *testing.T) {
	c := catalog(t)
	for _, tc := range []struct{ user, accept, want string }{
		{"pt-BR", "en", "pt-BR"},
		{"", "pt-BR,pt;q=0.9,en;q=0.8", "pt-BR"},
		{"", "pt-PT", "pt-BR"},
		{"", "pt", "pt-BR"},
		{"", "en-US,en;q=0.9", "en"},
		{"", "fr-FR,fr;q=0.9", "en"},
		{"", "fr;q=1, pt;q=0.5", "pt-BR"},
		{"", "en;q=0.4, pt-br;q=0.6", "pt-BR"},
		{"", "", "en"},
		{"", "pt;q=abc", "en"},
		{"de", "", "en"},
	} {
		if got := c.Negotiate(tc.user, tc.accept); got != tc.want {
			t.Errorf("Negotiate(%q, %q) = %q, want %q", tc.user, tc.accept, got, tc.want)
		}
	}
}

func TestHas(t *testing.T) {
	c := catalog(t)
	if !c.Has("greet") || c.Has("nope") {
		t.Error("Has is wrong")
	}
}

func TestCoded(t *testing.T) {
	for _, tc := range []struct {
		code   string
		params []string
		want   string
	}{
		{"ping_no_reply", nil, "@ping_no_reply"},
		{"update_no_binary", []string{"arm64"}, "@update_no_binary|arm64"},
		{"channel", []string{"ops", "@webhook_http|500"}, "@channel|ops|@webhook_http/500"}, // a "|" would split the parameters
	} {
		if got := Coded(tc.code, tc.params...); got != tc.want {
			t.Errorf("Coded(%q, %q) = %q, want %q", tc.code, tc.params, got, tc.want)
		}
	}
}
