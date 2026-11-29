// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package aitest is a fake OpenAI-compatible provider for tests, the benchmark and the quickstart
// of spec 010: it answers a set text after a set delay and records every request it receives.
package aitest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Provider is the fake. Its fields may be changed between requests.
type Provider struct {
	mu        sync.Mutex
	text      string
	delay     time.Duration
	status    int
	model     string
	tokensIn  int
	tokensOut int
	hang      bool
	script    []string // answers given in order before text (spec 090)
	noSchema  bool     // refuse requests asking for structured output, as some servers do

	bodies   [][]byte
	keys     []string
	inFlight int
	maxSeen  int
	release  chan struct{}
}

// New returns a fake answering "ok" at once.
func New() *Provider {
	return &Provider{text: "ok", status: http.StatusOK, model: "fake-1", tokensIn: 100, tokensOut: 20, release: make(chan struct{})}
}

// Answer sets the text of the next answers.
func (p *Provider) Answer(text string) *Provider { p.mu.Lock(); p.text = text; p.mu.Unlock(); return p }

// Script makes the next answers these texts, in order; after them, the text of Answer.
func (p *Provider) Script(texts ...string) *Provider {
	p.mu.Lock()
	p.script = append([]string{}, texts...)
	p.mu.Unlock()
	return p
}

// RefuseSchema makes the fake answer 400 to any request with a response_format, as a server that
// does not support structured output does.
func (p *Provider) RefuseSchema() *Provider { p.mu.Lock(); p.noSchema = true; p.mu.Unlock(); return p }

// Delay sets how long each answer waits.
func (p *Provider) Delay(d time.Duration) *Provider {
	p.mu.Lock()
	p.delay = d
	p.mu.Unlock()
	return p
}

// Status sets the HTTP status of the next answers.
func (p *Provider) Status(code int) *Provider { p.mu.Lock(); p.status = code; p.mu.Unlock(); return p }

// Hang makes answers wait until Release or the request ends.
func (p *Provider) Hang() *Provider { p.mu.Lock(); p.hang = true; p.mu.Unlock(); return p }

// Release lets every hanging answer go.
func (p *Provider) Release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hang = false
	close(p.release)
	p.release = make(chan struct{})
}

// Count is how many requests arrived.
func (p *Provider) Count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.bodies) }

// Bodies are the request bodies received, in order.
func (p *Provider) Bodies() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]byte{}, p.bodies...)
}

// Keys are the bearer keys received, in order ("" for none).
func (p *Provider) Keys() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.keys...)
}

// InFlightMax is the most requests answered at once.
func (p *Provider) InFlightMax() int { p.mu.Lock(); defer p.mu.Unlock(); return p.maxSeen }

// ServeHTTP answers POST /chat/completions under any prefix.
func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.bodies = append(p.bodies, body)
	p.keys = append(p.keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	p.inFlight++
	p.maxSeen = max(p.maxSeen, p.inFlight)
	text, delay, status, model, in, out, hang, release := p.text, p.delay, p.status, p.model, p.tokensIn, p.tokensOut, p.hang, p.release
	if p.noSchema && strings.Contains(string(body), `"response_format"`) {
		status = http.StatusBadRequest
	} else if len(p.script) > 0 {
		text, p.script = p.script[0], p.script[1:]
	}
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.inFlight--; p.mu.Unlock() }()
	if hang {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status != http.StatusOK {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": http.StatusText(status)}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"model":   model,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": text}}},
		"usage":   map[string]any{"prompt_tokens": in, "completion_tokens": out},
	})
}

// Start serves the fake on a local port until the returned server is closed.
func Start(p *Provider) *httptest.Server { return httptest.NewServer(p) }
