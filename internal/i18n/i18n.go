// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package i18n translates user-facing messages. Messages are identified by a stable code; the
// API returns the code for scripts and the translated text for people (research R14).
package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Default is the language used when nothing else matches.
const Default = "en"

// Catalog holds the messages of every supported language.
type Catalog struct {
	messages map[string]map[string]string // language → code → template
}

// Load reads every <language>.json file at the root of fsys. All catalogs must have exactly the
// same codes, so no language silently falls behind, and the Default language must exist.
func Load(fsys fs.FS) (*Catalog, error) {
	files, err := fs.Glob(fsys, "*.json")
	if err != nil {
		return nil, fmt.Errorf("i18n: %w", err)
	}
	c := &Catalog{messages: map[string]map[string]string{}}
	for _, name := range files {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("i18n: %w", err)
		}
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("i18n: %s: %w", name, err)
		}
		c.messages[strings.TrimSuffix(name, ".json")] = m
	}
	base, ok := c.messages[Default]
	if !ok {
		return nil, fmt.Errorf("i18n: missing the %s catalog", Default)
	}
	for lang, m := range c.messages {
		if missing := diff(base, m); len(missing) > 0 {
			return nil, fmt.Errorf("i18n: %s lacks %s", lang, strings.Join(missing, ", "))
		}
		if extra := diff(m, base); len(extra) > 0 {
			return nil, fmt.Errorf("i18n: %s has codes not in %s: %s", lang, Default, strings.Join(extra, ", "))
		}
	}
	return c, nil
}

// diff returns the keys of a that b lacks, sorted.
func diff(a, b map[string]string) []string {
	var out []string
	for k := range a {
		if _, ok := b[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// Languages returns the supported languages, sorted.
func (c *Catalog) Languages() []string {
	return slices.Sorted(maps.Keys(c.messages))
}

// Codes returns every message code, sorted.
func (c *Catalog) Codes() []string {
	return slices.Sorted(maps.Keys(c.messages[Default]))
}

// Has reports whether code exists in the catalogs.
func (c *Catalog) Has(code string) bool {
	_, ok := c.messages[Default][code]
	return ok
}

// Message returns the text for code in lang, with each {name} replaced by params[name].
// An unknown language falls back to Default; an unknown code returns the code itself, so a
// missing translation is visible instead of empty.
func (c *Catalog) Message(lang, code string, params map[string]any) string {
	m, ok := c.messages[lang]
	if !ok {
		m = c.messages[Default]
	}
	tmpl, ok := m[code]
	if !ok {
		return code
	}
	if len(params) == 0 {
		return tmpl
	}
	pairs := make([]string, 0, 2*len(params))
	for k, v := range params {
		pairs = append(pairs, "{"+k+"}", fmt.Sprint(v))
	}
	return strings.NewReplacer(pairs...).Replace(tmpl)
}

// Negotiate picks the language for a request: the user's own setting when it is supported,
// otherwise the best supported match in the Accept-Language header, otherwise Default.
// A bare or regional tag matches a supported language with the same primary subtag, so "pt" and
// "pt-PT" get "pt-BR" while it is the only Portuguese catalog.
func (c *Catalog) Negotiate(userLang, acceptLanguage string) string {
	if _, ok := c.messages[userLang]; ok {
		return userLang
	}
	best, bestQ := Default, 0.0
	for _, part := range strings.Split(acceptLanguage, ",") {
		tag, q := parseRange(part)
		if tag == "" || q <= bestQ {
			continue
		}
		if lang := c.match(tag); lang != "" {
			best, bestQ = lang, q
		}
	}
	return best
}

// parseRange splits one Accept-Language entry into its tag and weight. A malformed weight
// discards the entry.
func parseRange(part string) (string, float64) {
	tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
	q := 1.0
	if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return "", 0
		}
		q = f
	}
	return strings.TrimSpace(tag), q
}

// match returns the supported language for a tag: exact (case-insensitive), then by primary
// subtag. Candidates are checked in sorted order so the result is stable.
func (c *Catalog) match(tag string) string {
	primary, _, _ := strings.Cut(tag, "-")
	var byPrimary string
	for _, lang := range c.Languages() {
		if strings.EqualFold(lang, tag) {
			return lang
		}
		p, _, _ := strings.Cut(lang, "-")
		if byPrimary == "" && strings.EqualFold(p, primary) {
			byPrimary = lang
		}
	}
	return byPrimary
}

// Coded writes a message Epiak itself words, to be stored or sent as plain text and translated
// where it is read: "@code|param|…". The code names a "notify_reason_<code>" message; a "|" in a
// parameter would split it, so it becomes "/". Check reasons use the same form (see probe).
func Coded(code string, params ...string) string {
	parts := make([]string, 0, 1+len(params))
	parts = append(parts, "@"+code)
	for _, p := range params {
		parts = append(parts, strings.ReplaceAll(p, "|", "/"))
	}
	return strings.Join(parts, "|")
}
