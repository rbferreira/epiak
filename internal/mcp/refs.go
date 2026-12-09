// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// ErrNotRead is a tool that is not a read tool, or does not exist.
var ErrNotRead = errors.New("mcp: not a read tool")

// ReadTools are the tools that change nothing: the only ones an agent is offered.
func ReadTools() []Tool {
	var out []Tool
	for _, t := range Tools {
		if !t.Writes {
			out = append(out, t)
		}
	}
	return out
}

// RunRead runs one read tool in process, as whoever the context's principal says (the API's
// middleware reads it from there): the same routes and handlers as a token's call, with no token
// minted or kept. The result is the tool's JSON, not yet fenced: the caller fences what it hands on.
func (s *Server) RunRead(ctx context.Context, name string, args map[string]any) ([]byte, error) {
	t, ok := Find(name)
	if !ok || t.Writes {
		return nil, ErrNotRead
	}
	if args == nil {
		args = map[string]any{}
	}
	return t.Run(ctx, &caller{s: s}, args)
}

// ErrNotActing is a tool that changes nothing, or does not exist.
var ErrNotActing = errors.New("mcp: not an acting tool")

// RunActing runs one acting tool in process, as the context's principal, exactly as RunRead runs a
// read tool: the route checks the principal's role and scope again. It is for an agent's change the
// person has just approved (spec 113); nothing else in process calls it.
func (s *Server) RunActing(ctx context.Context, name string, args map[string]any) ([]byte, error) {
	t, ok := Find(name)
	if !ok || !t.Writes {
		return nil, ErrNotActing
	}
	if args == nil {
		args = map[string]any{}
	}
	return t.Run(ctx, &caller{s: s}, args)
}

// Found is something a tool's result named that a fact may cite, and where it opens.
type Found struct {
	Ref string
	To  string
}

var (
	objectKey = regexp.MustCompile(`^(host|check):[A-Za-z0-9._-]{1,100}$`)
	idKeys    = []string{"key", "object", "root"}
)

// Refs reads a tool's JSON result and says what it named (incident:15, check:7, host:git1,
// knowledge:5) and how many things it listed: -1 for a result that is one thing, not a list. The
// references come from the result's own shape, never from a sentence in it.
func Refs(body []byte) (found []Found, count int) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(body)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, -1
	}
	count = -1
	switch x := v.(type) {
	case []any:
		count = len(x)
	case map[string]any:
		for _, k := range []string{"incidents", "hosts", "entries", "checks", "items", "containers", "sections"} {
			if l, ok := x[k].([]any); ok {
				count = len(l)
				break
			}
		}
	}
	seen := map[string]bool{}
	add := func(ref, to string) {
		if !seen[ref] && len(seen) < 200 {
			seen[ref] = true
			found = append(found, Found{Ref: ref, To: to})
		}
	}
	walkRefs(v, add)
	return found, count
}

func wholeNumber(v any) (string, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return "", false
	}
	if _, err := n.Int64(); err != nil {
		return "", false
	}
	return n.String(), true
}

func walkRefs(v any, add func(ref, to string)) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			walkRefs(e, add)
		}
	case map[string]any:
		id, hasID := wholeNumber(x["id"])
		_, opened := x["opened_at"]
		_, hasType := x["type"]
		_, hasTitle := x["title"]
		_, hasStatus := x["status"]
		_, hasAddress := x["address"]
		name, _ := x["name"].(string)
		switch {
		case hasID && opened:
			add("incident:"+id, "/incidents/"+id)
		case hasID && hasType && hasTitle && hasStatus:
			add("knowledge:"+id, "/knowledge/"+id)
		case name != "" && hasAddress && objectKey.MatchString("host:"+name):
			add("host:"+name, "/hosts/"+url.PathEscape(name))
		}
		for _, k := range idKeys {
			if s, ok := x[k].(string); ok && objectKey.MatchString(s) {
				kind, rest, _ := strings.Cut(s, ":")
				if kind == "host" {
					add(s, "/hosts/"+url.PathEscape(rest))
				} else {
					add(s, "/checks/"+url.PathEscape(rest))
				}
			}
		}
		for k, e := range x {
			// What a host's own words fill is never a source of references.
			if k == "labels" || k == "detail" || k == "reason" || k == "last_error" {
				continue
			}
			walkRefs(e, add)
		}
	}
}
