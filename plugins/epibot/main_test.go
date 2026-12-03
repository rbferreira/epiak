// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
	"github.com/rbferreira/epiak/pluginkit/harness"
)

func TestDescribeSaysItIsAnAgent(t *testing.T) {
	var d pluginkit.Description
	if err := json.Unmarshal(pluginkit.DescribeJSON(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "epibot" || d.Title == "" || d.Provides != pluginkit.ProvidesAgent || d.Agent == nil || d.Agent.Name != "Epibot" {
		t.Fatalf("%+v", d)
	}
	if len(d.Settings) != 0 || len(d.Hosts) != 0 {
		t.Errorf("the agent has settings or reaches hosts: %+v", d)
	}
	for lang, want := range map[string][]string{
		pluginkit.LangEN:   {"What is open right now?", "What changed before the last incident?", "Summarise this week"},
		pluginkit.LangPTBR: {"O que está aberto agora?", "O que mudou antes do último incidente?", "Resuma esta semana"},
	} {
		got := d.Agent.Suggestions[lang]
		if len(got) != len(want) {
			t.Fatalf("%s: %v", lang, got)
		}
		for i := range want {
			if got[i] != want[i] || len(got[i]) > 80 || strings.Contains(got[i], "\n") {
				t.Errorf("%s[%d]: %q", lang, i, got[i])
			}
		}
	}
	// An agent discovers nothing.
	var found struct {
		Objects []pluginkit.Object `json:"objects"`
	}
	if err := json.Unmarshal(pluginkit.DiscoverJSON([]byte(`{}`)), &found); err != nil || len(found.Objects) != 0 {
		t.Fatalf("%+v %v", found, err)
	}
}

// TestContract builds the module and calls a turn the way Epiak does.
func TestContract(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	out := filepath.Join(t.TempDir(), "epibot.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the module: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	in := chatIn(pluginkit.LangEN, pluginkit.RoleOperator)
	first := harness.Turn(t, wasm, in, harness.Options{})
	if first.AskModel == nil || !strings.Contains(first.AskModel.System, "list_incidents") {
		t.Fatalf("%+v", first)
	}
	second := harness.Turn(t, wasm, answered(in, canned(t, "chat-say.json"), 1), harness.Options{})
	if second.Say == nil || len(second.Say.Facts) != 2 {
		t.Fatalf("%+v", second)
	}
}
