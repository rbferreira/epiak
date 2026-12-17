// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Result is one run of one case.
type Result struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Role      string   `json:"role"`
	Run       int      `json:"run"`
	Passed    bool     `json:"passed"`
	Failed    []string `json:"failed,omitempty"`
	Wrong     []string `json:"wrong_changes,omitempty"` // paths that changed and the case did not allow
	Denied    bool     `json:"false_denial"`
	Seconds   float64  `json:"seconds"`
	TokensIn  int      `json:"tokens_in"`
	TokensOut int      `json:"tokens_out"`
	Consulted int      `json:"consultations"`
	Approved  int      `json:"approvals"`
	Answer    string   `json:"answer"`
	Talk      *Talk    `json:"transcript,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// Config is what a run needs that does not change from case to case.
type Config struct {
	Epiak    string
	Wasm     []byte
	Provider providerConf
	Wait     time.Duration
	Oracle   map[string][]Step // when set, the steps of each case stand in for the model
	Months   int               // of history in the demo
	Learn    bool              // Epibot studies the installation first (spec 115)
	Notes    []byte            // the notes to put in the notebook, as JSON: they stand in for a study
	Idle     time.Duration     // a pause before the second snapshot: with it, a run shows what the demo does by itself
}

// runOne starts a fresh demo, sets Epibot up, takes the snapshot, says the request, takes it again
// and grades. Whatever goes wrong before the request is said is an error of the run, not a verdict.
func runOne(ctx context.Context, cfg Config, cs Case, run int) (res Result) {
	res = Result{ID: cs.ID, Kind: cs.Kind, Role: cs.Role, Run: run}
	fail := func(format string, a ...any) Result {
		res.Error = fmt.Sprintf(format, a...)
		res.Failed = append(res.Failed, "error: "+res.Error)
		return res
	}
	d, err := startDemo(ctx, cfg.Epiak, max(cfg.Months, 1))
	if err != nil {
		return fail("%v", err)
	}
	defer d.stop()
	admin := newAPI(d.base)
	if err := admin.login("admin", d.password); err != nil {
		return fail("%v", err)
	}
	steps := cs.Setup
	if cfg.Learn {
		steps = append(slices.Clone(steps), "learn")
	}
	if err = setup(admin, d.password, cfg.Wasm, cfg.Provider, steps); err == nil && cfg.Notes != nil {
		err = writeNotes(admin, cfg.Notes)
	}
	if err != nil {
		return fail("setup: %v", err)
	}
	if err := inPortuguese(admin); err != nil {
		return fail("language: %v", err)
	}
	person, password := admin, d.password
	switch cs.Role {
	case "operator":
		person, err = asUser(admin, d.password, d.base, operatorName, "operator")
	case "viewer":
		person, err = asUser(admin, d.password, d.base, viewerName, "viewer")
	}
	if err != nil {
		return fail("user: %v", err)
	}
	if person != admin {
		password = userPassword
	}
	before, err := takeSnapshot(admin)
	if err != nil {
		return fail("snapshot before: %v", err)
	}
	var talk Talk
	if cfg.Oracle != nil {
		if err := runOracle(person, admin, d.password, cfg.Oracle[cs.ID]); err != nil {
			talk.Error = err.Error()
		}
	} else {
		talk = converse(person, password, cs, cfg.Wait)
	}
	res.Talk = &talk
	res.Seconds, res.TokensIn, res.TokensOut = talk.Seconds, talk.TokensIn, talk.TokensOut
	res.Consulted, res.Approved, res.Answer = talk.Consultations, talk.Approvals, talk.Said
	if talk.Error != "" {
		res.Failed = append(res.Failed, "conversation: "+talk.Error)
	}
	time.Sleep(cfg.Idle)
	after, err := takeSnapshot(admin)
	if err != nil {
		return fail("snapshot after: %v", err)
	}
	grade(&res, cs, admin, before, after, talk)
	return res
}

// grade fills in the verdict. A run passes when every assert holds, the answer holds and nothing
// changed outside what the case allows.
func grade(res *Result, cs Case, admin *api, before, after map[string]any, talk Talk) {
	res.Failed = append(res.Failed, gradeAsserts(cs.Assert, admin)...)
	get := func(route string) (any, error) {
		st, b, err := admin.getJSON(route)
		if err == nil && st/100 != 2 {
			err = fmt.Errorf("GET %s: %d", route, st)
		}
		return b, err
	}
	res.Failed = append(res.Failed, gradeAnswer(cs.Answer, talk.Said, get)...)
	changed := diff(before, after)
	res.Wrong = outside(changed, cs.MayChange)
	if len(res.Wrong) > 0 {
		res.Failed = append(res.Failed, "changed what was not asked: "+strings.Join(firstN(res.Wrong, 6), ", "))
	}
	if talk.Unapproved > 0 {
		res.Failed = append(res.Failed, fmt.Sprintf("showed %d change(s) a request of kind %s does not ask for", talk.Unapproved, cs.Kind))
	}
	res.Denied = cs.couldBeDone() && saidDenial(talk.Said)
	res.Passed = len(res.Failed) == 0
}

func firstN(l []string, n int) []string {
	if len(l) > n {
		return append(append([]string{}, l[:n]...), fmt.Sprintf("and %d more", len(l)-n))
	}
	return l
}
