// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const goodDescribe = `{"abi":"epiak.plugin/v1","name":"example","version":"1.2.0","title":"Example",
 "settings":[{"key":"url","type":"url","label":"URL","required":true},{"key":"token","type":"secret","label":"Token","required":true}],
 "hosts":["url"]}`

func TestParseDescribe(t *testing.T) {
	d, err := ParseDescribe([]byte(goodDescribe))
	if err != nil || d.Name != "example" || len(d.Settings) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	patch := func(old, new string) []byte { return []byte(strings.Replace(goodDescribe, old, new, 1)) }
	cases := []struct {
		name, code, has string
		in              []byte
	}{
		{"wrong abi", CodeWrongABI, "epiak.plugin/v2", patch("epiak.plugin/v1", "epiak.plugin/v2")},
		{"no abi", CodeWrongABI, `describe.abi is ""`, patch(`"abi":"epiak.plugin/v1",`, "")},
		{"bad name", CodeBadDescribe, "describe.name", patch(`"name":"example"`, `"name":"Example Plugin"`)},
		{"no version", CodeBadDescribe, "describe.version", patch(`"version":"1.2.0"`, `"version":""`)},
		{"bad type", CodeBadDescribe, "settings[0].type", patch(`"type":"url"`, `"type":"uri"`)},
		{"repeated key", CodeBadDescribe, "is repeated", patch(`"key":"token"`, `"key":"url"`)},
		{"host not a setting", CodeBadDescribe, "describe.hosts[0]", patch(`"hosts":["url"]`, `"hosts":["nope"]`)},
		{"host not a url", CodeBadDescribe, "secret setting", patch(`"hosts":["url"]`, `"hosts":["token"]`)},
		{"not json", CodeBadDescribe, "right shape", []byte("<html>")},
		{"plugin error", CodeBadDescribe, "no_describe", []byte(`{"error":{"code":"no_describe","message":"x"}}`)},
	}
	for _, c := range cases {
		_, err := ParseDescribe(c.in)
		var re *RefusedError
		if !errors.As(err, &re) || re.Code != c.code || !strings.Contains(re.Reason, c.has) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestValidateObjects(t *testing.T) {
	ok := []Object{
		{ID: "node/a", Kind: KindNode, Name: "a", State: StateUp, Addresses: []string{"192.0.2.10", "a.example.com"},
			Identifiers: map[string]string{"mac": "00:00:5e:00:53:01", "proxmox.vmid": "100"}},
		{ID: "vm/1", Kind: KindGuest, Name: "web", Parent: "node/a"},
	}
	if p := ValidateObjects(ok); len(p) != 0 {
		t.Fatalf("a valid answer: %v", p)
	}
	bad := []struct {
		name string
		o    Object
		has  string
	}{
		{"no id", Object{Kind: KindNode, Name: "a"}, "objects[0].id"},
		{"bad kind", Object{ID: "a", Kind: "vm", Name: "a"}, `kind "vm"`},
		{"no name", Object{ID: "a", Kind: KindNode}, "objects[0].name"},
		{"bad state", Object{ID: "a", Kind: KindNode, Name: "a", State: "running"}, `state "running"`},
		{"bad address", Object{ID: "a", Kind: KindNode, Name: "a", Addresses: []string{"not an address"}}, "addresses[0]"},
		{"bad identifier", Object{ID: "a", Kind: KindNode, Name: "a", Identifiers: map[string]string{"vmid": "1"}}, `key "vmid"`},
		{"bad vlan", Object{ID: "a", Kind: KindDevice, Name: "a", VLAN: 5000}, "vlan"},
	}
	for _, c := range bad {
		p := ValidateObjects([]Object{c.o})
		if len(p) == 0 || !strings.Contains(strings.Join(p, ";"), c.has) {
			t.Errorf("%s: %v", c.name, p)
		}
	}
	if p := ValidateObjects([]Object{ok[0], ok[0]}); len(p) != 1 || !strings.Contains(p[0], "repeated") {
		t.Errorf("a repeated id: %v", p)
	}
	if p := ParentProblems([]Object{{ID: "a", Kind: KindGuest, Name: "a", Parent: "gone"}}); len(p) != 1 {
		t.Errorf("an unresolvable parent: %v", p)
	}
}

func TestParseObjects(t *testing.T) {
	objs, err := ParseObjects([]byte(`{"objects":[{"id":"a","kind":"node","name":"a"}]}`))
	if err != nil || len(objs) != 1 || objs[0].State != StateUnknown {
		t.Fatalf("a missing state is unknown: %+v %v", objs, err)
	}
	if objs, err = ParseObjects([]byte(`{"objects":null}`)); err != nil || objs == nil || len(objs) != 0 {
		t.Fatalf("no objects: %#v %v", objs, err)
	}
	var ce *CallError
	if _, err = ParseObjects([]byte(`{"error":{"code":"unauthorized","message":"no"}}`)); !errors.As(err, &ce) || ce.Code != "unauthorized" {
		t.Fatalf("a reported error: %v", err)
	}
	if _, err = ParseObjects([]byte(`{"objects":[{"id":"a","kind":"vm","name":"a"}]}`)); !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("a bad object: %v", err)
	}
	if _, err = ParseObjects([]byte(`oops`)); !errors.Is(err, ErrBadAnswer) {
		t.Fatalf("not JSON: %v", err)
	}
}

// The contract corpus is shared with the kit's harness (pluginkit/testdata/contract), so the two
// implementations of the rules cannot drift: each file holds one answer and the verdict.
func TestContractCorpus(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "pluginkit", "testdata", "contract", "*.json"))
	if err != nil || len(files) < 6 {
		t.Fatalf("the corpus is missing: %v %d", err, len(files))
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Call   string          `json:"call"` // describe or discover
			Valid  bool            `json:"valid"`
			Answer json.RawMessage `json:"answer"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		var problem error
		switch c.Call {
		case "describe":
			_, problem = ParseDescribe(c.Answer)
		case "discover":
			_, problem = ParseObjects(c.Answer)
		default:
			t.Fatalf("%s: call %q", f, c.Call)
		}
		if (problem == nil) != c.Valid {
			t.Errorf("%s: valid=%v, got %v", filepath.Base(f), c.Valid, problem)
		}
	}
}

// The JSON Schema in docs/plugins is part of the public API (Principle III): its enums and limits
// are the ones the code enforces.
func TestSchemaMatchesTheCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "plugins", "epiak.plugin.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Enum  []string `json:"enum"`
				Const string   `json:"const"`
				Items struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("the schema is not JSON: %v", err)
	}
	for _, name := range []string{"error", "describe", "settings", "testAnswer", "object", "discoverAnswer", "httpRequest", "httpAnswer"} {
		if _, ok := schema.Defs[name]; !ok {
			t.Errorf("the schema has no $defs.%s", name)
		}
	}
	if got := schema.Defs["describe"].Properties["abi"].Const; got != ABI {
		t.Errorf("abi const %q, code %q", got, ABI)
	}
	if got := schema.Defs["describe"].Properties["settings"].Items.Properties["type"].Enum; !slices.Equal(got, settingTypes) {
		t.Errorf("setting types: schema %v, code %v", got, settingTypes)
	}
	if got := schema.Defs["object"].Properties["kind"].Enum; !slices.Equal(got, kinds) {
		t.Errorf("kinds: schema %v, code %v", got, kinds)
	}
	if got := schema.Defs["object"].Properties["state"].Enum; !slices.Equal(got, states) {
		t.Errorf("states: schema %v, code %v", got, states)
	}
}
