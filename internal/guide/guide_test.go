// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package guide

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"
)

const accessEN = "# Epibot\n\nAn agent to ask.\n\n## Looking into a host\n\nGive it access in Settings > AI > Access to hosts.\n\n### The key\n\nA **key** the host trusts.\n\n```\n# not a heading\n```\n\n## Turning it on\n\nSee [Plugins](plugins.md) first.\n\n## Repeated\n\none\n\n## Repeated\n\ntwo\n"

const accessPT = "# Epibot\n\nUm agente para perguntar.\n\n## Acesso a hosts\n\nDê acesso em Ajustes > IA > Acesso a hosts, com a chave do usuário.\n\n## Configurações\n\nAs configurações do plugin.\n"

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"epibot.md":          {Data: []byte(accessEN)},
		"checks.md":          {Data: []byte("# Checks\n\n## HTTP checks\n\nA check asks a URL for a page.\n")},
		"pt-BR/epibot.md":    {Data: []byte(accessPT)},
		"README.txt":         {Data: []byte("# not markdown")},
		"pt-BR/notes.txt":    {Data: []byte("# not markdown")},
		"pt-BR/.keep.hidden": {Data: []byte("")},
	}
}

func index(t *testing.T) *Index {
	t.Helper()
	ix, err := New(testFS())
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestSectionsOfAPage(t *testing.T) {
	got := Sections("en", "epibot.md", accessEN)
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	want := []string{"en/epibot.md#epibot", "en/epibot.md#looking-into-a-host", "en/epibot.md#the-key",
		"en/epibot.md#turning-it-on", "en/epibot.md#repeated", "en/epibot.md#repeated-2"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	key := got[2]
	if key.Level != 3 || strings.Join(key.Path, ">") != "Epibot>Looking into a host" {
		t.Errorf("nesting: level %d, path %v", key.Level, key.Path)
	}
	if strings.Contains(strings.Join(ids, ","), "not-a-heading") {
		t.Error("a line in a code fence became a heading")
	}
	host := got[1]
	if !strings.Contains(host.full, "The key") && !strings.Contains(host.full, "### The key") {
		t.Errorf("a section lacks its subsection: %q", host.full)
	}
	if strings.Contains(host.own, "### The key") {
		t.Errorf("own text runs into the subsection: %q", host.own)
	}
	if strings.Contains(got[3].full, "one") {
		t.Errorf("a section runs past the next heading of its level: %q", got[3].full)
	}
	if got[0].Heading != "Epibot" || got[5].Page != "epibot.md" {
		t.Errorf("heading %q, page %q", got[0].Heading, got[5].Page)
	}
}

func TestIndexReadsBothLanguagesOnly(t *testing.T) {
	ix := index(t)
	if _, ok := ix.Read("pt-BR/epibot.md#acesso-a-hosts"); !ok {
		t.Error("a Portuguese section is missing")
	}
	if _, ok := ix.Read("en/README.txt#not-markdown"); ok {
		t.Error("a file that is not Markdown was read")
	}
}

func TestSearchFoldsAccentsAndCase(t *testing.T) {
	ix := index(t)
	for _, q := range []string{"configuracoes", "CONFIGURAÇÕES", "Configurações"} {
		r, err := ix.Search(q, "pt-BR", 5)
		if err != nil || len(r.Sections) == 0 || r.Sections[0].Heading != "Configurações" {
			t.Errorf("%q: %+v %v", q, r, err)
		}
	}
}

func TestSearchIgnoresMarkdownAroundWords(t *testing.T) {
	ix := index(t)
	// The target of a link is not text: "plugins.md" must not make "md" a match, but the link's
	// words do count.
	r, _ := ix.Search("plugins", "en", 5)
	if len(r.Sections) == 0 || r.Sections[0].Heading != "Turning it on" {
		t.Errorf("link text: %+v", r)
	}
	r, _ = ix.Search("md", "en", 5)
	if r.Total != 0 {
		t.Errorf("a link target matched: %+v", r)
	}
	r, _ = ix.Search("key", "en", 5)
	if len(r.Sections) == 0 || r.Sections[0].Heading != "The key" {
		t.Errorf("emphasis: %+v", r)
	}
}

func TestHeadingWeighsMoreThanBody(t *testing.T) {
	fs := fstest.MapFS{
		"a.md": {Data: []byte("# A\n\n## Something else\n\nthe backup is mentioned here, and backup again\n\n## Backup\n\nshort\n")},
	}
	ix, _ := New(fs)
	r, _ := ix.Search("backup", "en", 5)
	if len(r.Sections) < 2 || r.Sections[0].Heading != "Backup" {
		t.Errorf("order: %+v", r.Sections)
	}
}

func TestLanguageOrderAndEnglishFallback(t *testing.T) {
	ix := index(t)
	r, _ := ix.Search("epibot", "pt-BR", 5)
	if len(r.Sections) == 0 || r.Sections[0].Lang != Portuguese {
		t.Errorf("the person's language did not come first: %+v", r.Sections)
	}
	for _, h := range r.Sections {
		if h.Lang == English && h.Page == "epibot.md" {
			t.Errorf("an English page that has a Portuguese one was offered: %+v", h)
		}
	}
	r, _ = ix.Search("checks", "pt-BR", 5)
	if len(r.Sections) == 0 || r.Sections[0].Lang != English || r.Sections[0].Page != "checks.md" {
		t.Errorf("an English-only page is given in English: %+v", r.Sections)
	}
	r, _ = ix.Search("acesso", "en", 5)
	for _, h := range r.Sections {
		if h.Lang != English {
			t.Errorf("an English reader got %s", h.Lang)
		}
	}
	// Tie between languages: the person's language first.
	tie := fstest.MapFS{"a.md": {Data: []byte("# Backup\n")}, "pt-BR/a.md": {Data: []byte("# Backup\n")},
		"b.md": {Data: []byte("# Backup\n")}}
	ix2, _ := New(tie)
	r, _ = ix2.Search("backup", "pt-BR", 5)
	if len(r.Sections) < 2 || r.Sections[0].Lang != Portuguese || r.Sections[1].Page != "b.md" {
		t.Errorf("tie: %+v", r.Sections)
	}
}

func TestSearchLimitAndTotal(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Page\n\n")
	for i := 0; i < 9; i++ {
		b.WriteString("## Backup " + string(rune('a'+i)) + "\n\ntext\n\n")
	}
	ix, _ := New(fstest.MapFS{"p.md": {Data: []byte(b.String())}})
	r, _ := ix.Search("backup", "en", 0)
	if len(r.Sections) != 5 || r.Total != 9 {
		t.Errorf("default limit: %d sections, total %d", len(r.Sections), r.Total)
	}
	r, _ = ix.Search("backup", "en", 2)
	if len(r.Sections) != 2 || r.Total != 9 {
		t.Errorf("limit 2: %d sections, total %d", len(r.Sections), r.Total)
	}
	r, _ = ix.Search("backup", "en", 50)
	if len(r.Sections) != 5 {
		t.Errorf("limit 50: %d sections", len(r.Sections))
	}
}

func TestSearchQueries(t *testing.T) {
	ix := index(t)
	for _, q := range []string{"", "   ", "a", "?", "the and of", "como eu a", "é"} {
		if _, err := ix.Search(q, "en", 5); !errors.Is(err, ErrQuery) {
			t.Errorf("%q: err %v, want ErrQuery", q, err)
		}
	}
	r, err := ix.Search("zzzzqqq", "en", 5)
	if err != nil || r.Total != 0 || r.Sections == nil || len(r.Sections) != 0 {
		t.Errorf("no match: %+v %v", r, err)
	}
	// A question, in the person's words: the stop words are left out.
	r, err = ix.Search("como eu te dou acesso a um host?", "pt-BR", 5)
	if err != nil || len(r.Sections) == 0 || r.Sections[0].Heading != "Acesso a hosts" {
		t.Errorf("a question: %+v %v", r, err)
	}
	r, _ = ix.Search("how do I give access to a host", "en", 5)
	if len(r.Sections) == 0 || r.Sections[0].Heading != "Looking into a host" {
		t.Errorf("a question in English: %+v", r.Sections)
	}
}

func TestSnippetIsCut(t *testing.T) {
	long := "# P\n\n## Big\n\n" + strings.Repeat("palavra é longa\n", 400)
	ix, _ := New(fstest.MapFS{"p.md": {Data: []byte(long)}})
	r, _ := ix.Search("big", "en", 1)
	if n := utf8.RuneCountInString(r.Sections[0].Text); n > SnippetMax+5 || !utf8.ValidString(r.Sections[0].Text) {
		t.Errorf("snippet of %d characters", n)
	}
}

func TestReadWholeCutAndUnknown(t *testing.T) {
	ix := index(t)
	h, ok := ix.Read("en/epibot.md#looking-into-a-host")
	if !ok || !strings.Contains(h.Text, "A key the host trusts") && !strings.Contains(h.Text, "The key") || h.Cut {
		t.Errorf("read: %+v %v", h, ok)
	}
	if _, ok := ix.Read("en/epibot.md#nothing"); ok {
		t.Error("an unknown id was found")
	}
	big := "# P\n\n## Big\n\n" + strings.Repeat("é", ReadMax+500)
	ix2, _ := New(fstest.MapFS{"p.md": {Data: []byte(big)}})
	h, ok = ix2.Read("en/p.md#big")
	if !ok || !h.Cut || !strings.Contains(h.Text, "Cut here") || !utf8.ValidString(h.Text) {
		t.Fatalf("cut read: ok %v cut %v", ok, h.Cut)
	}
	if n := utf8.RuneCountInString(h.Text); n > ReadMax+100 {
		t.Errorf("cut read has %d characters", n)
	}
}

func TestLang(t *testing.T) {
	for in, want := range map[string]string{"pt-BR": Portuguese, "pt": Portuguese, "PT-br": Portuguese, "en": English, "": English, "de": English} {
		if got := Lang(in); got != want {
			t.Errorf("Lang(%q) = %q, want %q", in, got, want)
		}
	}
}

// The guide of the binary: every page reads, the sections have unique ids, and a search over all of
// it is fast (FR-005).
func TestTheEmbeddedGuide(t *testing.T) {
	ix := Default()
	if len(ix.sections) < 100 {
		t.Fatalf("only %d sections in the embedded guide", len(ix.sections))
	}
	r, err := ix.Search("como eu te dou acesso a um host?", "pt-BR", 5)
	if err != nil || len(r.Sections) == 0 {
		t.Fatalf("the question of the issue: %+v %v", r, err)
	}
	if r.Sections[0].Page != "epibot.md" {
		t.Errorf("the best section is from %s (%s), want epibot.md; all: %+v", r.Sections[0].Page, r.Sections[0].Heading, r.Sections)
	}
	for _, h := range r.Sections {
		t.Logf("%s (%s)", h.ID, h.Heading)
		if _, ok := ix.Read(h.ID); !ok {
			t.Errorf("%s: a section the search gave cannot be read", h.ID)
		}
	}
	start := time.Now()
	for range 20 {
		_, _ = ix.Search("how do I give access to a host", "en", 5)
	}
	if per := time.Since(start) / 20; per > 50*time.Millisecond {
		t.Errorf("a search takes %s, want under 50ms", per)
	}
}
