// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { canDecide, canStart, classTone, endKey, evidence, folded, outcome, proposalState, running, type Investigations, type Proposal, type Session, type Step } from "./investigateModel";

const step = (over: Partial<Step>): Step => ({
  id: 1, phase: "diagnosis", command: "df -h", reason: "disk", class: "read", rule: "read", ran: true, exit: 0, output: "", cut: 0,
  duration_ms: 5, at: "2026-12-03T10:00:00Z", ...over,
});
const session = (over: Partial<Session>): Session => ({
  id: 1, incident_id: 7, host: "web1", mode: "diagnose", trigger: "alex", state: "done", finding: null, tokens_in: 0, tokens_out: 0,
  started_at: "2026-12-03T10:00:00Z", steps: [], proposal: null, outputs: true, ...over,
});
const proposal = (over: Partial<Proposal>): Proposal => ({
  commands: [{ command: "sudo systemctl restart nginx", what: "restarts nginx", class: "safe_repair", rule: "restart_service" }],
  expect: "", risk: "", state: "waiting", automatic: false, created_at: "2026-12-03T10:00:00Z", expires_at: "2026-12-03T11:00:00Z", ...over,
});
const now = new Date("2026-12-03T10:30:00Z");

describe("investigateModel", () => {
  it("starts only for an operator on an open incident with a ready access and nothing under way", () => {
    const list: Investigations = { sessions: [], available: true, mode: "diagnose" };
    expect(canStart(list, true, false)).toBe(true);
    expect(canStart(list, false, false)).toBe(false);
    expect(canStart(list, true, true)).toBe(false);
    expect(canStart({ ...list, available: false }, true, false)).toBe(false);
    const busy = { ...list, sessions: [session({ state: "running" })] };
    expect(running(busy)).toBe(true);
    expect(canStart(busy, true, false)).toBe(false);
    expect(running({ ...list, sessions: [session({ proposal: proposal({ state: "running" }) })] })).toBe(true);
  });

  it("says how each step ended", () => {
    expect(outcome(step({ ran: false, refusal: "recursive_delete" }))).toEqual({ key: "investigate.refused", values: { rule: "recursive_delete" } });
    expect(outcome(step({ exit: 0 })).key).toBe("investigate.ran_ok");
    expect(outcome(step({ exit: 3 }))).toEqual({ key: "investigate.ran_exit", values: { exit: 3 } });
    expect(outcome(step({ exit: undefined })).key).toBe("investigate.no_end");
  });

  it("folds long outputs", () => {
    expect(folded("short")).toBe(false);
    expect(folded("x\n".repeat(20))).toBe(true);
    expect(folded("x".repeat(700))).toBe(true);
    expect(folded(undefined)).toBe(false);
  });

  it("lets a person decide a waiting proposal until it expires", () => {
    expect(canDecide(proposal({}), true, now)).toBe(true);
    expect(canDecide(proposal({}), false, now)).toBe(false);
    expect(canDecide(proposal({ state: "refused" }), true, now)).toBe(false);
    expect(canDecide(proposal({}), true, new Date("2026-12-03T11:00:01Z"))).toBe(false);
    expect(proposalState(proposal({}), new Date("2026-12-03T11:00:01Z"))).toBe("expired");
    expect(proposalState(proposal({ state: "ran" }), now)).toBe("ran");
  });

  it("names the end and the evidence", () => {
    expect(endKey(session({ end_reason: "bound_commands" }))).toBe("investigate.end.bound_commands");
    expect(endKey(session({ state: "running" }))).toBe("investigate.end.running");
    const s = session({
      steps: [step({ command: "a" }), step({ command: "b", ran: false }), step({ command: "c" }), step({ phase: "repair", command: "r" })],
      finding: { problem: "p", fix: "f", evidence: [1, 2, 3, 9] },
    });
    expect(evidence(s)).toEqual([{ n: 1, command: "a" }, { n: 3, command: "c" }]);
  });

  it("colours only what needs someone", () => {
    expect(classTone("read")).toBe("calm");
    expect(classTone("safe_repair")).toBe("calm");
    expect(classTone("needs_person")).toBe("warn");
    expect(classTone("never")).toBe("crit");
  });
});
