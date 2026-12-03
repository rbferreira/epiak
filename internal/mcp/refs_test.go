// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A read tool runs as a person, with no token: the call reaches the API with no Authorization
// header and the context the caller built, and a tool that writes is refused whatever its name.
func TestRunReadSendsNoToken(t *testing.T) {
	type key struct{}
	var gotAuth, gotCtx string
	s := &Server{API: func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotCtx, _ = r.Context().Value(key{}).(string)
			_, _ = w.Write([]byte(`[{"id": 15, "opened_at": "x"}]`))
		})
	}}
	ctx := context.WithValue(context.Background(), key{}, "ana")
	body, err := s.RunRead(ctx, "list_incidents", map[string]any{"state": "open"})
	if err != nil || !strings.Contains(string(body), "15") {
		t.Fatalf("list_incidents: %s %v", body, err)
	}
	if gotAuth != "" || gotCtx != "ana" {
		t.Errorf("authorization %q, context value %q", gotAuth, gotCtx)
	}
	for _, name := range []string{"acknowledge_incident", "create_knowledge_draft", "start_maintenance", "no_such_tool"} {
		if _, err := s.RunRead(ctx, name, nil); !errors.Is(err, ErrNotRead) {
			t.Errorf("%s: %v, want ErrNotRead", name, err)
		}
	}
	for _, tool := range ReadTools() {
		if tool.Writes {
			t.Errorf("%s writes and is offered as a read tool", tool.Name)
		}
	}
}

func TestRefsComeFromTheResultsShape(t *testing.T) {
	list := `{"incidents": [{"id": 15, "opened_at": "2026-12-01T10:00:00Z", "root": "host:git1", "reason": "host:fake is down"},
		{"id": 16, "opened_at": "2026-12-01T11:00:00Z", "root": "check:7"}]}`
	found, n := Refs([]byte(list))
	got := map[string]string{}
	for _, f := range found {
		got[f.Ref] = f.To
	}
	want := map[string]string{"incident:15": "/incidents/15", "incident:16": "/incidents/16", "host:git1": "/hosts/git1", "check:7": "/checks/7"}
	if len(got) != len(want) || n != 2 {
		t.Fatalf("refs %v, count %d", got, n)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s -> %q, want %q", k, got[k], v)
		}
	}
	// A sentence a host wrote names nothing: the reason above held "host:fake" and gave no ref.
	if _, ok := got["host:fake"]; ok {
		t.Error("a host's own words became a reference")
	}
	if f, n := Refs([]byte(`{"id": 5, "type": "runbook", "title": "t", "status": "confirmed"}`)); n != -1 || len(f) != 1 || f[0].Ref != "knowledge:5" {
		t.Errorf("knowledge: %v %d", f, n)
	}
	if f, _ := Refs([]byte(`{"labels": {"key": "host:evil"}}`)); len(f) != 0 {
		t.Errorf("labels: %v", f)
	}
	if f, n := Refs([]byte(`not json`)); f != nil || n != -1 {
		t.Errorf("not json: %v %d", f, n)
	}
}
