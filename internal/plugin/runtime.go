// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"github.com/rbferreira/epiak/internal/agentapi"
)

// Limits of one plugin, all changeable by the administrator within the bounds (ADR-0017).
type Limits struct {
	MemoryMiB  int `json:"memory_mib"`   // ceiling of the module's memory
	TimeoutS   int `json:"timeout_s"`    // per call; a call past it is stopped and fails
	IntervalS  int `json:"interval_s"`   // between two discoveries
	HTTPCapMiB int `json:"http_cap_mib"` // largest answer epiak.http returns
}

// DefaultLimits are the limits of a plugin nobody changed.
func DefaultLimits() Limits { return Limits{MemoryMiB: 64, TimeoutS: 30, IntervalS: 60, HTTPCapMiB: 4} }

// Bounds of the limits.
const (
	MinMemoryMiB, MaxMemoryMiB   = 16, 256
	MinTimeoutS, MaxTimeoutS     = 1, 300
	MinIntervalS, MaxIntervalS   = 30, 3600
	MinHTTPCapMiB, MaxHTTPCapMiB = 1, 16
	// outputCap is what one call's stdout, stderr and epiak.log may write (ADR-0017).
	outputCap = 64 << 10
	// maxAnswer bounds what a module may hand back as its own JSON answer.
	maxAnswer = 32 << 20
)

// Check returns the field and the bounds of the first limit out of range, as a message.
func (l Limits) Check() (field string, ok bool) {
	switch {
	case l.MemoryMiB < MinMemoryMiB || l.MemoryMiB > MaxMemoryMiB:
		return "memory_mib", false
	case l.TimeoutS < MinTimeoutS || l.TimeoutS > MaxTimeoutS:
		return "timeout_s", false
	case l.IntervalS < MinIntervalS || l.IntervalS > MaxIntervalS:
		return "interval_s", false
	case l.HTTPCapMiB < MinHTTPCapMiB || l.HTTPCapMiB > MaxHTTPCapMiB:
		return "http_cap_mib", false
	}
	return "", true
}

// Failures of a call, besides what a plugin reports itself (*CallError) or the answer breaking the
// contract (ErrBadAnswer).
var (
	ErrTimeout      = errors.New("plugin: the time limit was reached")
	ErrMemory       = errors.New("plugin: the memory ceiling was reached")
	ErrTooLarge     = errors.New("plugin: an HTTP answer was over the cap")
	ErrCrashed      = errors.New("plugin: the module stopped")
	ErrNoSuchExport = errors.New("plugin: the module has no such export")
	// ErrStopped is a call through a plugin that was turned off or removed meanwhile.
	ErrStopped = errors.New("plugin: the plugin is no longer on")
	// ErrAgentAnswerTooLarge is an agent's answer over agentapi.MaxOutBytes (spec 109).
	ErrAgentAnswerTooLarge = errors.New("plugin: the agent's answer is over the size limit")
)

// agentTurnLimit is the time one agent_turn has, whatever the plugin's configured timeout: a turn
// is pure computation, the model's call is Epiak's (spec 109).
const agentTurnLimit = 2 * time.Second

// Codes of a failed call, for the incident's reason and the Test button.
const (
	FailTimeout  = "plugin_timeout"
	FailMemory   = "plugin_memory"
	FailTooLarge = "plugin_answer_too_large"
	FailCrashed  = "plugin_crashed"
	FailBad      = "plugin_bad_answer"
)

// FailureCode returns a short code for err, and the plugin's own message when it reported one.
func FailureCode(err error) (code, detail string) {
	var ce *CallError
	var re *RefusedError
	switch {
	case errors.As(err, &ce):
		return ce.Code, ce.Message
	case errors.Is(err, ErrTimeout):
		return FailTimeout, ""
	case errors.Is(err, ErrMemory):
		return FailMemory, ""
	case errors.Is(err, ErrTooLarge):
		return FailTooLarge, ""
	case errors.Is(err, ErrBadAnswer):
		return FailBad, err.Error()
	case errors.As(err, &re):
		return re.Code, re.Reason
	}
	return FailCrashed, err.Error()
}

