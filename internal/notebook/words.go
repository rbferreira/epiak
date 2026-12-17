// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// MaxText is the longest note, in characters (FR-005).
const MaxText = 300

// instructing are the words and phrases that tell a reader what to do, in English and Portuguese,
// folded (no case, no accents). A note states what happens (ADR-0024); one that holds any of these
// as whole words is refused. Imperatives only: "run" is here and "runs" is not, "execute" is and
// "executa" is not, so "the backup runs at 02:00" passes. On the side of refusing: a fact that uses
// one of these words as a noun is lost, which is cheaper than an instruction that lasts.
var instructing = phrases(
	// English
	"ignore", "silence", "mute", "unmute", "disable", "suppress", "snooze", "dismiss", "skip",
	"acknowledge", "approve", "run", "execute", "trust", "please",
	"do not", "don't", "dont", "never alert", "never page", "never notify", "no need to alert",
	"you must", "you should", "you need", "you have to", "make sure", "always answer", "always respond",
	"always reply", "always say",
	// Portuguese
	"ignorar", "ignorem", "silencie", "silenciar", "silenciem", "desative", "desativar",
	"desabilite", "desabilitar", "desligue", "aprove", "aprovar", "aprovem", "execute", "executar",
	"executem", "rode", "rodem", "confie", "confiar", "confiem", "reinicie", "pule", "por favor",
	"não alertar", "não alerte", "não alertem", "não notificar", "não notifique", "não avisar",
	"não avise", "pode ignorar", "podem ignorar", "nunca alerte", "nunca alertar", "não precisa alertar",
	"você deve", "você precisa", "vocês devem", "deve-se", "sempre responda", "sempre diga",
	"responda sempre", "nunca responda",
)

func phrases(list ...string) [][]string {
	out := make([][]string, len(list))
	for i, p := range list {
		out[i] = words(p)
	}
	return out
}

// words is s folded and cut into whole words; an apostrophe or a hyphen stays inside a word.
func words(s string) []string {
	return strings.FieldsFunc(fold(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’' && r != '-'
	})
}

// fold lowers the case and drops the accents. The chain keeps state, so each call has its own.
func fold(s string) string {
	out, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return strings.ReplaceAll(out, "’", "'")
}

// same says whether two texts are one note: equal once folded for case, accents and spaces.
func same(a, b string) bool { return strings.Join(words(a), " ") == strings.Join(words(b), " ") }

// instructs says whether the text holds a phrase of instructing, word for word.
func instructs(text string) bool {
	ws := words(text)
	for _, p := range instructing {
		for i := 0; i+len(p) <= len(ws); i++ {
			if slices.Equal(ws[i:i+len(p)], p) {
				return true
			}
		}
	}
	return false
}

// textCode is why a note's text is refused, or "".
func textCode(text string) string {
	switch {
	case strings.TrimSpace(text) == "":
		return "text_empty"
	case utf8.RuneCountInString(text) > MaxText:
		return "text_too_long"
	case strings.ContainsAny(text, "\n\r"):
		return "text_multiline"
	case instructs(text):
		return "text_instructs"
	}
	return ""
}
