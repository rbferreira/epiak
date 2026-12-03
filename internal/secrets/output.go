// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"regexp"
	"strings"
)

// Removed is what stands in for a secret taken out of a host's output.
const Removed = "[removed]"

var outputRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// A private key block, whole or cut off before its end.
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`), "[private key removed]"},
	// A URL's user and password.
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), "${1}" + Removed + "@"},
	// A bearer or basic credential in a header.
	{regexp.MustCompile(`(?i)\b(bearer|basic|token)(\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}${2}" + Removed},
	// A password hash of a shadow file.
	{regexp.MustCompile(`\$(1|2[aby]?|5|6|y|gy|7)\$[^\s:]{8,}`), "[hash removed]"},
	// Well-known token shapes.
	{regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`), Removed},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`), Removed},
	{regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`), Removed},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`), Removed},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`), Removed},
	// NAME=value, name: value and "name": "value" whose name says it is a secret.
	{regexp.MustCompile(`(?i)(["']?[A-Za-z0-9_.-]*(pass(word|wd|phrase)?|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?|auth[_-]?key|client[_-]?secret)["']?\s*[:=]\s*)("[^"\n]*"|'[^'\n]*'|[^\s,;}\n]+)`),
		"${1}" + Removed},
}

// RedactOutput replaces what looks like a secret in a host's output (spec 104, User Story 2,
// scenario 6) and says how many replacements it made. It is a net, not a guarantee: the
// classification keeps the AI away from the files that hold secrets, and this catches what other
// files and logs let through.
func RedactOutput(s string) (string, int) {
	n := 0
	for _, r := range outputRules {
		s = r.re.ReplaceAllStringFunc(s, func(m string) string {
			out := r.re.ReplaceAllString(m, r.with)
			if out != m && !strings.HasSuffix(strings.TrimSpace(m), Removed) {
				n++
			}
			return out
		})
	}
	return s, n
}
