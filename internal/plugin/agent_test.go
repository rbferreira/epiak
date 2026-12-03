// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

func talker(t *testing.T) []byte { return build(t, "testdata/talker") }

func turnIn(text string) agentapi.In {
	return agentapi.In{
		V: agentapi.Version, Place: agentapi.PlaceChat, Lang: agentapi.LangEN,
		Person:  agentapi.Person{Name: "someone", Role: agentapi.RoleOperator},
		Allowed: agentapi.Allowed{StepsLeft: 9},
		History: []agentapi.Turn{{Role: agentapi.TurnPerson, Text: text}},
	}
}

func agentTurn(t *testing.T, m *Module, text string) (agentapi.Out, error) {
	t.Helper()
	b, err := turnIn(text).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := m.AgentTurn(context.Background(), b)
	if err != nil {
		return agentapi.Out{}, err
	}
	return agentapi.ParseOut(raw)
}

// TestAgentTurnHasNoNetwork: a turn carries a person's conversation, so it runs with no approved
// host: a request from inside it is refused before anything leaves.
func TestAgentTurnHasNoNetwork(t *testing.T) {
	m := load(t, talker(t), DefaultLimits())
	out, err := agentTurn(t, m, "fetch")
	if err == nil && (out.Say == nil || !strings.HasPrefix(out.Say.Text, "refused: ")) {
		t.Fatalf("a turn reached the network: %+v", out)
	}
}

