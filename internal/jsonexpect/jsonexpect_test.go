// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package jsonexpect

import (
	"reflect"
	"strings"
	"testing"
)

func TestParsePath(t *testing.T) {
	k := func(s string) Step { return Step{Key: s} }
	i := func(n int) Step { return Step{Index: n, IsIndex: true} }
	for path, want := range map[string][]Step{
		"status":                       {k("status")},
		"data.items[0].state":          {k("data"), k("items"), i(0), k("state")},
		"[0].id":                       {i(0), k("id")},
		"a[1][2]":                      {k("a"), i(1), i(2)},
		`"build.number"`:               {k("build.number")},
		`meta."a.b".c`:                 {k("meta"), k("a.b"), k("c")},
		`"say \"hi\"".x`:               {k(`say "hi"`), k("x")},
		`"back\\slash"`:                {k(`back\slash`)},
		`"a[0]"`:                       {k("a[0]")},
		"ключ.значение":                {k("ключ"), k("значение")},
		strings.Repeat("a.", 15) + "a": nil, // 16 steps: the most
	} {
		got, err := ParsePath(path)
		if err != nil {
			t.Errorf("%q: %v", path, err)
			continue
		}
		if want != nil && !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", path, got, want)
		}
	}
	for _, bad := range []string{
		"", ".a", "a.", "a..b", "a[", "a[x]", "a[-1]", "a[+1]", "a[]", "a]b", `"open`, `""`, `"a"b`, `a"b"`, `"bad\n"`,
		"a b", "a.[0]", "[0]b", strings.Repeat("a.", 16) + "a", strings.Repeat("a", MaxPathLen+1), "a[9999999]", "\xff",
	} {
		if _, err := ParsePath(bad); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestValidValue(t *testing.T) {
	for _, c := range []struct {
		op, v string
		ok    bool
	}{
		{Exists, "", true}, {Exists, "x", false},
		{Equals, "ok", true}, {Equals, "", false}, {NotEquals, "3", true}, {Contains, "x", true},
		{GreaterThan, "3.5", true}, {LessThan, "-1", true}, {GreaterThan, "many", false}, {LessThan, "NaN", false}, {GreaterThan, "Inf", false},
		{Equals, strings.Repeat("x", MaxValueLen+1), false},
		// What the editor refuses, the server refuses: blank, hex, and a length counted in characters.
		{GreaterThan, "   ", false}, {LessThan, "0x10", false}, {GreaterThan, "1_000", false}, {GreaterThan, "1e1000", true}, {GreaterThan, "1e1001", false}, {GreaterThan, " 2.5 ", true}, {GreaterThan, ".5", true},
		{Equals, strings.Repeat("é", MaxValueLen), true}, {Equals, strings.Repeat("é", MaxValueLen+1), false},
	} {
		if got := ValidValue(c.op, c.v); got != c.ok {
			t.Errorf("%s %q: %v", c.op, c.v, got)
		}
	}
}

func TestJudge(t *testing.T) {
	const doc = `{"status":"ok","ready":true,"n":7,"f":2.50,"nothing":null,"dep":{"db":{"state":"up"}},
		"items":[{"state":"run","tags":["a","b"]},{"state":"stop"}],"build.number":"1.2","long":"` + "xxxxxxxxxx" + `"}`
	p := func(s string) []Step {
		st, err := ParsePath(s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		return st
	}
	for _, c := range []struct {
		name, path, op, value string
		want                  Verdict
		found                 string
	}{
		{"exists", "status", Exists, "", Met, ""},
		{"exists, no op", "status", "", "", Met, ""},
		{"exists null", "nothing", Exists, "", Met, ""},
		{"missing key", "nope", Exists, "", Missing, ""},
		{"missing deep", "dep.cache.state", Equals, "up", Missing, ""},
		{"index out of range", "items[2]", Exists, "", Missing, ""},
		{"key on an array", "items.state", Exists, "", Missing, ""},
		{"index on an object", "dep[0]", Exists, "", Missing, ""},
		{"key through a string", "status.x", Exists, "", Missing, ""},
		{"equals string", "status", Equals, "ok", Met, ""},
		{"equals mismatch", "status", Equals, "bad", Mismatch, "ok"},
		{"equals nested", "dep.db.state", Equals, "up", Met, ""},
		{"equals indexed", "items[1].state", Equals, "stop", Met, ""},
		{"equals number", "n", Equals, "7", Met, ""},
		{"equals number as float", "n", Equals, "7.0", Met, ""},
		{"equals float", "f", Equals, "2.5", Met, ""},
		{"equals number mismatch", "n", Equals, "8", Mismatch, "7"},
		{"number is not text", "n", Equals, "seven", Mismatch, "7"},
		{"equals bool", "ready", Equals, "true", Met, ""},
		{"equals bool mismatch", "ready", Equals, "false", Mismatch, "true"},
		{"equals null", "nothing", Equals, "null", Met, ""},
		{"equals object", "dep.db", Equals, `{ "state": "up" }`, Met, ""},
		{"not equals", "status", NotEquals, "bad", Met, ""},
		{"not equals mismatch", "status", NotEquals, "ok", Mismatch, "ok"},
		{"quoted key", `"build.number"`, Equals, "1.2", Met, ""},
		{"contains string", "status", Contains, "k", Met, ""},
		{"contains string mismatch", "status", Contains, "z", Mismatch, "ok"},
		{"contains element", "items[0].tags", Contains, "b", Met, ""},
		{"contains element mismatch", "items[0].tags", Contains, "c", Mismatch, `["a","b"]`},
		{"contains key", "dep", Contains, "db", Met, ""},
		{"contains on a number", "n", Contains, "7", Mismatch, "7"},
		{"greater", "n", GreaterThan, "6", Met, ""},
		{"greater, equal is not", "n", GreaterThan, "7", Mismatch, "7"},
		{"less", "f", LessThan, "3", Met, ""},
		{"less mismatch", "f", LessThan, "2.5", Mismatch, "2.50"},
		{"greater on a string", "status", GreaterThan, "1", Mismatch, "ok"},
		{"unknown op fails", "status", "like", "x", Mismatch, "ok"},
	} {
		got, found := Judge([]byte(doc), p(c.path), c.op, c.value)
		if got != c.want || found != c.found {
			t.Errorf("%s: %v %q, want %v %q", c.name, got, found, c.want, c.found)
		}
	}
	// A top-level array.
	if v, _ := Judge([]byte(`[{"id":9}]`), p("[0].id"), Equals, "9"); v != Met {
		t.Errorf("top-level array: %v", v)
	}
	// What is found is cut.
	_, found := Judge([]byte(`{"x":"`+strings.Repeat("é", 300)+`"}`), p("x"), Equals, "y")
	if len([]rune(found)) != MaxFoundRune+1 || !strings.HasSuffix(found, "…") {
		t.Errorf("found is %d characters: %q", len([]rune(found)), found)
	}
}

func TestJudgeBodiesThatAreNotJSON(t *testing.T) {
	path, _ := ParsePath("a")
	deep := strings.Repeat("[", MaxDepth+1) + strings.Repeat("]", MaxDepth+1)
	ok := strings.Repeat("[", MaxDepth) + strings.Repeat("]", MaxDepth)
	for name, body := range map[string]string{
		"html": "<html>hi</html>", "empty": "", "truncated": `{"a":`, "two documents": `{"a":1}{"a":2}`, "trailing text": `{"a":1} x`,
		"too deep": deep, "a deep bomb": strings.Repeat("[", 5_000_000), "text": "status: ok",
	} {
		if v, _ := Judge([]byte(body), path, Exists, ""); v != NotJSON {
			t.Errorf("%s: %v, want NotJSON", name, v)
		}
	}
	// At the limit, a document still decodes (and the path is simply not in it).
	if v, _ := Judge([]byte(ok), path, Exists, ""); v != Missing {
		t.Errorf("at the depth limit: %v", v)
	}
	// Brackets inside text do not count as depth.
	text := `{"a":"` + strings.Repeat("[", 500) + `"}`
	if v, _ := Judge([]byte(text), path, Exists, ""); v != Met {
		t.Errorf("brackets in a string: %v", v)
	}
	// Whitespace around the document is fine.
	if v, _ := Judge([]byte("\n {\"a\":1} \n"), path, Exists, ""); v != Met {
		t.Errorf("whitespace: %v", v)
	}
}

// Numbers are compared exactly, above 2^53 and for a value float64 cannot hold; objects by what they
// hold, not by how they were written.
func TestJudgeExactNumbersAndObjects(t *testing.T) {
	path := func(s string) []Step {
		st, err := ParsePath(s)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	for _, c := range []struct {
		name, body, path, op, value string
		want                        Verdict
	}{
		{"big integer differs by one", `{"id":9007199254740993}`, "id", Equals, "9007199254740992", Mismatch},
		{"big integer equals itself", `{"id":9007199254740993}`, "id", Equals, "9007199254740993", Met},
		{"big integer is greater by one", `{"id":9007199254740993}`, "id", GreaterThan, "9007199254740992", Met},
		{"big integer is not less", `{"id":9007199254740993}`, "id", LessThan, "9007199254740992", Mismatch},
		{"huge exponent compares", `{"n":1e400}`, "n", GreaterThan, "1e399", Met},
		{"an exponent past the bound never matches", `{"n":1e5000}`, "n", GreaterThan, "1", Mismatch},
		{"2.50 is 2.5", `{"n":2.50}`, "n", Equals, "2.5", Met},
		{"object, other key order", `{"o":{"a":1,"b":2}}`, "o", Equals, `{"b":2,"a":1}`, Met},
		{"object, same number written differently", `{"o":{"n":2.50}}`, "o", Equals, `{"n":2.5}`, Met},
		{"object, one value differs", `{"o":{"a":1,"b":2}}`, "o", Equals, `{"a":1,"b":3}`, Mismatch},
		{"object, an extra key", `{"o":{"a":1}}`, "o", Equals, `{"a":1,"b":2}`, Mismatch},
		{"array order matters", `{"o":[1,2]}`, "o", Equals, `[2,1]`, Mismatch},
		{"text that is not JSON never equals an array", `{"o":[1]}`, "o", Equals, `[1`, Mismatch},
		{"not equals on an object", `{"o":{"a":1}}`, "o", NotEquals, `{"a":2}`, Met},
	} {
		if got, _ := Judge([]byte(c.body), path(c.path), c.op, c.value); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	long := strings.Repeat("é", MaxPathLen)
	if _, err := ParsePath(long); err != nil {
		t.Errorf("a path of %d characters: %v", MaxPathLen, err)
	}
	if _, err := ParsePath(long + "é"); err == nil {
		t.Error("a path past the limit parsed")
	}
}