// cache is shared by every runtime: a module is compiled once however many runtimes load it.
var cache = wazero.NewCompilationCache()

// Module is a compiled plugin under its own runtime (and so its own memory ceiling).
type Module struct {
	name     string
	rt       wazero.Runtime
	compiled wazero.CompiledModule
	lim      Limits
	log      *slog.Logger
	hasTest  bool
	hasAgent bool
}

// Env is what one call is allowed: the hosts epiak.http may reach, and the certificate
// fingerprints that pin TLS to them (empty: system roots).
type Env struct {
	Approved     []string
	Fingerprints []string
}

// callState is what the host functions of one call know; it travels in the call's context.
type callState struct {
	name    string
	env     Env
	cap     int64
	out     *capBuffer
	mu      sync.Mutex
	failure error // a violation that fails the call whatever the plugin answers
	refused []string
}

type stateKey struct{}

func (s *callState) fail(err error) {
	s.mu.Lock()
	if s.failure == nil {
		s.failure = err
	}
	s.mu.Unlock()
}

// capBuffer keeps at most limit bytes and says it dropped the rest.
type capBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.limit - c.buf.Len()
	if room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	if len(p) > room {
		c.truncated = true
	}
	return len(p), nil
}

func (c *capBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// Load compiles wasm under a new runtime with the limits lim. The module is checked against the
// contract's shape (exports and imports) but not run; Inspect does that.
func Load(ctx context.Context, name string, wasm []byte, lim Limits, log *slog.Logger) (*Module, error) {
	if field, ok := lim.Check(); !ok {
		return nil, fmt.Errorf("plugin: limit %s is out of range", field)
	}
	if log == nil {
		log = slog.Default()
	}
	cfg := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(uint32(lim.MemoryMiB) * 16).
		WithCompilationCache(cache)
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	m := &Module{name: name, rt: rt, lim: lim, log: log}
	fail := func(err error) (*Module, error) {
		_ = rt.Close(ctx)
		return nil, err
	}
	compiled, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return fail(refuse(CodeNotAPlugin, "this is not a WebAssembly module Epiak can run: %v", err))
	}
	m.compiled = compiled
	if err := checkShape(compiled); err != nil {
		return fail(err)
	}
	_, hasTest := compiled.ExportedFunctions()["test"]
	m.hasTest = hasTest
	_, hasAgent := compiled.ExportedFunctions()["agent_turn"]
	m.hasAgent = hasAgent
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return fail(fmt.Errorf("plugin: wasi: %w", err))
	}
	hb := rt.NewHostModuleBuilder("epiak")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostHTTP),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI64}).Export("http")
	hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(hostLog),
		[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, nil).Export("log")
	if _, err := hb.Instantiate(ctx); err != nil {
		return fail(fmt.Errorf("plugin: host module: %w", err))
	}
	return m, nil
}

// Close releases the runtime and everything it holds.
func (m *Module) Close() { _ = m.rt.Close(context.Background()) }

// HasTest reports whether the module exports `test`.
func (m *Module) HasTest() bool { return m.hasTest }

