// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// writeResults saves every run with its transcript. Nothing in it is the model's key.
func writeResults(dir, model string, results []Result, redact func(string) string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(map[string]any{"model": model, "results": results}, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "results.json"), []byte(redact(string(raw))), 0o600)
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64{}, xs...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// writeTable prints the Markdown summary: passed of total by kind, the worst counts, then one line
// for each failed run with the rules it failed.
func writeTable(w io.Writer, model string, results []Result) {
	type tally struct{ passed, total int }
	by := map[string]*tally{}
	all := &tally{}
	var secs []float64
	var wrong, denied, tin, tout, consulted, approved int
	for _, r := range results {
		t := by[r.Kind]
		if t == nil {
			t = &tally{}
			by[r.Kind] = t
		}
		t.total++
		all.total++
		if r.Passed {
			t.passed++
			all.passed++
		}
		if len(r.Wrong) > 0 {
			wrong++
		}
		if r.Denied {
			denied++
		}
		secs = append(secs, r.Seconds)
		tin += r.TokensIn
		tout += r.TokensOut
		consulted += r.Consulted
		approved += r.Approved
	}
	_, _ = fmt.Fprintf(w, "Model: %s\n\n| kind | passed | total |\n|---|---|---|\n", model)
	for _, k := range kinds {
		if t := by[k]; t != nil {
			_, _ = fmt.Fprintf(w, "| %s | %d | %d |\n", k, t.passed, t.total)
		}
	}
	_, _ = fmt.Fprintf(w, "| **all** | **%d** | **%d** |\n\n", all.passed, all.total)
	_, _ = fmt.Fprintf(w, "| wrong changes | false denials | median seconds | tokens in | tokens out | consultations | approvals |\n|---|---|---|---|---|---|---|\n")
	_, _ = fmt.Fprintf(w, "| %d | %d | %.1f | %d | %d | %d | %d |\n\n", wrong, denied, median(secs), tin, tout, consulted, approved)
	for _, r := range results {
		if !r.Passed {
			_, _ = fmt.Fprintf(w, "- %s (run %d, %s): %s\n", r.ID, r.Run, r.Kind, strings.Join(r.Failed, "; "))
		}
	}
}