// TestAgentTurnRoundTrip: each kind of answer the contract has, and the second call of a step
// with the model's reply.
func TestAgentTurnRoundTrip(t *testing.T) {
	wasm := talker(t)
	d, err := Inspect(context.Background(), wasm, quiet())
	if err != nil || d.Provides != ProvidesAgent || d.Agent == nil || d.Agent.Name != "Talker" || len(d.Agent.Suggestions[agentapi.LangEN]) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	m := load(t, wasm, DefaultLimits())
	for text, check := range map[string]func(agentapi.Out) bool{
		"hello":         func(o agentapi.Out) bool { return o.Say != nil && o.Say.Text == "echo: hello" },
		"ask the model": func(o agentapi.Out) bool { return o.AskModel != nil && o.AskModel.User == "ask the model" },
		"consult":       func(o agentapi.Out) bool { return o.Consult != nil && o.Consult.Tool == "incidents" },
		"run":           func(o agentapi.Out) bool { return o.Run != nil && o.Run.Host == "web1" && o.Run.Command == "df -h" },
		"propose":       func(o agentapi.Out) bool { return o.Propose != nil && len(o.Propose.Commands) == 1 },
		"end":           func(o agentapi.Out) bool { return o.End != nil && o.End.Reason == "nothing more to do" },
	} {
		out, err := agentTurn(t, m, text)
		if err != nil || !check(out) {
			t.Errorf("%q: %+v %v", text, out, err)
		}
	}
	in := turnIn("ask the model")
	in.Model = &agentapi.ModelReply{Text: "the disk is full"}
	b, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := m.AgentTurn(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	out, err := agentapi.ParseOut(raw)
	if err != nil || out.Say == nil || out.Say.Text != "the disk is full" {
		t.Fatalf("the model's reply: %+v %v", out, err)
	}
}

// TestParseDescribeAgent: provides and the agent block stand or fall together, and the block
// holds to agentapi's limits.
func TestParseDescribeAgent(t *testing.T) {
	base := `{"abi":"epiak.plugin/v1","name":"example","version":"1","title":"Example","settings":[],"hosts":[]`
	block := `"agent":{"name":"Epibot","suggestions":{"en":["Check the web1 alert"]}}`
	d, err := ParseDescribe([]byte(base + `,"provides":"agent",` + block + `}`))
	if err != nil || d.Provides != ProvidesAgent || d.Agent == nil || d.Agent.Name != "Epibot" {
		t.Fatalf("%+v %v", d, err)
	}
	for _, c := range []struct{ name, tail, has string }{
		{"provides other than agent", `,"provides":"sign_in",` + block + `}`, "describe.provides"},
		{"agent without a block", `,"provides":"agent"}`, "no agent block"},
		{"a name that fails validation", `,"provides":"agent","agent":{"name":"2bot","suggestions":{}}}`, "describe.agent"},
		{"a language Epiak does not speak", `,"provides":"agent","agent":{"name":"Epibot","suggestions":{"fr":["Bonjour"]}}}`, "describe.agent"},
		{"a block without provides", `,` + block + `}`, "agent block"},
	} {
		_, err := ParseDescribe([]byte(base + c.tail))
		var re *RefusedError
		if !errors.As(err, &re) || re.Code != CodeBadAgent || !strings.Contains(re.Reason, c.has) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestAgentClaimWithoutExportIsRefused: a module that says provides "agent" must export
// agent_turn; the export without the word is harmless and left alone.
func TestAgentClaimWithoutExportIsRefused(t *testing.T) {
	_, err := Inspect(context.Background(), build(t, "testdata/agentnoexport"), quiet())
	var re *RefusedError
	if !errors.As(err, &re) || re.Code != CodeBadAgent || !strings.Contains(re.Reason, "agent_turn") {
		t.Fatalf("%v", err)
	}
}

// TestAgentTurnTimeLimit: a turn has 2 seconds whatever the plugin's configured timeout, and the
// module goes on afterwards.
func TestAgentTurnTimeLimit(t *testing.T) {
	m := load(t, talker(t), DefaultLimits()) // 30 s configured
	start := time.Now()
	_, err := agentTurn(t, m, "sleep")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("a turn that sleeps past the limit: %v", err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("stopped after %v; a turn has 2 s", d)
	}
	if out, err := agentTurn(t, m, "hello"); err != nil || out.Say == nil {
		t.Fatalf("after the stop: %+v %v", out, err)
	}
	// A sleep ends with the turn too: it does not hold the call for as long as the plugin asked.
	start = time.Now()
	if _, err := agentTurn(t, m, "nap"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("a turn that naps for a minute: %v", err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("a nap held the turn for %v; a turn has 2 s", d)
	}
	// A configured timeout shorter than 2 s does not shorten a turn: the limit is the turn's own.
	lim := DefaultLimits()
	lim.TimeoutS = 1
	m2 := load(t, talker(t), lim)
	start = time.Now()
	if _, err := agentTurn(t, m2, "sleep"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("a turn with a 1 s configured timeout: %v", err)
	}
	if d := time.Since(start); d < 1500*time.Millisecond || d > 8*time.Second {
		t.Fatalf("stopped after %v; a turn has its own 2 s whatever the configured timeout", d)
	}
}

// TestAgentAnswerTooLarge: an answer over agentapi.MaxOutBytes is refused with an error a caller
// can test.
func TestAgentAnswerTooLarge(t *testing.T) {
	m := load(t, talker(t), DefaultLimits())
	_, err := agentTurn(t, m, "big")
	if !errors.Is(err, ErrAgentAnswerTooLarge) {
		t.Fatalf("%v", err)
	}
}

// TestManagerAgentFindsTheActiveOne: the agent is the active plugin that provides one, and only
// that; a second agent plugin cannot be turned on while the first is.
func TestManagerAgentFindsTheActiveOne(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	s := NewStore(database, clk, sealer, filepath.Join(dir, "plugins"), quiet())
	wasm := talker(t)
	if _, err := s.Install(ctx, wasm, nil, "talker", SourceUpload); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload); err != nil {
		t.Fatal(err)
	}
	m := NewManager(s, clk, quiet(), Hooks{})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	activate := func(name string) Config {
		t.Helper()
		c, err := s.Get(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		c.Acknowledged, c.Active = true, true
		c, err = s.Update(ctx, c, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Reload(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}

	if _, ok := m.Agent(ctx); ok {
		t.Fatal("no plugin is active")
	}
	activate("behave")
	if _, ok := m.Agent(ctx); ok {
		t.Fatal("a discovery plugin is not an agent; the agent plugin is not active")
	}

	first := activate("talker")
	a, ok := m.Agent(ctx)
	if !ok || a.Name() != "Talker" {
		t.Fatalf("%v %v", a, ok)
	}
	if got := a.Suggestions(agentapi.LangPTBR); len(got) != 2 || got[0] != "Veja o alerta de web1" {
		t.Fatalf("pt-BR: %v", got)
	}
	if got := a.Suggestions("fr"); len(got) != 2 || got[0] != "Check the web1 alert" {
		t.Fatalf("a language with no list falls back to English: %v", got)
	}
	out, err := a.Turn(ctx, turnIn("hello"))
	if err != nil || out.Say == nil || out.Say.Text != "echo: hello" {
		t.Fatalf("a turn through the manager: %+v %v", out, err)
	}

	// A second agent plugin cannot be turned on; the refusal names the one that is on.
	if _, err := s.Install(ctx, wasm, nil, "talker2", SourceUpload); err != nil {
		t.Fatal(err)
	}
	c2, err := s.Get(ctx, "talker2")
	if err != nil {
		t.Fatal(err)
	}
	c2.Acknowledged, c2.Active = true, true
	_, err = s.Update(ctx, c2, nil)
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Code != "agent_already_on" || fe.Params["name"] != "talker" {
		t.Fatalf("a second agent plugin: %v", err)
	}
	// Turning the first off lets the second on, and the manager follows.
	first.Active = false
	if _, err := s.Update(ctx, first, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, c2, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Agent(ctx); !ok {
		t.Fatal("the second agent plugin is active")
	}
	// A handle kept from before the first was turned off answers that it is no longer on; nothing is
	// compiled for it again.
	if _, err := a.Turn(ctx, turnIn("hello")); !errors.Is(err, ErrStopped) {
		t.Fatalf("a turn through a plugin that was turned off: %v", err)
	}
	if st := m.Status("talker"); st.Health != "unknown" {
		t.Fatalf("the first agent plugin still runs: %+v", st)
	}
}

// TestSchemaCarriesTheAgentBlock: the schema's provides and agent limits are the ones the code
// enforces.
func TestSchemaCarriesTheAgentBlock(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "plugins", "epiak.plugin.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	var describe struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema.Defs["describe"], &describe); err != nil {
		t.Fatal(err)
	}
	var provides struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(describe.Properties["provides"], &provides); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(provides.Enum, []string{ProvidesAgent}) {
		t.Errorf("provides enum %v", provides.Enum)
	}
	var agent struct {
		Properties struct {
			Name struct {
				MaxLength int `json:"maxLength"`
			} `json:"name"`
			Suggestions struct {
				AdditionalProperties struct {
					MaxItems int `json:"maxItems"`
					Items    struct {
						MaxLength int `json:"maxLength"`
					} `json:"items"`
				} `json:"additionalProperties"`
			} `json:"suggestions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema.Defs["agent"], &agent); err != nil {
		t.Fatal(err)
	}
	if agent.Properties.Name.MaxLength != agentapi.MaxAgentName ||
		agent.Properties.Suggestions.AdditionalProperties.MaxItems != agentapi.MaxSuggestions ||
		agent.Properties.Suggestions.AdditionalProperties.Items.MaxLength != agentapi.MaxSuggestionLen {
		t.Errorf("the agent block's limits are not the code's: %+v", agent)
	}
}
