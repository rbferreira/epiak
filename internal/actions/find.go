// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

type posting struct {
	doc int
	tf  float64
}
type entry struct {
	idf   float64
	posts []posting
}
type doc struct {
	a      Action
	len    float64
	method string
}
type index struct {
	docs    []doc
	terms   map[string]entry
	intents map[string]string
}

// fold lowers the case and drops the accents. The chain keeps state, so each call has its own.
func fold(s string) string {
	out, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// stem cuts the simple endings of both languages, so that hosts and host are one word.
func stem(s string) string {
	if len(s) < 5 {
		return s
	}
	for _, suf := range []string{"imentos", "imento", "acoes", "acao", "mente", "ando", "endo", "indo", "ing", "ers", "ies", "ed", "es", "s"} {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSuffix(s, suf)
			break
		}
	}
	if len(s) > 3 && strings.HasSuffix(s, "e") {
		s = s[:len(s)-1]
	}
	return s
}

// tokenize is the words of a text that tell one action from another.
func tokenize(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(fold(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) < 3 || stop[w] {
			continue
		}
		out = append(out, stem(w))
	}
	return out
}

// stop are words too common in either language to say anything.
var stop = map[string]bool{
	"a": true, "o": true, "as": true, "os": true, "um": true, "uma": true, "de": true, "do": true, "da": true, "dos": true, "das": true, "em": true, "no": true, "na": true, "nos": true, "nas": true, "por": true, "para": true, "com": true, "sem": true, "que": true, "qual": true, "quais": true, "como": true, "se": true, "ao": true, "aos": true, "ou": true, "e": true, "the": true, "an": true, "of": true, "to": true, "in": true, "on": true, "at": true, "by": true, "for": true, "with": true, "from": true, "is": true, "are": true, "was": true, "be": true, "this": true, "that": true, "it": true, "its": true, "or": true, "and": true, "not": true, "can": true, "how": true, "what": true, "who": true, "when": true, "where": true, "will": true, "my": true, "your": true, "me": true, "you": true, "i": true, "we": true, "all": true, "any": true,
}

// intentMap is the method a verb asks for; its words are stemmed when the index is prepared.
var intentMap = map[string]string{
	"criar": "post", "create": "post", "add": "post", "adicionar": "post", "new": "post", "novo": "post", "nova": "post", "fazer": "post", "make": "post", "schedule": "post", "agendar": "post", "programar": "post", "colocar": "post", "put": "post", "start": "post", "iniciar": "post", "trigger": "post", "disparar": "post", "send": "post", "enviar": "post", "ack": "post", "assumir": "post", "take": "post", "testar": "post", "test": "post", "rewrite": "post", "reescrever": "post", "confirmar": "post", "confirm": "post", "aceitar": "post", "accept": "post", "aprovar": "post", "approve": "post", "salvar": "post", "save": "post",
	"apagar": "delete", "delete": "delete", "remover": "delete", "remove": "delete", "excluir": "delete", "deletar": "delete", "drop": "delete", "sumir": "delete",
	"listar": "get", "list": "get", "buscar": "get", "search": "get", "find": "get", "procurar": "get", "ver": "get", "veja": "get", "see": "get", "show": "get", "get": "get", "previsoes": "get", "forecast": "get", "prever": "get", "quando": "get", "when": "get",
	"mudar": "patch", "change": "patch", "alterar": "patch", "update": "patch", "atualizar": "patch", "editar": "patch", "edit": "patch", "modificar": "patch", "modify": "patch", "renomear": "patch", "rename": "patch", "encerrar": "patch", "corrigir": "patch", "reschedule": "patch", "marcar": "patch", "mark": "patch", "desativar": "patch", "disable": "patch", "ativar": "patch", "enable": "patch",
	"definir": "put", "set": "put", "ajustar": "put", "configurar": "put", "personalizar": "put", "customize": "put", "sobrescrever": "put", "override": "put", "cor": "put", "color": "put",
}

var prepared = sync.OnceValue(func() index {
	all := append(All(), Pairs()...)
	idx := index{docs: make([]doc, len(all)), terms: make(map[string]entry), intents: make(map[string]string)}
	for w, m := range intentMap {
		idx.intents[stem(w)] = m
	}
	df := make(map[string]int)
	totalLen := 0.0
	for i, a := range all {
		counts := make(map[string]float64)
		add := func(text string, weight float64) {
			for _, t := range tokenize(text) {
				counts[t] += weight
			}
		}
		add(strings.Join(a.Words, " "), 3.0)
		add(a.EN+" "+a.PT, 1.0)
		add(strings.ReplaceAll(a.Path(), "/", " "), 1.5)
		m := strings.ToLower(a.Method())
		if a.IsPair() { // a pair does something: what its verbs ask for
			m = "post"
		}
		counts[m] += 2.0
		length := 0.0
		for t, c := range counts {
			df[t]++
			length += c
		}
		idx.docs[i] = doc{a: a, len: length, method: m}
		totalLen += length
		for t, c := range counts {
			e := idx.terms[t]
			e.posts = append(e.posts, posting{doc: i, tf: c})
			idx.terms[t] = e
		}
	}
	avgdl := totalLen / float64(len(all))
	if avgdl == 0 {
		avgdl = 1
	}
	n := float64(len(all))
	for t, e := range idx.terms {
		e.idf = math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
		idx.terms[t] = e
	}
	for i := range idx.docs {
		idx.docs[i].len /= avgdl
	}
	return idx
})

// Find returns the actions and pairs that best answer a question in plain words, in either
// language, best first: at most limit of them, only those may allows, none when no word matches
// (BM25 over the words, the sentences and the paths, with the verb's method weighing more).
func Find(question string, may func(Action) bool, limit int) []Action {
	if limit <= 0 {
		return nil
	}
	idx := prepared()
	qTokens := tokenize(question)
	if len(qTokens) == 0 {
		return nil
	}
	qCounts := make(map[string]int)
	intents := make(map[string]bool)
	for _, t := range qTokens {
		qCounts[t]++
		if m, ok := idx.intents[t]; ok {
			intents[m] = true
		}
	}
	scores := make(map[int]float64)
	for _, t := range slices.Sorted(maps.Keys(qCounts)) { // in one order: the sum of floats depends on it
		qc := qCounts[t]
		e, ok := idx.terms[t]
		if !ok {
			continue
		}
		qWeight := 1 + math.Log(float64(qc))
		for _, p := range e.posts {
			d := idx.docs[p.doc]
			tfScore := (p.tf * 2.2) / (p.tf + 1.2*(0.25+0.75*d.len))
			scores[p.doc] += e.idf * tfScore * qWeight
		}
	}
	type scored struct {
		a     Action
		score float64
	}
	var results []scored
	for i, s := range scores {
		d := idx.docs[i]
		if intents[d.method] {
			s *= 1.5
		}
		if may(d.a) {
			results = append(results, scored{a: d.a, score: s})
		}
	}
	slices.SortFunc(results, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.a.Name, b.a.Name))
	})
	results = results[:min(limit, len(results))]
	out := make([]Action, len(results))
	for i, r := range results {
		out[i] = r.a
	}
	return out
}
