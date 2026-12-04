// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package guide reads Epiak's own user guide (spec 112): it cuts the Markdown pages into sections
// and finds the ones that answer a question. It is pure and fast: the guide is read once, and a
// search touches memory only, so an agent can call it inside a step.
package guide

import (
	"errors"
	"io/fs"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/rbferreira/epiak/docs"
)

// The languages of the guide.
const (
	English    = "en"
	Portuguese = "pt-BR"
)

// Sizes of what is handed out.
const (
	SnippetMax = 1500  // the text of a search result, in characters, about
	ReadMax    = 12000 // the text of a whole section, in characters
	MaxResults = 5
)

// ErrQuery is a query with nothing to look for: empty, one letter, or only words that say nothing.
var ErrQuery = errors.New("guide: nothing to look for")

// Section is a heading and what is under it.
type Section struct {
	ID      string   // <lang>/<page>#<slug of the heading>
	Lang    string   // en or pt-BR
	Page    string   // epibot.md
	Heading string   // the heading's words, without Markdown
	Path    []string // the headings above it, outermost first
	Level   int      // 1 to 3

	own  string // the text up to the next heading of any level
	full string // the text up to the next heading of the same or a higher level

	words    map[string]int // folded words of the body
	headWord map[string]bool
	pathWord map[string]bool
	order    int
}

// Hit is a search result.
type Hit struct {
	ID      string   `json:"id"`
	Lang    string   `json:"lang"`
	Page    string   `json:"page"`
	Heading string   `json:"heading"`
	Path    []string `json:"path"`
	Text    string   `json:"text" i18n:"external"` // the guide's own words, in the language Lang names, as written
	Cut     bool     `json:"cut,omitempty"`        // a whole section that was longer than ReadMax
}

// Result is what a search found: the best sections, and how many matched in all.
type Result struct {
	Sections []Hit `json:"sections"`
	Total    int   `json:"total"`
}

// Index is the guide, in sections.
type Index struct {
	sections []*Section
	byID     map[string]*Section
	pages    map[string]bool // "<lang>/<page>"
}

var (
	defOnce sync.Once
	def     *Index
)

// Default is the guide of this binary, read at first use and kept.
func Default() *Index {
	defOnce.Do(func() {
		sub, err := fs.Sub(docs.Guide, "guide")
		if err == nil {
			def, err = New(sub)
		}
		if err != nil || def == nil {
			def = &Index{byID: map[string]*Section{}, pages: map[string]bool{}}
		}
	})
	return def
}

// New reads the pages of fsys: *.md at its root are English, pt-BR/*.md Portuguese.
func New(fsys fs.FS) (*Index, error) {
	ix := &Index{byID: map[string]*Section{}, pages: map[string]bool{}}
	for _, src := range []struct{ dir, lang string }{{".", English}, {"pt-BR", Portuguese}} {
		entries, err := fs.ReadDir(fsys, src.dir)
		if err != nil {
			if src.dir != "." && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			raw, err := fs.ReadFile(fsys, path.Join(src.dir, e.Name()))
			if err != nil {
				return nil, err
			}
			ix.pages[src.lang+"/"+e.Name()] = true
			for _, s := range Sections(src.lang, e.Name(), string(raw)) {
				s.order = len(ix.sections)
				ix.sections = append(ix.sections, s)
				ix.byID[s.ID] = s
			}
		}
	}
	return ix, nil
}

var (
	headingRe = regexp.MustCompile(`^(#{1,3})[ \t]+(.+?)[ \t#]*$`)
	imageRe   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkRe    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	tagRe     = regexp.MustCompile(`<[^>\n]*>`)
)