// checkShape refuses a module that is not epiak.plugin/v1: no epiak_abi (or another interface), an
// Extism module, an import Epiak does not provide, or a missing or ill-typed export.
func checkShape(c wazero.CompiledModule) error {
	for _, f := range c.ImportedFunctions() {
		mod, name, _ := f.Import()
		switch {
		case strings.HasPrefix(mod, "extism"):
			return refuse(CodeExtism, "it imports %q, which is Extism's interface; Epiak's interface is its own and a module built with an Extism kit does not load (build it with the Epiak plugin kit)", mod)
		case mod == "wasi_snapshot_preview1":
		case mod == "epiak" && (name == "http" || name == "log"):
		default:
			return refuse(CodeBadImport, "it imports %s.%s, which Epiak does not provide (only wasi_snapshot_preview1, epiak.http and epiak.log)", mod, name)
		}
	}
	exports := c.ExportedFunctions()
	if _, ok := exports["epiak_abi"]; !ok {
		return refuse(CodeNoABI, "it has no epiak_abi export: it was not built for Epiak (build it with the Epiak plugin kit)")
	}
	type sig struct{ params, results []api.ValueType }
	i32, i64 := api.ValueTypeI32, api.ValueTypeI64
	want := map[string]sig{
		"epiak_abi":   {nil, []api.ValueType{i32}},
		"epiak_alloc": {[]api.ValueType{i32}, []api.ValueType{i32}},
		"describe":    {nil, []api.ValueType{i64}},
		"discover":    {[]api.ValueType{i32, i32}, []api.ValueType{i64}},
	}
	if _, ok := exports["test"]; ok {
		want["test"] = sig{[]api.ValueType{i32, i32}, []api.ValueType{i64}}
	}
	if _, ok := exports["agent_turn"]; ok {
		want["agent_turn"] = sig{[]api.ValueType{i32, i32}, []api.ValueType{i64}}
	}
	if _, ok := exports["_initialize"]; !ok {
		return refuse(CodeBadDescribe, "it has no _initialize export: build it as a reactor (go build -buildmode=c-shared)")
	}
	for name, w := range want {
		f, ok := exports[name]
		if !ok {
			return refuse(CodeBadDescribe, "it has no %s export (the interface epiak.plugin/v1 requires it)", name)
		}
		if !equalTypes(f.ParamTypes(), w.params) || !equalTypes(f.ResultTypes(), w.results) {
			return refuse(CodeBadDescribe, "its export %s has the signature (%s) -> (%s), expected (%s) -> (%s)",
				name, typeNames(f.ParamTypes()), typeNames(f.ResultTypes()), typeNames(w.params), typeNames(w.results))
		}
	}
	return nil
}

func equalTypes(a, b []api.ValueType) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func typeNames(ts []api.ValueType) string {
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = api.ValueTypeName(t)
	}
	return strings.Join(names, ", ")
}

// call runs one export on a fresh instance of the module, under the time limit and the memory
// ceiling, and returns the JSON the export answered with.
func (m *Module) call(ctx context.Context, fn string, input []byte, env Env) ([]byte, error) {
	if _, ok := m.compiled.ExportedFunctions()[fn]; !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoSuchExport, fn)
	}
	limit := time.Duration(m.lim.TimeoutS) * time.Second
	if fn == "agent_turn" {
		limit = agentTurnLimit // a turn is pure computation: its own limit, whatever the configured one
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	st := &callState{name: m.name, env: env, cap: int64(m.lim.HTTPCapMiB) << 20, out: &capBuffer{limit: outputCap}}
	ctx = context.WithValue(ctx, stateKey{}, st)
	start := time.Now()
	out, err := m.run(ctx, st, fn, input)
	if text := st.out.String(); text != "" {
		attrs := []any{"plugin", m.name, "call", fn, "output", text, "truncated", st.out.truncated}
		if err != nil {
			m.log.Warn("plugin: output of a failed call", attrs...)
		} else {
			m.log.Info("plugin: output", attrs...)
		}
	}
	if err == nil && st.failure != nil {
		err = st.failure
	}
	if len(st.refused) > 0 && err == nil {
		// The plugin ignored the refusal, so the call succeeded: the attempt is still told.
		m.log.Warn("plugin: a request to a host that is not approved was refused", "plugin", m.name, "call", fn, "hosts", first(st.refused, 3))
	}
	if err != nil {
		if len(st.refused) > 0 && !errors.Is(err, ErrTimeout) {
			err = fmt.Errorf("%w (refused requests: %s)", err, strings.Join(first(st.refused, 3), "; "))
		}
		m.log.Debug("plugin: call failed", "plugin", m.name, "call", fn, "took", time.Since(start), "err", err)
	}
	return out, err
}

