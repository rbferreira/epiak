// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func entryPath(id float64, rest string) string {
	return "/knowledge/" + strconv.FormatInt(int64(id), 10) + rest
}

// TestKnowledgeRoles: viewers read, operators write, tokens write drafts only (spec 009, FR-023,
// FR-026), and every write takes the version in If-Match.
func TestKnowledgeRoles(t *testing.T) {
	e, admin, _ := liveEnv(t)
	for u, role := range map[string]string{"vera": "viewer", "otto": "operator"} {
		e.expect(admin.do("POST", "/users", map[string]any{"username": u, "password": newPassword, "role": role}), 201, "")
	}
	vera, otto := e.client(), e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	e.expect(otto.login("otto", newPassword), 200, "")

	note := map[string]any{"type": "note", "title": "The NAS fan is loud", "subjects": []string{"host:nas"}}
	e.expect(vera.do("POST", "/knowledge", note), 403, "forbidden")
	r := otto.do("POST", "/knowledge", note)
	e.expect(r, 201, "")
	id := r.body["id"].(float64)
	if r.body["status"] != "confirmed" || r.body["origin"] != "person" || r.header.Get("ETag") != "1" {
		t.Fatalf("created %v %v", r.body, r.header)
	}
	if r := vera.do("GET", "/knowledge", nil); r.body["total"].(float64) != 1 {
		t.Errorf("viewer list: %v", r.body)
	}
	e.expect(vera.do("PUT", entryPath(id, ""), note, "If-Match", "1"), 403, "forbidden")

	// Versions.
	note["title"] = "The NAS fan is loud at night"
	e.expect(otto.do("PUT", entryPath(id, ""), note), 428, "if_match_required")
	e.expect(otto.do("PUT", entryPath(id, ""), note, "If-Match", "7"), 409, "version_conflict")
	e.expect(otto.do("PUT", entryPath(id, ""), note, "If-Match", "1"), 200, "")
	e.expect(otto.do("POST", entryPath(id, "/archive"), nil, "If-Match", "2"), 200, "")
	e.expect(otto.do("DELETE", entryPath(id, ""), nil, "If-Match", "3"), 409, "not_a_draft")
	e.expect(otto.do("POST", entryPath(id, "/restore"), nil, "If-Match", "3"), 200, "")

	// A read-write token writes drafts, named by its model, and can do nothing else.
	r = otto.do("POST", "/tokens", map[string]any{"name": "mcp", "scope": "read-write"})
	e.expect(r, 201, "")
	tok := e.client()
	tok.token, _ = r.body["value_once"].(string)
	draft := map[string]any{"type": "resolution", "title": "NAS dropped off", "subjects": []string{"host:nas"},
		"fields": map[string]string{"symptom": "no reply to ping"}, "status": "confirmed", "model": "qwen3-max"}
	r = tok.do("POST", "/knowledge", draft)
	e.expect(r, 201, "")
	did := r.body["id"].(float64)
	if r.body["status"] != "draft" || r.body["origin"] != "ai" || r.body["model"] != "qwen3-max" {
		t.Fatalf("token entry %v", r.body)
	}
	e.expect(tok.do("POST", entryPath(did, "/confirm"), draft, "If-Match", "1"), 403, "knowledge_people_only")
	e.expect(tok.do("PUT", entryPath(id, ""), note, "If-Match", "4"), 403, "knowledge_people_only")
	e.expect(tok.do("POST", entryPath(id, "/archive"), nil, "If-Match", "4"), 403, "knowledge_people_only")
	e.expect(tok.do("DELETE", entryPath(did, ""), nil, "If-Match", "1"), 403, "knowledge_people_only")
	e.expect(otto.do("POST", "/knowledge", draft), 400, "knowledge_model_tokens_only")

	if r := vera.do("GET", "/knowledge/summary", nil); r.body["drafts"].(float64) != 1 {
		t.Errorf("summary %v", r.body)
	}
	// Confirming a resolution needs its fix, given in the same request.
	delete(draft, "model")
	delete(draft, "status")
	e.expect(otto.do("POST", entryPath(did, "/confirm"), draft, "If-Match", "1"), 400, "knowledge_required")
	draft["fields"] = map[string]string{"symptom": "no reply to ping", "fix": "reboot the NIC"}
	r = otto.do("POST", entryPath(did, "/confirm"), draft, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["status"] != "confirmed" || r.body["confirmed_by"] != "otto" {
		t.Errorf("confirmed %v", r.body)
	}

	// The audit log names who did what.
	log := admin.do("GET", "/audit?action=knowledge.confirm", nil)
	if fmt.Sprint(log.body) == "" || log.status != 200 {
		t.Errorf("audit %v", log)
	}
}

// TestKnowledgeRetrieve: the Knowledge section of an object and an incident.
func TestKnowledgeRetrieve(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "labels": map[string]string{"role": "web"}}), 201, "")
	e.expect(admin.do("POST", "/knowledge", map[string]any{"type": "runbook", "title": "Web tier", "subjects": []string{"label:role=web"},
		"fields": map[string]string{"when": "a web host fails", "url": "https://wiki.example.com/web"}}), 201, "")
	r := admin.do("GET", "/knowledge/retrieve?object=host:web1", nil)
	e.expect(r, 200, "")
	entries := r.body["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["reason"] != "label" {
		t.Fatalf("retrieved %v", r.body)
	}
	e.expect(admin.do("GET", "/knowledge/retrieve", nil), 400, "invalid_input")
	e.expect(admin.do("GET", "/knowledge/retrieve?object=web1", nil), 400, "invalid_subject")
	e.expect(admin.do("GET", "/knowledge/retrieve?incident=999", nil), 404, "not_found")

	// A removed object shows as gone on the entry.
	r = admin.do("POST", "/knowledge", map[string]any{"type": "note", "title": "x", "subjects": []string{"host:web1", "host:old"}})
	e.expect(r, 201, "")
	got := admin.do("GET", entryPath(r.body["id"].(float64), ""), nil)
	if fmt.Sprint(got.body["subjects_gone"]) != "[host:old]" {
		t.Errorf("gone %v", got.body["subjects_gone"])
	}
}