// Sections cuts one page into sections. A heading of level 1 to 3 starts one; it runs until the
// next heading of the same or a higher level (full), and, for searching and for a short
// result, until the next heading of any level (own). Lines inside a code fence are not headings.
func Sections(lang, page, markdown string) []*Section {
	type open struct {
		s     *Section
		start int
	}
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	var out []*Section
	var opens []*open
	var stack []*Section
	slugs := map[string]int{}
	fence := false
	closeFrom := func(i, level int) {
		// Close the sections that end at line i: every open one of this level or deeper.
		for len(opens) > 0 && opens[len(opens)-1].s.Level >= level {
			o := opens[len(opens)-1]
			o.s.full = strings.TrimSpace(strings.Join(lines[o.start:i], "\n"))
			opens = opens[:len(opens)-1]
		}
	}
	var cur *open
	closeOwn := func(i int) {
		if cur != nil {
			cur.s.own = strings.TrimSpace(strings.Join(lines[cur.start:i], "\n"))
			cur = nil
		}
	}
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") || strings.HasPrefix(strings.TrimSpace(l), "~~~") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		m := headingRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		level := len(m[1])
		closeOwn(i)
		closeFrom(i, level)
		for len(stack) > 0 && stack[len(stack)-1].Level >= level {
			stack = stack[:len(stack)-1]
		}
		heading := plain(m[2])
		slug := slugify(heading)
		slugs[slug]++
		if n := slugs[slug]; n > 1 {
			slug += "-" + itoa(n)
		}
		s := &Section{ID: lang + "/" + page + "#" + slug, Lang: lang, Page: page, Heading: heading, Level: level}
		for _, p := range stack {
			s.Path = append(s.Path, p.Heading)
		}
		stack = append(stack, s)
		o := &open{s: s, start: i + 1}
		opens = append(opens, o)
		cur = o
		out = append(out, s)
	}
	closeOwn(len(lines))
	closeFrom(len(lines), 1)
	for _, s := range out {
		s.index()
	}
	return out
}