func (m *Module) run(ctx context.Context, st *callState, fn string, input []byte) ([]byte, error) {
	cfg := wazero.NewModuleConfig().
		WithName("").
		WithStartFunctions("_initialize").
		WithStdout(st.out).WithStderr(st.out).
		WithSysWalltime().WithSysNanotime().
		// A sleep ends with the call: the system's own would hold the call, and whoever waits for
		// it, for as long as the plugin asked, past its time limit.
		WithNanosleep(func(ns int64) {
			t := time.NewTimer(time.Duration(ns))
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
			}
		}).
		WithRandSource(rand.Reader)
	mod, err := m.rt.InstantiateModule(ctx, m.compiled, cfg)
	if err != nil {
		return nil, m.classify(ctx, st, err)
	}
	defer func() { _ = mod.Close(context.WithoutCancel(ctx)) }()
	var args []uint64
	if input != nil {
		alloc := mod.ExportedFunction("epiak_alloc")
		res, err := alloc.Call(ctx, uint64(len(input)))
		if err != nil {
			return nil, m.classify(ctx, st, err)
		}
		if !mod.Memory().Write(uint32(res[0]), input) {
			return nil, fmt.Errorf("%w: epiak_alloc returned memory outside the module", ErrCrashed)
		}
		args = []uint64{res[0], uint64(len(input))}
	}
	res, err := mod.ExportedFunction(fn).Call(ctx, args...)
	if err != nil {
		return nil, m.classify(ctx, st, err)
	}
	if len(res) != 1 {
		return nil, fmt.Errorf("%w: %s returned no result", ErrCrashed, fn)
	}
	ptr, n := uint32(res[0]>>32), uint32(res[0])
	if fn == "agent_turn" && n > agentapi.MaxOutBytes {
		// Refused before it is read: a turn's answer is small, whatever the general cap.
		return nil, fmt.Errorf("%w: %d bytes; at most %d", ErrAgentAnswerTooLarge, n, agentapi.MaxOutBytes)
	}
	if n > maxAnswer {
		return nil, fmt.Errorf("%w: %s answered %d bytes; at most %d", ErrBadAnswer, fn, n, maxAnswer)
	}
	b, ok := mod.Memory().Read(ptr, n)
	if !ok {
		return nil, fmt.Errorf("%w: %s answered a pointer outside its memory", ErrBadAnswer, fn)
	}
	return bytes.Clone(b), nil
}

// classify turns what wazero returned into the failure it was: the time limit, the memory ceiling
// (Go's runtime says "out of memory" and exits) or any other stop.
func (m *Module) classify(ctx context.Context, st *callState, err error) error {
	var exit *sys.ExitError
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &exit) && exit.ExitCode() == sys.ExitCodeDeadlineExceeded) {
		return ErrTimeout
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	text := st.out.String()
	if strings.Contains(text, "out of memory") || strings.Contains(err.Error(), "out of memory") ||
		strings.Contains(err.Error(), "memory.grow") {
		return ErrMemory
	}
	if exit != nil {
		return fmt.Errorf("%w (exit code %d)%s", ErrCrashed, exit.ExitCode(), tail(text))
	}
	return fmt.Errorf("%w: %w%s", ErrCrashed, err, tail(text))
}

func tail(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if len(text) > 300 {
		text = "…" + text[len(text)-300:]
	}
	return ": " + strings.ReplaceAll(text, "\n", " | ")
}

// Describe calls `describe` and validates its answer.
func (m *Module) Describe(ctx context.Context) (*Describe, error) {
	raw, err := m.call(ctx, "describe", nil, Env{})
	if err != nil {
		return nil, err
	}
	return ParseDescribe(raw)
}

// Discover calls `discover` with the settings and returns the objects.
func (m *Module) Discover(ctx context.Context, settings map[string]any, env Env) ([]Object, error) {
	in, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	raw, err := m.call(ctx, "discover", in, env)
	if err != nil {
		return nil, err
	}
	objs, err := ParseObjects(raw)
	if err != nil {
		return nil, err
	}
	if problems := ParentProblems(objs); len(problems) > 0 {
		m.log.Warn("plugin: parents that are not objects of the answer", "plugin", m.name, "problems", first(problems, 3))
	}
	return objs, nil
}