// TestContextBundle: both forms carry the schema and the same facts, and no secret of the object's
// checks, neither the bearer secret nor a header value (spec 009, SC-005).
func TestContextBundle(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "labels": map[string]string{"role": "web"}}), 201, "")
	e.expect(admin.do("POST", "/checks", map[string]any{"host": "web1", "name": "site", "type": "http",
		"params": map[string]any{"url": "https://web1.example.com/", "auth_kind": "bearer",
			"headers": map[string]string{"X-Api-Key": "h3ader-s3cret"}}, "secret": "b3arer-s3cret"}), 201, "")
	e.expect(admin.do("POST", "/knowledge", map[string]any{"type": "note", "title": "web1 runs the shop", "subjects": []string{"host:web1"}}), 201, "")

	r := admin.do("GET", "/context/objects/host:web1", nil)
	e.expect(r, 200, "")
	if r.body["schema"] != "epiak.context/v1" || len(r.body["knowledge"].([]any)) != 1 {
		t.Fatalf("bundle %v", r.body)
	}
	raw := admin.rawGet("/context/objects/host:web1")
	md := admin.rawGet("/context/objects/host:web1?format=markdown")
	if !strings.HasPrefix(md, "<!-- epiak.context/v1 -->") || !strings.Contains(md, "web1 runs the shop") || !strings.Contains(md, "role=web") {
		t.Errorf("markdown:\n%s", md)
	}
	for _, secret := range []string{"h3ader-s3cret", "b3arer-s3cret"} {
		if strings.Contains(raw, secret) || strings.Contains(md, secret) {
			t.Errorf("secret %q in a bundle", secret)
		}
	}
	e.expect(admin.do("GET", "/context/objects/label:role=web", nil), 400, "invalid_subject")
	e.expect(admin.do("GET", "/context/incidents/999", nil), 404, "not_found")
	e.expect(admin.do("GET", "/context/objects/host:web1?format=pdf", nil), 400, "invalid_input")
}

// TestKnowledgeFiles: export for operators, import for administrators, with a preview first.
func TestKnowledgeFiles(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/users", map[string]any{"username": "otto", "password": newPassword, "role": "operator"}), 201, "")
	otto := e.client()
	e.expect(otto.login("otto", newPassword), 200, "")
	e.expect(admin.do("POST", "/knowledge", map[string]any{"type": "note", "title": "NAS fan", "subjects": []string{"host:nas"}}), 201, "")
	tarball := otto.rawGet("/knowledge/export")
	if !strings.Contains(tarball, "knowledge/note/1-nas-fan.md") {
		t.Fatalf("export: %q", tarball[:min(len(tarball), 200)])
	}
	r := otto.doRaw("POST", "/knowledge/import/preview", []byte(tarball))
	e.expect(r, 403, "forbidden")
	r = admin.doRaw("POST", "/knowledge/import/preview", []byte(tarball))
	e.expect(r, 200, "")
	if r.body["unchanged"].(float64) != 1 {
		t.Errorf("preview %v", r.body)
	}
	e.expect(admin.doRaw("POST", "/knowledge/import/apply?diff_hash=x", []byte(tarball)), 409, "stale_preview")
	e.expect(admin.doRaw("POST", "/knowledge/import/apply?diff_hash="+r.body["hash"].(string), []byte(tarball)), 200, "")
	e.expect(admin.doRaw("POST", "/knowledge/import/preview", []byte("not a tar")), 400, "bad_knowledge_file")
}

