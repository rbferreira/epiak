// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/prompb"
)

// rwBody is a remote-write 1.0 request of n series named name, one sample each, at the test clock.
func rwBody(t *testing.T, e *env, name string, n int, extra ...prompb.Label) []byte {
	t.Helper()
	req := prompb.WriteRequest{}
	for i := 0; i < n; i++ {
		ls := []prompb.Label{{Name: "__name__", Value: name}, {Name: "job", Value: "node"}, {Name: "instance", Value: fmt.Sprintf("10.0.0.%d:9100", i)}}
		ls = append(ls, extra...)
		req.Timeseries = append(req.Timeseries, prompb.TimeSeries{Labels: ls,
			Samples: []prompb.Sample{{Timestamp: e.clock.Now().UnixMilli(), Value: float64(i)}}})
	}
	raw, err := req.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return snappy.Encode(nil, raw)
}

// rwPost sends a body to the endpoint with the client's credentials.
func (c *client) rwPost(body []byte, headers ...string) resp {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.ts.URL+RemoteWritePath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.csrf != "" {
		req.Header.Set(CSRFHeader, c.csrf)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: buf.String()}
	if strings.HasPrefix(out.raw, "{") {
		out.body = map[string]any{}
		_ = json.Unmarshal(buf.Bytes(), &out.body)
	}
	return out
}

func rwSettings(e *env, a *client, patch map[string]any) {
	e.t.Helper()
	s := a.do("GET", "/settings", nil)
	e.expect(a.do("PATCH", "/settings", patch, "If-Match", fmt.Sprint(int64(s.body["version"].(float64)))), 200, "")
}

func storedSeries(t *testing.T, e *env, name string) []labels.Labels {
	t.Helper()
	q, err := e.series.Queryable().Querier(0, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	set := q.Select(context.Background(), false, nil, labels.MustNewMatcher(labels.MatchEqual, "__name__", name))
	var out []labels.Labels
	for set.Next() {
		out = append(out, set.At().Labels())
	}
	if err := set.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRemoteWrite is spec 058: off means 404, a token of scope read-write writes, the source label
// and the cap hold, and the screen's numbers add up.
func TestRemoteWrite(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	writer := tokenClient(t, e, op, "read-write") // named "mcp-read-write"
	reader := tokenClient(t, e, op, "read")
	body := rwBody(t, e, "ext_up", 3, prompb.Label{Name: "host", Value: "web1"})

	// Off by default: 404 for everyone, with or without a token.
	if r := writer.rwPost(body); r.status != 404 {
		t.Fatalf("off, with token: %d %s", r.status, r.raw)
	}
	if r := e.client().rwPost(body); r.status != 404 {
		t.Fatalf("off, anonymous: %d", r.status)
	}

	rwSettings(e, a, map[string]any{"remote_write_enabled": true, "remote_write_series_cap": 100})

	// Refusals: nobody, a read token, a session, a viewer's token, a 2.0 request, bad bodies.
	if r := e.client().rwPost(body); r.status != 401 {
		t.Errorf("anonymous: %d", r.status)
	}
	if r := reader.rwPost(body); r.status != 403 {
		t.Errorf("read scope: %d", r.status)
	}
	if r := op.rwPost(body); r.status != 401 || r.body["code"] != "token_required" {
		t.Errorf("session: %d %s", r.status, r.raw)
	}
	vr := e.client()
	e.expect(vr.login("ana", newPassword), 200, "")
	viewerToken := tokenClient(t, e, vr, "read-write")
	if r := viewerToken.rwPost(body); r.status != 403 {
		t.Errorf("a viewer's token: %d", r.status)
	}
	if r := writer.rwPost(body, "Content-Type", "application/x-protobuf;proto=io.prometheus.write.v2.Request"); r.status != 415 {
		t.Errorf("2.0: %d", r.status)
	}
	if r := writer.rwPost([]byte("not snappy at all")); r.status != 400 || r.body["code"] != "remote_write_malformed" {
		t.Errorf("malformed: %d %s", r.status, r.raw)
	}
	if got := storedSeries(t, e, "ext_up"); len(got) != 0 {
		t.Fatalf("refusals stored %d series", len(got))
	}

	// A real request round trip: stored under the source label, Epiak's identity labels moved.
	if r := writer.rwPost(body); r.status != 204 {
		t.Fatalf("write: %d %s", r.status, r.raw)
	}
	got := storedSeries(t, e, "ext_up")
	if len(got) != 3 {
		t.Fatalf("stored %d series, want 3", len(got))
	}
	for _, ls := range got {
		if ls.Get("remote_source") != "mcp-read-write" || ls.Get("host") != "" || ls.Get("exported_host") != "web1" || ls.Get("job") != "node" {
			t.Errorf("labels %s", ls)
		}
	}

	// The screen's numbers.
	r := a.do("GET", "/remote-write", nil)
	e.expect(r, 200, "")
	src := r.body["sources"].([]any)
	if r.body["enabled"] != true || r.body["series_cap"] != float64(100) || len(src) != 1 {
		t.Fatalf("status: %v", r.body)
	}
	row := src[0].(map[string]any)
	if row["source"] != "mcp-read-write" || row["active_series"] != float64(3) || row["samples_stored"] != float64(3) || row["samples_refused"] != float64(0) {
		t.Errorf("row: %v", row)
	}
	e.expect(op.do("GET", "/remote-write", nil), 403, "forbidden")
}

// TestRemoteWriteCap: past the cap, new series are refused and counted, the active ones still
// stored, and the cap is per source.
func TestRemoteWriteCap(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	op := a // the default admin may operate
	one := tokenClient(t, e, op, "read-write")
	r := a.do("POST", "/tokens", map[string]any{"name": "other", "scope": "read-write"})
	e.expect(r, 201, "")
	two := e.client()
	two.token = r.body["value_once"].(string)
	rwSettings(e, a, map[string]any{"remote_write_enabled": true, "remote_write_series_cap": 100})

	if r := one.rwPost(rwBody(t, e, "cap_a", 100)); r.status != 204 {
		t.Fatalf("at the cap: %d %s", r.status, r.raw)
	}
	r2 := one.rwPost(rwBody(t, e, "cap_b", 5))
	if r2.status != 400 || r2.body["code"] != "remote_write_capped" {
		t.Fatalf("past the cap: %d %s", r2.status, r2.raw)
	}
	if n := len(storedSeries(t, e, "cap_b")); n != 0 {
		t.Errorf("%d series past the cap were stored", n)
	}
	// The series already active keep being written.
	e.clock.Advance(15_000_000_000)
	if r := one.rwPost(rwBody(t, e, "cap_a", 100)); r.status != 204 {
		t.Errorf("active series at the cap: %d %s", r.status, r.raw)
	}
	// Another token has its own room.
	if r := two.rwPost(rwBody(t, e, "cap_b", 5)); r.status != 204 {
		t.Errorf("second source: %d %s", r.status, r.raw)
	}
	st := a.do("GET", "/remote-write", nil).body["sources"].([]any)
	if len(st) != 2 {
		t.Fatalf("sources: %v", st)
	}
	for _, s := range st {
		row := s.(map[string]any)
		if row["source"] == "mcp-read-write" && (row["samples_refused"] != float64(5) || row["active_series"] != float64(100)) {
			t.Errorf("capped source: %v", row)
		}
	}
}