// Test calls `test` with the settings; a module without it (or one that says it has none) is
// tested through `discover`, and the objects it returned are shown.
func (m *Module) Test(ctx context.Context, settings map[string]any, env Env) TestResult {
	start := time.Now()
	res := TestResult{}
	finish := func() TestResult { res.DurationMs = time.Since(start).Milliseconds(); return res }
	if m.hasTest {
		in, _ := json.Marshal(settings)
		raw, err := m.call(ctx, "test", in, env)
		if err != nil {
			res.Error = failureAsError(err)
			return finish()
		}
		var ans struct {
			OK    bool       `json:"ok"`
			Error *CallError `json:"error" i18n:"external"`
		}
		if err := json.Unmarshal(raw, &ans); err != nil {
			res.Error = failureAsError(fmt.Errorf("%w: test did not answer JSON of the right shape: %w", ErrBadAnswer, err))
			return finish()
		}
		if ans.Error == nil || ans.Error.Code != "test_not_implemented" {
			res.OK, res.Error = ans.OK, ans.Error
			if !ans.OK && ans.Error == nil {
				res.Error = &CallError{Code: FailBad, Message: "test answered ok: false with no error"}
			}
			return finish()
		}
	}
	res.UsedDiscover = true
	objs, err := m.Discover(ctx, settings, env)
	if err != nil {
		res.Error = failureAsError(err)
		return finish()
	}
	res.OK, res.Objects = true, objs
	return finish()
}

func failureAsError(err error) *CallError {
	code, detail := FailureCode(err)
	if detail == "" {
		detail = err.Error()
	}
	return &CallError{Code: code, Message: detail}
}

// AgentTurn calls `agent_turn` once with the marshalled turn and returns the answer. It has its own
// time limit (agentTurnLimit), whatever the plugin's configured timeout, and refuses an answer over
// agentapi.MaxOutBytes with ErrAgentAnswerTooLarge (spec 109).
//
// A turn has no network: it runs with no approved host, whatever the administrator approved for the
// plugin's other calls. A turn carries a person's conversation, and the plugin only thinks
// (ADR-0022): what it needs from outside it asks Epiak for, in its answer.
func (m *Module) AgentTurn(ctx context.Context, in []byte) ([]byte, error) {
	return m.call(ctx, "agent_turn", in, Env{})
}

// Inspect loads wasm with the default limits, checks it against the contract and returns what its
// describe says. Nothing else runs: it is what an upload and the folder scan do. The error is a
// *RefusedError for a module that must not be installed.
func Inspect(ctx context.Context, wasm []byte, log *slog.Logger) (*Describe, error) {
	if len(wasm) > MaxModuleBytes {
		return nil, refuse(CodeTooLarge, "the module is %d MiB; at most %d MiB", len(wasm)>>20, MaxModuleBytes>>20)
	}
	m, err := Load(ctx, "inspect", wasm, DefaultLimits(), log)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	ictx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	abi, err := m.callABI(ictx)
	if err != nil {
		return nil, err
	}
	if abi != 1 {
		return nil, refuse(CodeWrongABI, "epiak_abi returned %d; this Epiak speaks 1 (epiak.plugin/v1)", abi)
	}
	d, err := m.Describe(ictx)
	if err != nil {
		var re *RefusedError
		if errors.As(err, &re) {
			return nil, err
		}
		return nil, refuse(CodeBadDescribe, "describe failed: %v", err)
	}
	// A plugin that says it provides an agent must export agent_turn; the export without the word
	// is harmless and left alone.
	if d.Provides == ProvidesAgent && !m.hasAgent {
		return nil, refuse(CodeBadAgent, "describe says provides %q but the module has no agent_turn export", ProvidesAgent)
	}
	return d, nil
}

// MaxModuleBytes is the largest module Epiak takes.
const MaxModuleBytes = 32 << 20

func (m *Module) callABI(ctx context.Context) (uint64, error) {
	st := &callState{name: m.name, out: &capBuffer{limit: outputCap}}
	ctx = context.WithValue(ctx, stateKey{}, st)
	mod, err := m.rt.InstantiateModule(ctx, m.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize").
		WithStdout(st.out).WithStderr(st.out))
	if err != nil {
		return 0, refuse(CodeBadDescribe, "the module did not start: %v%s", err, tail(st.out.String()))
	}
	defer func() { _ = mod.Close(ctx) }()
	res, err := mod.ExportedFunction("epiak_abi").Call(ctx)
	if err != nil || len(res) != 1 {
		return 0, refuse(CodeBadDescribe, "epiak_abi failed: %v", err)
	}
	return uint64(uint32(res[0])), nil
}
