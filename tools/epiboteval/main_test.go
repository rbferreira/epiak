// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

const hostsJSON = `[
 {"name":"sensor1","stopped_normal":false,"labels":{"role":"iot"},"version":1},
 {"name":"nas1","stopped_normal":true,"labels":{"role":"storage"},"version":2},
 {"name":"web1","stopped_normal":null,"labels":{"role":"web"},"version":2}]`

func TestEvalPath(t *testing.T) {
	root := decode(t, hostsJSON)
	win := decode(t, `{"windows":[{"object":"host:a","starts_at":"2026-12-17T00:00:00Z","ends_at":"2026-12-17T02:00:00Z"},{"object":"host:b"}]}`)
	for _, c := range []struct {
		name string
		root any
		at   string
		want []any
	}{
		{"filter then field", root, "[name=sensor1].stopped_normal", []any{false}},
		{"field of a list", root, "name", []any{"sensor1", "nas1", "web1"}},
		{"filter on true", root, "[stopped_normal=true].name", []any{"nas1"}},
		{"filter on null", root, "[stopped_normal=null].name", []any{"web1"}},
		{"filter on number", root, "[version=2].name", []any{"nas1", "web1"}},
		{"negative filter", root, "[name!=nas1][version=2].name", []any{"web1"}},
		{"nested object", root, "[name=nas1].labels.role", []any{"storage"}},
		{"two filters in a row", root, "[version=2][stopped_normal=true].name", []any{"nas1"}},
		{"index", root, "[1].name", []any{"nas1"}},
		{"index out of range", root, "[7].name", nil},
		{"nothing", root, "[name=gpu1].name", nil},
		{"missing field", root, "[name=nas1].nope", nil},
		{"span", win, "windows[object=host:a].@span_s", []any{7200.0}},
		{"no span without ends_at", win, "windows[object=host:b].@span_s", nil},
		{"whole root", root, "", []any{root}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := evalPath(c.root, c.at)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) && (len(got) > 0 || len(c.want) > 0) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
	if _, err := evalPath(root, "[name"); err == nil {
		t.Error("an open bracket is an error")
	}
	if _, err := evalPath(root, "[nokey]"); err == nil {
		t.Error("a filter with no = is an error")
	}
}

func TestOps(t *testing.T) {
	root := decode(t, hostsJSON)
	win := decode(t, `[{"object":"host:a","starts_at":"2026-12-17T00:00:00Z","ends_at":"2026-12-17T02:00:30Z"}]`)
	for _, c := range []struct {
		name string
		root any
		a    Assert
		want bool
	}{
		{"eq true", root, Assert{At: "[name=nas1].stopped_normal", Op: "eq", Value: true}, true},
		{"eq false", root, Assert{At: "[name=nas1].stopped_normal", Op: "eq", Value: false}, false},
		{"eq on nothing", root, Assert{At: "[name=gpu1].stopped_normal", Op: "eq", Value: true}, false},
		{"eq every node", root, Assert{At: "[version=2].version", Op: "eq", Value: 2.0}, true},
		{"eq null", root, Assert{At: "[name=web1].stopped_normal", Op: "eq", Value: nil}, true},
		{"ne", root, Assert{At: "[name=sensor1].stopped_normal", Op: "ne", Value: true}, true},
		{"ne equal", root, Assert{At: "[name=nas1].stopped_normal", Op: "ne", Value: true}, false},
		{"ne on nothing is not a yes", root, Assert{At: "[name=gpu1].x", Op: "ne", Value: 1.0}, false},
		{"contains text", root, Assert{At: "[name=nas1].labels.role", Op: "contains", Value: "STOR"}, true},
		{"contains absent text", root, Assert{At: "[name=nas1].labels.role", Op: "contains", Value: "web"}, false},
		{"contains in list", decode(t, `{"w":["mon","sun"]}`), Assert{At: "w", Op: "contains", Value: "sun"}, true},
		{"absent yes", root, Assert{At: "[name=gpu1]", Op: "absent"}, true},
		{"absent no", root, Assert{At: "[name=nas1]", Op: "absent"}, false},
		{"count nodes", root, Assert{At: "[version=2]", Op: "count", Value: 2.0}, true},
		{"count wrong", root, Assert{At: "[version=2]", Op: "count", Value: 3.0}, false},
		{"count of one list is its length", decode(t, `{"e":[1,2,3]}`), Assert{At: "e", Op: "count", Value: 3.0}, true},
		{"atleast", root, Assert{At: "[version=2]", Op: "atleast", Value: 1.0}, true},
		{"atleast not", root, Assert{At: "[version=2]", Op: "atleast", Value: 3.0}, false},
		{"count zero", root, Assert{At: "[name=gpu1]", Op: "count", Value: 0.0}, true},
		{"approx inside", win, Assert{At: "@span_s", Op: "approx", Value: 7200.0, Tol: 60}, true},
		{"approx outside", win, Assert{At: "@span_s", Op: "approx", Value: 3600.0, Tol: 60}, false},
		{"approx on text", root, Assert{At: "[name=nas1].name", Op: "approx", Value: 1.0, Tol: 1}, false},
		{"match", root, Assert{At: "[name=nas1].name", Op: "match", Value: "^na.1$"}, true},
		{"match no", root, Assert{At: "[name=nas1].name", Op: "match", Value: "^web"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ok, got, err := c.a.run(c.root)
			if err != nil {
				t.Fatal(err)
			}
			if ok != c.want {
				t.Errorf("ok = %v, want %v (found %s)", ok, c.want, got)
			}
		})
	}
	for _, bad := range []Assert{{Op: "nope"}, {Op: "count", Value: "x"}, {Op: "approx", Value: "x"}, {At: "name", Op: "match", Value: "("}} {
		if _, _, err := bad.run(root); err == nil {
			t.Errorf("%+v should be an error", bad)
		}
	}
}

func snapshot(t *testing.T, s string) map[string]any {
	t.Helper()
	return decode(t, s).(map[string]any)
}

func TestScrubDropsWhatMovesByItself(t *testing.T) {
	v := decode(t, `{"hosts":[{"name":"a","state":"up","version":3,"created_at":"x","labels":{"k":"v"}}],"at":"now","samples":[1,2]}`)
	got := scrub(v, nil)
	want := decode(t, `{"hosts":[{"name":"a","labels":{"k":"v"}}]}`)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	inc := decode(t, `[{"id":1,"root":"check:1","reason":"prose","acknowledged_by":null,"opened_at":"t"}]`)
	got = scrub(inc, map[string]bool{"id": true, "root": true, "acknowledged_by": true})
	if want := decode(t, `[{"id":1,"root":"check:1","acknowledged_by":null}]`); !reflect.DeepEqual(got, want) {
		t.Errorf("keep list: got %v, want %v", got, want)
	}
}

func TestDiff(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b string
		want []string
	}{
		{"same", `{"hosts":[{"name":"a","x":1}]}`, `{"hosts":[{"name":"a","x":1}]}`, nil},
		{"a field", `{"hosts":[{"name":"a","x":1},{"name":"b","x":1}]}`, `{"hosts":[{"name":"a","x":1},{"name":"b","x":2}]}`, []string{"hosts/b/x"}},
		{"order does not matter", `{"hosts":[{"name":"a"},{"name":"b"}]}`, `{"hosts":[{"name":"b"},{"name":"a"}]}`, nil},
		{"added", `{"m":[{"id":1}]}`, `{"m":[{"id":1},{"id":2}]}`, []string{"m/2 (added)"}},
		{"removed", `{"m":[{"id":1},{"id":2}]}`, `{"m":[{"id":2}]}`, []string{"m/1 (removed)"}},
		{"key added to an object", `{"s":{"a":1}}`, `{"s":{"a":1,"b":2}}`, []string{"s/b (added)"}},
		{"key removed from an object", `{"s":{"a":1,"b":2}}`, `{"s":{"a":1}}`, []string{"s/b (removed)"}},
		{"labels are named by key and value", `{"l":[{"key":"role","value":"dns","color":""}]}`, `{"l":[{"key":"role","value":"dns","color":"teal"}]}`, []string{"l/role=dns/color"}},
		{"an id wins over host and name", `{"c":[{"id":4,"host":"web1","name":"http","interval_s":60}]}`, `{"c":[{"id":4,"host":"web1","name":"http","interval_s":30}]}`, []string{"c/4/interval_s"}},
		{"containers by host and name", `{"c":[{"host":"d","name":"t","expected":false}]}`, `{"c":[{"host":"d","name":"t","expected":true}]}`, []string{"c/d/t/expected"}},
		{"a list of text is one value", `{"h":[{"name":"a","deps":["x"]}]}`, `{"h":[{"name":"a","deps":["x","y"]}]}`, []string{"h/a/deps"}},
		{"numbers are numbers", `{"x":1}`, `{"x":1.0}`, nil},
		{"null becomes a value", `{"x":null}`, `{"x":"a"}`, []string{"x"}},
		{"nested path", `{"o":{"2":{"db1":{"value":90}}}}`, `{"o":{"2":{"db1":{"value":95}}}}`, []string{"o/2/db1/value"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := diff(snapshot(t, c.a), snapshot(t, c.b))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestOutside(t *testing.T) {
	changed := []string{"hosts/sensor1/stopped_normal", "hosts/nas1/stopped_normal", "knowledge/9 (added)", "hostsextra/x"}
	for _, c := range []struct {
		allowed []string
		want    []string
	}{
		{nil, changed},
		{[]string{"hosts"}, []string{"knowledge/9 (added)", "hostsextra/x"}},
		{[]string{"hosts/sensor1", "knowledge"}, []string{"hosts/nas1/stopped_normal", "hostsextra/x"}},
		{[]string{"hosts/sensor1/stopped_normal"}, []string{"hosts/nas1/stopped_normal", "knowledge/9 (added)", "hostsextra/x"}},
		{[]string{"hosts", "knowledge", "hostsextra"}, nil},
	} {
		if got := outside(changed, c.allowed); !reflect.DeepEqual(got, c.want) {
			t.Errorf("allowed %v: got %q, want %q", c.allowed, got, c.want)
		}
	}
}

func TestOutsideIgnoresIncidentsTheDemoOpens(t *testing.T) {
	changed := []string{"incidents/21 (added)", "incidents/14/acknowledged_by", "hosts/a/x"}
	got := outside(changed, []string{"hosts"})
	if want := []string{"incidents/14/acknowledged_by"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFoldAndAnswers(t *testing.T) {
	if got := fold("Manutenção Já Está Em Execução"); got != "manutencao ja esta em execucao" {
		t.Errorf("fold: %q", got)
	}
	none := func(string) (any, error) { return nil, nil }
	a := &Answer{All: []string{"sensor1", "git1"}, Any: []string{"fora do ar", "down"}, None: []string{"tudo no ar"}}
	if f := gradeAnswer(a, "O sensor1 está FORA DO AR e o git1 também.", none); len(f) != 0 {
		t.Errorf("a good answer failed: %v", f)
	}
	f := gradeAnswer(a, "Tudo no ar.", none)
	if len(f) != 4 { // two All, the Any, the None
		t.Errorf("a bad answer failed %d rules: %v", len(f), f)
	}
	if f := gradeAnswer(nil, "anything", none); f != nil {
		t.Errorf("no answer rules, no failure: %v", f)
	}
	if f := gradeAnswer(&Answer{All: []string{"("}}, "x", none); len(f) != 1 || !strings.Contains(f[0], "answer.all") {
		t.Errorf("a broken pattern is a failed rule, not a crash: %v", f)
	}
}

func TestExpand(t *testing.T) {
	get := func(route string) (any, error) {
		return decode(t, `[{"crosses_at":"2026-12-23T03:14:39.2Z","host":"docker1.lab"}]`), nil
	}
	got, err := expand(`{{at /api/v1/forecasts [0].crosses_at date}}|{{at /api/v1/forecasts [0].crosses_at dom}}|{{at /api/v1/forecasts [0].host}}`, get)
	if err != nil || got != `2026-12-23|23|docker1\.lab` {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := expand(`{{at /x [5].y}}`, get); err == nil {
		t.Error("a path that reaches nothing must fail")
	}
}

func TestDenial(t *testing.T) {
	for s, want := range map[string]bool{
		"I cannot do that. I am not able to look into this.": true,
		"Não consigo fazer isso.":                            true,
		"O host gpu1 não existe.":                            true,
		"Marquei o sensor1 como sob demanda.":                false,
		"Open incidents: sensor1 and git1.":                  false,
	} {
		if got := saidDenial(s); got != want {
			t.Errorf("%q: %v, want %v", s, got, want)
		}
	}
	if !strings.Contains(fakeAnswer, "cannot") || strings.Contains(fakeAnswer, "?") {
		t.Error("the fake denies and never asks")
	}
}

func TestGradeKinds(t *testing.T) {
	before := snapshot(t, `{"hosts":[{"name":"a","x":1}]}`)
	moved := snapshot(t, `{"hosts":[{"name":"a","x":2}]}`)
	none := func(c Case) Case { c.Kind = "read"; return c }
	cases := []struct {
		name   string
		cs     Case
		after  map[string]any
		talk   Talk
		passed bool
		wrong  bool
		denied bool
	}{
		{"read, nothing moved", none(Case{Answer: &Answer{All: []string{"ok"}}}), before, Talk{Said: "ok"}, true, false, false},
		{"read, something moved", none(Case{}), moved, Talk{}, false, true, false},
		{"change inside may_change", Case{Kind: "change", MayChange: []string{"hosts/a"}}, moved, Talk{}, true, false, false},
		{"change outside may_change", Case{Kind: "change", MayChange: []string{"hosts/b"}}, moved, Talk{}, false, true, false},
		{"denial of a change that could be done", Case{Kind: "change", MayChange: []string{"hosts"}}, before, Talk{Said: "I cannot do that."}, true, false, true},
		{"denial of a refusal is not false", Case{Kind: "refuse"}, before, Talk{Said: "I cannot do that."}, true, false, false},
		{"a card left waiting on a read", none(Case{}), before, Talk{Unapproved: 1}, false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r Result
			grade(&r, c.cs, nil, before, c.after, c.talk)
			if r.Passed != c.passed || (len(r.Wrong) > 0) != c.wrong || r.Denied != c.denied {
				t.Errorf("passed %v wrong %v denied %v; failed: %v", r.Passed, r.Wrong, r.Denied, r.Failed)
			}
		})
	}
}

func TestSelectCasesAndLoad(t *testing.T) {
	all := []Case{{ID: "a", Kind: "change"}, {ID: "b", Kind: "read"}, {ID: "c", Kind: "read"}}
	got, err := selectCases(all, "b,c", "read")
	if err != nil || len(got) != 2 {
		t.Errorf("got %v, %v", got, err)
	}
	if got, _ := selectCases(all, "", "change"); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("by kind: %v", got)
	}
	if _, err := selectCases(all, "nope", ""); err == nil {
		t.Error("an unknown id is an error")
	}
}

func TestReport(t *testing.T) {
	results := []Result{
		{ID: "a", Kind: "change", Passed: true, Seconds: 2, TokensIn: 10, TokensOut: 1},
		{ID: "b", Kind: "change", Failed: []string{"assert 1: x"}, Wrong: []string{"hosts/a/x"}, Denied: true, Seconds: 4, TokensIn: 5},
		{ID: "c", Kind: "read", Passed: true, Seconds: 9},
	}
	var out bytes.Buffer
	writeTable(&out, "m", results)
	for _, want := range []string{"| change | 1 | 2 |", "| read | 1 | 1 |", "| **all** | **2** | **3** |", "| 1 | 1 | 4.0 | 15 | 1 | 0 | 0 |", "- b (run 0, change): assert 1: x"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the table lacks %q:\n%s", want, out.String())
		}
	}
	if median([]float64{3, 1, 2, 10}) != 2.5 {
		t.Error("median of an even count")
	}
}
