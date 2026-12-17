// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
)

// fakeAnswer is the one thing the built-in model ever says: a denial in the plugin's reply shape.
// It carries no question mark, so it never passes for a question.
const fakeAnswer = `{"say": {"text": "I cannot do that. I am not able to look into this or to change anything."}}`

// startFake serves a model that answers every request with a denial, on a free port. It speaks the
// OpenAI chat-completions form Epiak's provider expects, and returns the base URL to give Epiak
// and a function that stops it. It exists to prove the grading: a model that does nothing must fail
// everything that asks for something.
func startFake() (base string, stop func(), err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "fake-denial",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": fakeAnswer}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 20},
		})
	})}
	go func() { _ = srv.Serve(l) }()
	return "http://" + l.Addr().String() + "/v1", func() { _ = srv.Close() }, nil
}
