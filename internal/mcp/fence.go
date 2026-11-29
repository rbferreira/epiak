// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"encoding/json"

	"github.com/rbferreira/epiak/internal/untrusted"
)

// fenceHostText marks the host-sourced strings of a tool's JSON result (spec 034, issue #93): an
// incident's reason and a check's last error, which a monitored host's own output can write, the
// text of a probable-cause candidate or of a fact a model's claim cites, and a host's labels. Each becomes a host-data block, so a
// client that lets a model act on tool output can tell data from instructions. The JSON shape is
// unchanged. A result with nothing to mark, or that is not JSON, comes back byte for byte.
func fenceHostText(body []byte) []byte {
	t := bytes.TrimSpace(body)
	if len(t) == 0 || (t[0] != '{' && t[0] != '[') {
		return body
	}
	dec := json.NewDecoder(bytes.NewReader(t))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return body
	}
	if !fenceWalk(v) {
		return body
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return body
	}
	return bytes.TrimRight(out.Bytes(), "\n")
}

// fenceWalk fences in place and reports whether it changed anything.
func fenceWalk(v any) bool {
	changed := false
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if fenceWalk(e) {
				changed = true
			}
		}
	case map[string]any:
		_, incident := x["opened_at"] // an incident, or an item of an object's history
		_, candidate := x["ref"]      // a probable-cause candidate
		_, kind := x["kind"]
		_, id := x["id"]
		_, at := x["at"]
		fact := kind && id && at // a fact a model's claim cites (spec 090): its words may quote a host
		for k, e := range x {
			switch {
			case (k == "reason" && incident) || k == "last_error" || (k == "text" && (candidate || fact)):
				if s, ok := e.(string); ok && s != "" {
					x[k], changed = untrusted.Fence(s), true
				}
			case k == "labels":
				if m, ok := e.(map[string]any); ok {
					for lk, lv := range m {
						if s, ok := lv.(string); ok && s != "" {
							m[lk], changed = untrusted.Fence(s), true
						}
					}
				}
			case k == "detail":
				// A timeline event's detail carries the opening reason.
				if m, ok := e.(map[string]any); ok {
					if s, ok := m["reason"].(string); ok && s != "" {
						m["reason"], changed = untrusted.Fence(s), true
					}
					// A diagnostic's output is what the host printed (spec 045).
					if s, ok := m["output"].(string); ok && s != "" {
						m["output"], changed = untrusted.Fence(s), true
					}
				}
			default:
				if fenceWalk(e) {
					changed = true
				}
			}
		}
	}
	return changed
}
