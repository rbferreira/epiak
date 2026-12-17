// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/rbferreira/epiak/pluginkit"
)

// agentTurnLimit is the time one agent_turn has in Epiak, whatever the plugin's configured
// timeout: a turn is pure computation (spec 109).
const agentTurnLimit = 2 * time.Second

// agentAnswerCap is the largest answer of one turn (epiak.agent/v1).
const agentAnswerCap = 256 << 10

// Turn calls the module's agent_turn once with in, the way Epiak does (the same sandbox, 2 s), and
// returns its answer. It fails the test, saying what is wrong, when the module breaks the agent
// contract: no agent_turn export, a stop, an answer over the cap, or something that is not exactly
// one kind of answer. It is for a plugin author's own tests of a turn.
func Turn(t testing.TB, wasm []byte, in pluginkit.AgentIn, opt Options) pluginkit.AgentOut {
	t.Helper()
	out, problems := RunTurn(context.Background(), wasm, in, opt)
	if len(problems) > 0 {
		var b strings.Builder
		for _, p := range problems {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
		t.Fatalf("the module breaks the agent contract:\n%s", b.String())
	}
	return out
}

// RunTurn is Turn without a test: the answer, and what is wrong with the call.
func RunTurn(ctx context.Context, wasm []byte, in pluginkit.AgentIn, opt Options) (pluginkit.AgentOut, []Problem) {
	var out pluginkit.AgentOut
	rep := &Report{}
	if opt.MemoryMiB == 0 {
		opt.MemoryMiB = 64
	}
	if opt.TimeoutS == 0 {
		opt.TimeoutS = 30
	}
	if opt.HTTPCapMiB == 0 {
		opt.HTTPCapMiB = 4
	}
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).WithMemoryLimitPages(uint32(opt.MemoryMiB)*16))
	defer func() { _ = rt.Close(context.WithoutCancel(ctx)) }()
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return out, []Problem{{Path: "harness", Message: err.Error()}}
	}
	compiled, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		rep.add("module", "this is not a WebAssembly module that can run (build with GOOS=wasip1 GOARCH=wasm -buildmode=c-shared): %v", err)
		return out, rep.Problems
	}
	if !checkShape(rep, compiled) {
		return out, rep.Problems
	}
	if _, ok := compiled.ExportedFunctions()["agent_turn"]; !ok {
		rep.add("exports", "no agent_turn export: a plugin that provides an agent must export it (register Plugin.Agent)")
		return out, rep.Problems
	}
	h := &host{opt: opt, rep: rep, out: &capBuffer{limit: outputCap}}
	hb := rt.NewHostModuleBuilder("epiak")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(h.http),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI64}).Export("http")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(h.log),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, nil).Export("log")
	if _, err := hb.Instantiate(ctx); err != nil {
		return out, []Problem{{Path: "harness", Message: err.Error()}}
	}
	// describe first: it names the hosts an administrator would approve.
	raw, err := h.call(ctx, rt, compiled, "describe", nil)
	if err != nil {
		rep.add("describe", "%v", err)
		return out, rep.Problems
	}
	d, ok := checkDescribe(rep, raw)
	if !ok {
		return out, rep.Problems
	}
	if d.Provides != pluginkit.ProvidesAgent || d.Agent == nil {
		rep.add("describe", "the description does not provide an agent: register both Plugin.Agent and Plugin.AgentInfo, or Epiak refuses the plugin or installs it without its agent")
		return out, rep.Problems
	}
	// A turn has no network in Epiak, whatever hosts are approved for the plugin's other calls.
	h.approved = nil
	b, err := json.Marshal(in)
	if err != nil {
		return out, []Problem{{Path: "agent_turn", Message: fmt.Sprintf("the turn is not JSON: %v", err)}}
	}
	th := *h
	th.opt.TimeoutS = int(agentTurnLimit / time.Second)
	raw, err = th.call(ctx, rt, compiled, "agent_turn", b)
	if err != nil {
		rep.add("agent_turn", "%v", err)
		return out, rep.Problems
	}
	if h.failure != nil {
		rep.add("epiak.http", "%v: Epiak fails the whole call, whatever the plugin answers", h.failure)
		return out, rep.Problems
	}
	if len(raw) > agentAnswerCap {
		rep.add("agent_turn", "the answer is %d bytes; at most %d", len(raw), agentAnswerCap)
		return out, rep.Problems
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		rep.add("agent_turn", "did not answer JSON of the right shape: %v", err)
		return out, rep.Problems
	}
	set := 0
	for _, one := range []bool{out.AskModel != nil, out.Say != nil, out.Consult != nil, out.Run != nil, out.Propose != nil, out.End != nil, out.Study != nil} {
		if one {
			set++
		}
	}
	if set != 1 {
		rep.add("agent_turn", "the answer holds %d kinds of answer; exactly one of ask_model, say, consult, run, propose, end, study", set)
	}
	if out.Study != nil && len(out.Study.Ops) > 40 {
		rep.add("agent_turn", "the study answer holds %d operations; at most 40", len(out.Study.Ops))
	}
	return out, rep.Problems
}