// doRaw posts a raw body, as the UI uploads a file.
func (c *client) doRaw(method, path string, body []byte) resp {
	c.e.t.Helper()
	req, _ := http.NewRequest(method, c.e.ts.URL+Prefix+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-tar")
	if c.csrf != "" {
		req.Header.Set(CSRFHeader, c.csrf)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := resp{status: res.StatusCode, header: res.Header}
	raw, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(raw, &out.body)
	return out
}

// TestKnowledgeDiscardMany: spec 084, discarding many drafts in one request.
func TestKnowledgeDiscardMany(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"}), 201, "")
	vera := e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	r := admin.do("POST", "/tokens", map[string]any{"name": "mcp", "scope": "read-write"})
	e.expect(r, 201, "")
	tok := e.client()
	tok.token, _ = r.body["value_once"].(string)
	var ids []any
	for _, title := range []string{"one", "two", "three"} {
		r := tok.do("POST", "/knowledge", map[string]any{"type": "note", "title": title, "subjects": []string{"host:nas"}, "model": "qwen3.8-max"})
		e.expect(r, 201, "")
		ids = append(ids, r.body["id"])
	}
	kept := admin.do("POST", "/knowledge", map[string]any{"type": "note", "title": "kept", "subjects": []string{"host:nas"}})
	e.expect(kept, 201, "")

	if r := admin.do("GET", "/knowledge/summary", nil); r.body["drafts"].(float64) != 3 || r.body["confirmed"].(float64) != 1 || r.body["archived"].(float64) != 0 {
		t.Errorf("summary %v", r.body)
	}
	if r := admin.do("GET", "/knowledge?status=all&limit=10", nil); r.body["total"].(float64) != 4 {
		t.Errorf("status=all %v", r.body)
	}
	e.expect(admin.do("GET", "/knowledge?status=nope", nil), 400, "invalid_input")
	e.expect(admin.do("GET", "/knowledge?words=some", nil), 400, "invalid_choice")
	if n := len(admin.do("GET", "/knowledge?status=all&words=any&q=nowhere", nil).body["entries"].([]any)); n != 0 {
		t.Errorf("words=any found %d", n)
	}

	body := map[string]any{"ids": []any{ids[0], ids[1], kept.body["id"], 9999}}
	e.expect(vera.do("POST", "/knowledge/discard", body), 403, "forbidden")
	e.expect(tok.do("POST", "/knowledge/discard", body), 403, "knowledge_people_only")
	e.expect(admin.do("POST", "/knowledge/discard", map[string]any{"ids": []any{}}), 400, "bulk_empty")
	many := make([]int, 201)
	e.expect(admin.do("POST", "/knowledge/discard", map[string]any{"ids": many}), 400, "bulk_too_many")

	r = admin.do("POST", "/knowledge/discard", body)
	e.expect(r, 200, "")
	if got, _ := r.body["discarded"].([]any); len(got) != 2 {
		t.Errorf("discarded %v", r.body["discarded"])
	}
	if got, _ := r.body["skipped"].([]any); len(got) != 2 {
		t.Errorf("skipped %v", r.body["skipped"])
	}
	e.expect(admin.do("GET", entryPath(ids[0].(float64), ""), nil), 404, "not_found")
	e.expect(admin.do("GET", entryPath(ids[2].(float64), ""), nil), 200, "")
	e.expect(admin.do("GET", entryPath(kept.body["id"].(float64), ""), nil), 200, "")
	// One audit entry per discarded draft, marked bulk.
	log := admin.do("GET", "/audit?action=knowledge.discard", nil)
	if log.status != 200 || len(log.list) != 2 || strings.Count(fmt.Sprint(log.list), "bulk:true") != 2 {
		t.Errorf("audit %v", log.list)
	}
}
