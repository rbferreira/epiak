// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package i18n

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// proseFields are the JSON names under which Epiak puts text a person may read. A struct field
// with one of these names must say where its words come from, with an `i18n` tag.
var proseFields = []string{"error", "last_error", "reason", "message", "detail", "output", "text", "summary", "description", "warnings", "errors", "slow_errors"}

// proseKinds are the values of the `i18n` tag:
//
//	coded       stored or sent as "@code|param|…" (see Coded) and worded by the API in the reader's
//	            language; a new field of this kind also gets a "<name>_code" beside it
//	translated  built from the catalogs in the reader's language before it leaves the server
//	code        a stable code the UI turns into words with its own catalog
//	external    text from outside Epiak (a command's output, an upstream error body, a model's answer):
//	            it stays as it is, and the sentence around it is translated
//	data        structured values, not a sentence
var proseKinds = []string{"coded", "translated", "code", "external", "data"}

// wire are the fields of structs that are not what Epiak shows a person: the bodies of the services
// it calls and the protocols it speaks. Keyed by "file:json name", with the reason.
var wire = map[string]string{
	"internal/agentproto/agentproto.go:message": "the refusal body on the agent routes: the server sends only the code, and agents are machines",
	"internal/ai/client.go:error":               "the AI provider's error body, read",
	"internal/mcp/server.go:error":              "a JSON-RPC error object for a machine client, whose protocol is English",
	"internal/ai/client.go:message":             "the AI provider's answer, read",
	"internal/promapi/promapi.go:error":         "the Prometheus HTTP API's error shape, which clients of that API expect in English",
	"internal/promapi/promapi.go:warnings":      "the Prometheus HTTP API's warnings, same shape",
	"internal/mcp/server.go:message":            "a JSON-RPC error for a machine client, whose protocol is English",
	"internal/mcp/tools.go:error":               "the Prometheus HTTP API's error, read",
	"internal/mcp/tools.go:message":             "a JSON-RPC error for a machine client, whose protocol is English",
	"internal/notify/poll.go:message":           "Telegram's update, read",
	"internal/notify/senders.go:description":    "Telegram's answer, read",
}

// TestProseFieldsSayWhereTheirWordsComeFrom is the guard of the decision that Epiak is bilingual:
// a field that carries prose to a person cannot be added without saying how it is translated.
// It reads the sources, so a new field of an API struct fails here and not in front of a user.
//
// Its limits: it sees only struct fields whose JSON name is in proseFields (a sentence under
// another name, or inside a map or a plain string, passes); it trusts the tag (it proves the author
// chose, not that the API then translates; the tests of each package prove that); and it cannot
// tell a struct that reaches an API from one that does not, so a struct decoded from a third
// party's JSON needs an entry in wire.
func TestProseFieldsSayWhereTheirWordsComeFrom(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				st, ok := n.(*ast.StructType)
				if !ok {
					return true
				}
				for _, f := range st.Fields.List {
					if f.Tag == nil {
						continue
					}
					tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`"))
					name, _, _ := strings.Cut(tag.Get("json"), ",")
					if !slices.Contains(proseFields, name) {
						continue
					}
					at := fset.Position(f.Pos()).String()
					if kind, has := tag.Lookup("i18n"); has {
						if !slices.Contains(proseKinds, kind) {
							t.Errorf("%s: i18n:%q is not one of %v", at, kind, proseKinds)
						}
						continue
					}
					if _, ok := wire[rel+":"+name]; ok {
						continue
					}
					t.Errorf("%s: the field %q may carry text a person reads: add `i18n:\"coded|translated|code|external|data\"` "+
						"(see proseKinds in this file) or, if it is the body of a service Epiak calls, an entry in wire", at, name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// An entry of wire for a field that no longer exists would hide a future one.
	for key := range wire {
		file, name, _ := strings.Cut(key, ":")
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil || !strings.Contains(string(src), `json:"`+name) {
			t.Errorf("wire entry %q matches nothing", key)
		}
	}
}

// TestAuditActionsHaveLabels: the audit log shows each action in words; a new action without its
// label in the UI catalog would show as a bare code to people who read pt-BR.
func TestAuditActionsHaveLabels(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "web", "app", "src", "locales", "en.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ui map[string]string
	if err := json.Unmarshal(raw, &ui); err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?:\brecord\(|\bwriteKnowledge\(|Action:\s*)([^\n]*)`)
	lit := regexp.MustCompile(`"([a-z_]+(?:\.[a-z_]+)+)"`)
	assigned := regexp.MustCompile(`\baction\s*(?::=|=)\s*"([a-z_]+(?:\.[a-z_]+)+)"`)
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var actions []string
			for _, m := range call.FindAllStringSubmatch(string(src), -1) {
				for _, l := range lit.FindAllStringSubmatch(m[1], 1) {
					actions = append(actions, l[1])
				}
			}
			for _, m := range assigned.FindAllStringSubmatch(string(src), -1) {
				actions = append(actions, m[1])
			}
			for _, a := range actions {
				if _, ok := ui["audit.action."+a]; !ok {
					t.Errorf("%s records the action %q: add audit.action.%s to web/app/src/locales (en and pt-BR)", filepath.ToSlash(path), a, a)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
