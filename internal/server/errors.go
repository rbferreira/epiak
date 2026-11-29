// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

// Error is an API error: an HTTP status, a stable code from the catalogs, and the parameters of
// its message. Handlers return it; WriteError turns it into the response (research R14).
type Error struct {
	Status int
	Code   string
	Params map[string]any
}

func (e *Error) Error() string { return e.Code }

// Word is a parameter that is itself a message of the catalogs: the response keeps its code in
// params, and its message has the text in the reader's language. A code the catalogs lack is
// shown as the code, so nothing goes blank.
type Word string

// Errorf builds an Error.
func Errorf(status int, code string, params map[string]any) *Error {
	return &Error{Status: status, Code: code, Params: params}
}

// errorBody is the JSON shape of every API error (contracts/rest-api.yaml, Error).
type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message" i18n:"translated"`
	Params  map[string]any `json:"params,omitempty"`
}

// WriteError writes err as a translated JSON error. Anything that is not an *Error is logged and
// answered as a 500 with no detail, so internal messages never reach the client.
func (s *Server) WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		s.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		e = &Error{Status: http.StatusInternalServerError, Code: "internal_error"}
	}
	lang := s.catalog.Negotiate(LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	texts := make(map[string]any, len(e.Params))
	for k, v := range e.Params {
		texts[k] = v
		if word, ok := v.(Word); ok {
			texts[k] = string(word)
			if s.catalog.Has(string(word)) {
				texts[k] = s.catalog.Message(lang, string(word), nil)
			}
		}
	}
	WriteJSON(w, e.Status, errorBody{
		Code:    e.Code,
		Message: s.catalog.Message(lang, e.Code, texts),
		Params:  e.Params,
	})
}

// WriteJSON writes v as the JSON body with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent; the client sees a truncated body. Nothing else to do.
		slog.Default().Debug("write json", "err", err)
	}
}

// WriteJSONGzip is WriteJSON compressed with gzip when the client accepts it, for large answers
// such as the overview (spec 004): about 3,000 rows at 500 hosts, read on phones.
func WriteJSONGzip(w http.ResponseWriter, r *http.Request, status int, v any) {
	if !acceptsGzip(r) {
		WriteJSON(w, status, v)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	w.WriteHeader(status)
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed) // a valid level never fails; speed matters on a Pi
	if err := json.NewEncoder(gz).Encode(v); err != nil {
		slog.Default().Debug("write json", "err", err)
	}
	if err := gz.Close(); err != nil {
		slog.Default().Debug("write json", "err", err)
	}
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") && strings.ReplaceAll(strings.TrimSpace(q), " ", "") != "q=0" {
			return true
		}
	}
	return false
}

// Gzip compresses b at the fastest level, for an answer kept and sent many times.
func Gzip(b []byte) []byte {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	_, _ = gz.Write(b)
	_ = gz.Close()
	return buf.Bytes()
}

// WriteEncoded sends a JSON answer already encoded, compressed when the client accepts it.
func WriteEncoded(w http.ResponseWriter, r *http.Request, status int, plain, gzipped []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Add("Vary", "Accept-Encoding")
	body := plain
	if acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		body = gzipped
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
