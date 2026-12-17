// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command epiboteval runs the requests of a specification's evals.json against real demo servers
// with a real model, and grades what changed in the server (spec 114, user story 4): no model
// grades, only the server's own answers after the request and a snapshot of everything a request
// could have changed.
//
//	go run ./tools/epiboteval -epiak bin/epiak-linux-amd64 -plugin bin/plugins/epibot.wasm \
//	    -base-url URL -model NAME -runs 1 -parallel 3 [-only id,id] [-kind change] -out DIR < key
//
// The first line of standard input is the model's key; it is never printed or written. With -fake
// the model is a built-in one that denies every request, and no key is read.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "epiboteval:", err)
		os.Exit(1)
	}
}

func run() error {
	epiak := flag.String("epiak", "bin/epiak-linux-amd64", "the Epiak binary")
	plugin := flag.String("plugin", "bin/plugins/epibot.wasm", "the Epibot module")
	baseURL := flag.String("base-url", "", "the model's OpenAI-compatible base URL")
	model := flag.String("model", "", "the model's name")
	runs := flag.Int("runs", 1, "runs of each request")
	parallel := flag.Int("parallel", 3, "runs at once, each on a demo of its own")
	only := flag.String("only", "", "case ids, comma separated")
	kind := flag.String("kind", "", "only this kind of request")
	out := flag.String("out", "evals-out", "where results.json goes")
	evals := flag.String("evals", "specs/114-epibot-does-everything/evals.json", "the requests")
	fake := flag.Bool("fake", false, "use the built-in model that denies everything")
	wait := flag.Duration("wait", 4*time.Minute, "the longest one message may take")
	oracleFile := flag.String("oracle", "", "a file of API calls that do each request the right way: they stand in for the model, to prove the grading accepts a correct change")
	idle := flag.Duration("idle", 0, "a pause before the second snapshot, to see what the demo changes by itself")
	months := flag.Int("months", 1, "months of history in the demo")
	study := flag.Bool("learn", false, "have Epibot study the installation before each request (spec 115)")
	notesFile := flag.String("notes", "", "a file of notes put in the notebook before each request, in place of a study")
	flag.Parse()

	cases, err := loadCases(*evals)
	if err != nil {
		return err
	}
	if cases, err = selectCases(cases, *only, *kind); err != nil {
		return err
	}
	var oracle map[string][]Step
	if *oracleFile != "" {
		if oracle, err = loadOracle(*oracleFile); err != nil {
			return err
		}
		var withSteps []Case
		for _, c := range cases {
			if _, ok := oracle[c.ID]; ok {
				withSteps = append(withSteps, c)
			}
		}
		cases = withSteps
		*fake = true // no model is asked, and no key is read
	}
	if len(cases) == 0 || *runs < 1 || *parallel < 1 {
		return fmt.Errorf("nothing to run")
	}
	wasm, err := os.ReadFile(*plugin)
	if err != nil {
		return err
	}
	cfg := Config{Epiak: *epiak, Wasm: wasm, Wait: *wait, Idle: *idle, Months: *months, Learn: *study, Oracle: oracle, Provider: providerConf{BaseURL: *baseURL, Model: *model}}
	if *notesFile != "" {
		if cfg.Notes, err = os.ReadFile(*notesFile); err != nil {
			return err
		}
	}
	if *fake {
		base, stop, err := startFake()
		if err != nil {
			return err
		}
		defer stop()
		cfg.Provider = providerConf{BaseURL: base, Model: "fake-denial", Key: "sk-fake"}
	} else {
		if *baseURL == "" || *model == "" {
			return fmt.Errorf("-base-url and -model are needed, or -fake")
		}
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if cfg.Provider.Key = strings.TrimSpace(line); cfg.Provider.Key == "" {
			return fmt.Errorf("the model's key is the first line of standard input")
		}
	}
	redact := func(s string) string {
		if cfg.Provider.Key == "" {
			return s
		}
		return strings.ReplaceAll(s, cfg.Provider.Key, "***")
	}

	type job struct {
		i   int
		cs  Case
		run int
	}
	var jobs []job
	for _, cs := range cases {
		for r := 1; r <= *runs; r++ {
			jobs = append(jobs, job{len(jobs), cs, r})
		}
	}
	results := make([]Result, len(jobs))
	next := make(chan job)
	var wg sync.WaitGroup
	for w := 0; w < min(*parallel, len(jobs)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				r := runOne(context.Background(), cfg, j.cs, j.run)
				r.Error, r.Answer = redact(r.Error), redact(r.Answer)
				results[j.i] = r
				state := "pass"
				if !r.Passed {
					state = "FAIL"
				}
				fmt.Fprintf(os.Stderr, "%s %s (run %d) %.0fs\n", state, j.cs.ID, j.run, r.Seconds)
			}
		}()
	}
	for _, j := range jobs {
		next <- j
	}
	close(next)
	wg.Wait()

	name := *model
	if *fake {
		name = "fake (denies everything)"
	}
	if err := writeResults(*out, name, results, redact); err != nil {
		return err
	}
	writeTable(os.Stdout, name, results)
	return nil
}
