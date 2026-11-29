// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command aisim is a fake OpenAI-compatible provider for the resource benchmark (spec 010, T045):
// it answers every chat completion after a delay and reports how many requests it received and the
// most it held at once, on GET /stats.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/ai/aitest"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:19400", "address to listen on")
	delay := flag.Duration("delay", 10*time.Second, "how long each answer takes")
	flag.Parse()
	fake := aitest.New().Delay(*delay).Answer(`{"summary": "benchmark summary", "title": "benchmark", "body": "benchmark"}`)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"requests": fake.Count(), "max_in_flight": fake.InFlightMax()})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			fake.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
