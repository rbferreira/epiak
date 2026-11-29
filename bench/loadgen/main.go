// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command loadgen serves synthetic exporters for the resource benchmark (ADR-0011): one per
// simulated host at /h/<n>/metrics, each with the series of package synth. Every value is
// synthetic; no real environment is involved.
//
// For the checks of spec 002 it also serves /alive/<n> (each host's host check; hosts 0 to
// -storm go down together for 5 minutes in every 10, the incident storm of ADR-0011), /c/<n> for
// HTTP checks, a DNS server answering every A query with 127.0.0.1, and /hook, a webhook receiver
// whose count /stats reports.
package main

import (
	"encoding/json"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rbferreira/epiak/bench/internal/synth"
)

// storming says whether host n is in the down half of the storm cycle.
func storming(n, storm int, now time.Time) bool {
	return n <= storm && (now.Unix()/60)%10 < 5
}

// serveDNS answers every A query with 127.0.0.1, for DNS checks.
func serveDNS(addr string) {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		log.Fatal(err)
	}
	buf := make([]byte, 512)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			continue
		}
		var p dnsmessage.Parser
		h, err := p.Start(buf[:n])
		if err != nil {
			continue
		}
		q, err := p.Question()
		if err != nil {
			continue
		}
		b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true})
		_ = b.StartQuestions()
		_ = b.Question(q)
		_ = b.StartAnswers()
		if q.Type == dnsmessage.TypeA {
			_ = b.AResource(dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60},
				dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}})
		}
		msg, _ := b.Finish()
		_, _ = pc.WriteTo(msg, from)
	}
}

func main() {
	listen := flag.String("listen", ":9300", "address to serve on")
	hosts := flag.Int("hosts", 50, "number of simulated hosts")
	storm := flag.Int("storm", 50, "hosts 0 to N go down together, 5 minutes in every 10")
	dnsAddr := flag.String("dns", "127.0.0.1:19353", "UDP address of the DNS server for checks")
	flag.Parse()
	go serveDNS(*dnsAddr)
	var hooks atomic.Int64
	http.HandleFunc("GET /alive/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		if storming(n, *storm, time.Now()) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_, _ = io.WriteString(w, "ok")
	})
	http.HandleFunc("GET /c/{n}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	http.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		hooks.Add(1)
	})
	http.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]int64{"hook_events": hooks.Load()})
	})
	http.HandleFunc("GET /h/{n}/metrics", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 0 || n >= *hosts {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		synth.Text(w, synth.Host(n, float64(time.Now().Unix())))
	})
	log.Printf("serving %d synthetic hosts on %s", *hosts, *listen)
	srv := &http.Server{Addr: *listen, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
