// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command coolifysim simulates a Coolify instance's API for trying the Coolify reader (spec 012):
// the requests Epiak's reader makes, answered with invented data. It accepts GET only.
//
// With -control it also takes, on a plain HTTP address, the scenario changes:
//
//	POST /scenario?name=healthy|app-exits|server-unreachable|api-down|unauthorized
//
// The API token it accepts is printed at start. Every value is synthetic.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/rbferreira/epiak/bench/coolifysim/sim"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18000", "address to serve the API on (plain HTTP, as Coolify does by default)")
	control := flag.String("control", "", "plain HTTP address for the scenario changes")
	scenario := flag.String("scenario", sim.Healthy, "the scenario to start in")
	flag.Parse()

	s := sim.New()
	if err := s.Scenario(*scenario); err != nil {
		log.Fatal(err)
	}
	if *control != "" {
		go func() {
			ctl := &http.Server{Addr: *control, Handler: s.Control(), ReadHeaderTimeout: 10 * time.Second}
			log.Fatal(ctl.ListenAndServe())
		}()
	}
	log.Printf("coolify simulator on http://%s, token %s, scenarios %v", *listen, sim.Token, sim.Scenarios)
	srv := &http.Server{Addr: *listen, Handler: s, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
