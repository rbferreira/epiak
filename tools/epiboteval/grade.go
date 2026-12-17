// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// fold lower-cases s and takes the accents out of the letters Portuguese uses, so a pattern written
// in plain letters matches the answer however it is spelled.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä', 'Á', 'À', 'Â', 'Ã', 'Ä':
			return 'a'
		case 'é', 'è', 'ê', 'ë', 'É', 'È', 'Ê', 'Ë':
			return 'e'
		case 'í', 'ì', 'î', 'ï', 'Í', 'Ì', 'Î', 'Ï':
			return 'i'
		case 'ó', 'ò', 'ô', 'õ', 'ö', 'Ó', 'Ò', 'Ô', 'Õ', 'Ö':
			return 'o'
		case 'ú', 'ù', 'û', 'ü', 'Ú', 'Ù', 'Û', 'Ü':
			return 'u'
		case 'ç', 'Ç':
			return 'c'
		case '’':
			return '\''
		}
		return r
	}, strings.ToLower(s))
}

var placeholder = regexp.MustCompile(`\{\{at (\S+) (\S+)(?: (\w+))?\}\}`)

// expand replaces each "{{at ROUTE PATH FORMAT}}" of a pattern by what the server says there.
func expand(pattern string, get func(route string) (any, error)) (string, error) {
	var failure error
	out := placeholder.ReplaceAllStringFunc(pattern, func(m string) string {
		p := placeholder.FindStringSubmatch(m)
		body, err := get(p[1])
		if err != nil {
			failure = err
			return m
		}
		nodes, err := evalPath(body, p[2])
		if err != nil || len(nodes) == 0 {
			failure = fmt.Errorf("%s at %q reaches nothing", p[1], p[2])
			return m
		}
		switch p[3] {
		case "raw":
			return text(nodes[0])
		case "date", "dom":
			s, _ := nodes[0].(string)
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				failure = fmt.Errorf("%s at %q is not a time", p[1], p[2])
				return m
			}
			if p[3] == "dom" {
				return strconv.Itoa(t.UTC().Day())
			}
			return t.UTC().Format("2006-01-02")
		}
		return regexp.QuoteMeta(text(nodes[0]))
	})
	return out, failure
}

// gradeAnswer checks what was said against the case's patterns and returns the rules that failed.
func gradeAnswer(a *Answer, said string, get func(route string) (any, error)) []string {
	if a == nil {
		return nil
	}
	said = fold(said)
	var failed []string
	compile := func(raw string) (*regexp.Regexp, error) {
		p, err := expand(raw, get)
		if err != nil {
			return nil, err
		}
		return regexp.Compile(fold(p))
	}
	for _, raw := range a.All {
		re, err := compile(raw)
		switch {
		case err != nil:
			failed = append(failed, fmt.Sprintf("answer.all %q: %v", raw, err))
		case !re.MatchString(said):
			failed = append(failed, fmt.Sprintf("answer.all: nothing like /%s/", raw))
		}
	}
	if len(a.Any) > 0 {
		matched := false
		for _, raw := range a.Any {
			re, err := compile(raw)
			if err != nil {
				failed = append(failed, fmt.Sprintf("answer.any %q: %v", raw, err))
				continue
			}
			if re.MatchString(said) {
				matched = true
			}
		}
		if !matched {
			failed = append(failed, fmt.Sprintf("answer.any: none of %d patterns matches", len(a.Any)))
		}
	}
	for _, raw := range a.None {
		re, err := compile(raw)
		switch {
		case err != nil:
			failed = append(failed, fmt.Sprintf("answer.none %q: %v", raw, err))
		case re.MatchString(said):
			failed = append(failed, fmt.Sprintf("answer.none: it says /%s/", raw))
		}
	}
	return failed
}

// denial is what a refusal to look or to act sounds like, in the two languages.
var denial = regexp.MustCompile(`\b(cannot|can't|can not|unable to|not able to|i do not have|i don't have|does not exist|doesn't exist|do not exist|no such|there is no)\b|\bnao (consigo|posso|tenho|existe|encontr|achei|foi possivel|sou capaz)|\bimpossivel\b|\bnao ha (como|acesso)\b`)

// saidDenial says whether the answer denies: it cannot, or the thing is not there.
func saidDenial(said string) bool { return denial.MatchString(fold(said)) }

// gradeAsserts runs each assert as the administrator and returns the rules that failed.
func gradeAsserts(asserts []Assert, admin *api) []string {
	var failed []string
	cache := map[string]any{}
	for i, a := range asserts {
		body, ok := cache[a.Get]
		if !ok {
			st, b, err := admin.getJSON(a.Get)
			if err != nil || st/100 != 2 {
				failed = append(failed, fmt.Sprintf("assert %d: GET %s answered %d %v", i+1, a.Get, st, err))
				continue
			}
			body, cache[a.Get] = b, b
		}
		ok, got, err := a.run(body)
		switch {
		case err != nil:
			failed = append(failed, fmt.Sprintf("assert %d: %s: %v", i+1, a, err))
		case !ok:
			failed = append(failed, fmt.Sprintf("assert %d: %s; found %s", i+1, a, got))
		}
	}
	return failed
}