func itoa(n int) string {
	b := []byte{}
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (s *Section) index() {
	s.words = map[string]int{}
	for _, w := range tokens(stripMarkdown(s.own)) {
		s.words[w]++
	}
	s.headWord = map[string]bool{}
	for _, w := range tokens(s.Heading) {
		s.headWord[w] = true
	}
	s.pathWord = map[string]bool{}
	for _, p := range s.Path {
		for _, w := range tokens(p) {
			s.pathWord[w] = true
		}
	}
}

// plain reduces a heading to its words: links to their text, code and emphasis marks gone.
func plain(s string) string {
	s = stripMarkdown(s)
	s = strings.NewReplacer("`", "", "**", "", "__", "", "*", "").Replace(s)
	return strings.TrimSpace(s)
}

// stripMarkdown drops what is around words and says nothing about them: the targets of links and
// images, and HTML tags.
func stripMarkdown(s string) string {
	s = imageRe.ReplaceAllString(s, "$1")
	s = linkRe.ReplaceAllString(s, "$1")
	return tagRe.ReplaceAllString(s, " ")
}

// fold lowercases and drops accents, so "configuracoes" finds "Configurações".
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func tokens(s string) []string {
	return strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range fold(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// stopwords say nothing about what a question is about, in English and in Portuguese.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the and for with from that this these those are was were has have had not but
		can could would should does did any all you your our how what which who why when where will
		is it its in on of to a an or be by at as if do me my we us i there their then than into about
		o os as um uma uns umas de do da dos das em no na nos nas ao aos por para com sem sob sobre
		e ou mas que se eu te me meu minha seu sua dou da como qual quais quem onde quando porque
		ser esta estao foi sao tem ter pode posso fazer faco faz isso isto este essa esse aquele ao`) {
		stopwords[fold(w)] = true
	}
}

// Query cleans a question to the words worth looking for.
func Query(q string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, w := range tokens(q) {
		if utf8.RuneCountInString(w) < 2 || stopwords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	if len(out) == 0 {
		return nil, ErrQuery
	}
	return out, nil
}

// Lang says which language of the guide a language setting asks for: Brazilian Portuguese for
// pt, pt-BR and the like, English otherwise.
func Lang(s string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "pt") {
		return Portuguese
	}
	return English
}

// matches reports how well a section's word matches a query word: 2 for the same word, 1 for a word
// that starts with it or that it starts with (plural, typing), 0 for none.
func match(word, q string) int {
	switch {
	case word == q:
		return 2
	case strings.HasPrefix(word, q):
		return 1
	case utf8.RuneCountInString(word) >= 4 && strings.HasPrefix(q, word):
		return 1
	}
	return 0
}

func (s *Section) best(q string) (head, path, body int, count int) {
	for w := range s.headWord {
		head = max(head, match(w, q))
	}
	for w := range s.pathWord {
		path = max(path, match(w, q))
	}
	for w, n := range s.words {
		if m := match(w, q); m > 0 {
			body = max(body, m)
			count += n
		}
	}
	return
}

// Search finds the sections that answer q, best first, at most limit (1 to MaxResults; 0 means
// MaxResults). lang is the person's language: its sections come first, and a page that exists only
// in English is given in English.
func (ix *Index) Search(q, lang string, limit int) (Result, error) {
	qs, err := Query(q)
	if err != nil {
		return Result{}, err
	}
	lang = Lang(lang)
	if limit <= 0 || limit > MaxResults {
		limit = MaxResults
	}
	var cand []*Section
	for _, s := range ix.sections {
		if s.Lang == lang || (s.Lang == English && !ix.pages[lang+"/"+s.Page]) {
			cand = append(cand, s)
		}
	}
	// A word found in few sections says more than one found in many.
	df := make([]int, len(qs))
	for _, s := range cand {
		for i, w := range qs {
			if h, p, b, _ := s.best(w); h+p+b > 0 {
				df[i]++
			}
		}
	}
	type scored struct {
		s     *Section
		score float64
	}
	var got []scored
	for _, s := range cand {
		var score float64
		matched := 0
		for i, w := range qs {
			h, p, b, n := s.best(w)
			if h+p+b == 0 {
				continue
			}
			matched++
			idf := 1 + math.Log(float64(len(cand)+1)/float64(df[i]+1))
			v := float64(b) + 0.3*math.Min(float64(n), 3)
			v += 5 * float64(h) // a heading's words weigh more than the body's
			v += 1.5 * float64(p)
			score += v * idf
		}
		if matched == 0 {
			continue
		}
		score *= 1 + float64(matched)/float64(len(qs))
		got = append(got, scored{s, score})
	}
	sort.SliceStable(got, func(i, j int) bool {
		a, b := got[i], got[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if (a.s.Lang == lang) != (b.s.Lang == lang) {
			return a.s.Lang == lang
		}
		return a.s.order < b.s.order
	})
	res := Result{Total: len(got), Sections: []Hit{}}
	for _, g := range got[:min(limit, len(got))] {
		text := g.s.own
		if text == "" {
			text = g.s.full
		}
		res.Sections = append(res.Sections, Hit{ID: g.s.ID, Lang: g.s.Lang, Page: g.s.Page, Heading: g.s.Heading,
			Path: append([]string{}, g.s.Path...), Text: cut(text, SnippetMax)})
	}
	return res, nil
}

// Read is one section, whole: its heading's text and everything under it, cut at ReadMax with a
// note that it was cut (Cut). ok is false for an id the guide does not have.
func (ix *Index) Read(id string) (Hit, bool) {
	s, ok := ix.byID[id]
	if !ok {
		return Hit{}, false
	}
	text, wasCut := s.full, false
	if utf8.RuneCountInString(text) > ReadMax {
		text, wasCut = cutRunes(text, ReadMax), true
		text += "\n\n[Cut here: the section goes on in " + s.Page + ".]"
	}
	return Hit{ID: s.ID, Lang: s.Lang, Page: s.Page, Heading: s.Heading, Path: append([]string{}, s.Path...), Text: text, Cut: wasCut}, true
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k]
		}
		i++
	}
	return s
}

// cut keeps about n characters of s, ending at a line when it can, with an ellipsis when it cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	c := cutRunes(s, n)
	if i := strings.LastIndex(c, "\n"); i > len(c)/2 {
		c = c[:i]
	}
	return strings.TrimRight(c, " \n") + " …"
}
