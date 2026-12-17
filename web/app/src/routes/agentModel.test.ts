// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { Conversation, Entry } from "../api/agent";
import {
  askLink,
  asksOf,
  canDecide,
  canDecideChange,
  canSend,
  changeNote,
  changeTone,
  consulted,
  doingText,
  factKind,
  groupConversations,
  mayText,
  span,
  subjectOf,
  tokensOf,
  turnsOf,
  type Turn,
} from "./agentModel";
import { clearLastPage, lastPage, rememberPage } from "../components/lastPage";

const conv = (id: number, updated: string): Conversation => ({
  id,
  title: "t" + id,
  agent: "Epibot",
  state: "idle",
  created_at: updated,
  updated_at: updated,
});

describe("groupConversations", () => {
  const now = Date.parse("2026-12-03T15:00:00Z");
  it("sorts into today, this week and older, newest first, and drops an empty group", () => {
    const g = groupConversations(
      [conv(1, "2026-11-01T10:00:00Z"), conv(2, "2026-12-03T09:00:00Z"), conv(3, "2026-11-30T10:00:00Z"), conv(4, "2026-12-03T12:00:00Z")],
      now,
      "UTC",
    );
    expect(g.map((x) => x.key)).toEqual(["today", "week", "older"]);
    expect(g[0]?.items.map((c) => c.id)).toEqual([4, 2]);
    expect(g[1]?.items.map((c) => c.id)).toEqual([3]);
    expect(g[2]?.items.map((c) => c.id)).toEqual([1]);
    expect(groupConversations([conv(9, "2026-12-03T01:00:00Z")], now, "UTC").map((x) => x.key)).toEqual(["today"]);
    expect(groupConversations([], now)).toEqual([]);
  });
  it("counts the day in the person's time zone", () => {
    // 01:00 UTC on the 3rd is still the 2nd in São Paulo, so it is not today there at 12:00 on the 3rd.
    const g = groupConversations([conv(1, "2026-12-03T01:00:00Z")], Date.parse("2026-12-03T15:00:00Z"), "America/Sao_Paulo");
    expect(g.map((x) => x.key)).toEqual(["week"]);
  });
});

// agentOf is a turn that must be the agent's.
function agentOf(t: Turn | undefined): Extract<Turn, { kind: "agent" }> {
  if (!t || t.kind !== "agent") throw new Error("not an agent turn");
  return t;
}

const at = (s: number) => new Date(Date.parse("2026-12-03T09:00:00Z") + s * 1000).toISOString();
const entries: Entry[] = [
  { seq: 1, at: at(0), role: "person", body: { text: "Check the git1 alert" } },
  { seq: 2, at: at(1), role: "tool", body: { name: "incidents", what: "the open incidents of git1", ok: true, summary: "1 found" } },
  { seq: 3, at: at(3), role: "command", body: { host: "git1", command: "uptime", class: "read", ran: true, exit: 0, output: "up 3 days" } },
  { seq: 4, at: at(6), role: "agent", tokens_in: 700, tokens_out: 200, body: { text: "ok", conclusion: "It restarted." } },
  { seq: 5, at: at(10), role: "person", body: { text: "And before?" } },
  { seq: 6, at: at(11), role: "tool", body: { name: "history", what: "the history", ok: true } },
];

describe("turnsOf", () => {
  const turns = turnsOf(entries);
  it("reads person, agent and a step still working as turns", () => {
    expect(turns.map((t) => t.kind)).toEqual(["person", "agent", "person", "agent"]);
    const a = agentOf(turns[1]);
    expect(a.steps.map((s) => s.kind)).toEqual(["tool", "command"]);
    expect(a.answer?.conclusion).toBe("It restarted.");
    const open = agentOf(turns[3]);
    expect(open.closedAt).toBeNull();
    expect(open.answer).toBeUndefined();
  });
  it("says what it consulted and in how many seconds, from the message to the answer", () => {
    const a = agentOf(turns[1]);
    expect(consulted(a)).toEqual({ count: 2, seconds: 6 });
    const open = agentOf(turns[3]);
    expect(consulted(open)).toEqual({ count: 1, seconds: null });
  });
  it("closes a step with a proposal or a note, and an answer with no steps has none", () => {
    const t = turnsOf([
      { seq: 1, at: at(0), role: "person", body: { text: "fix" } },
      { seq: 2, at: at(2), role: "command", body: { host: "git1", command: "df", class: "read", ran: true, exit: 0 } },
      { seq: 3, at: at(4), role: "proposal", body: { host: "git1", problem: "full", commands: [], state: "waiting" } },
      { seq: 4, at: at(5), role: "note", body: { code: "bound_time", text: "Stopped." } },
      { seq: 5, at: at(6), role: "agent", body: { text: "hi" } },
    ]);
    expect(t.map((x) => x.kind)).toEqual(["person", "agent", "agent", "agent"]);
    const [, p, n, a] = t;
    expect(p?.kind === "agent" && p.proposal?.seq).toBe(3);
    expect(n?.kind === "agent" && n.note?.body.code).toBe("bound_time");
    expect(a?.kind === "agent" && a.steps.length).toBe(0);
  });
  it("never reports less than one second", () => {
    const t = turnsOf([
      { seq: 1, at: at(0), role: "person", body: { text: "x" } },
      { seq: 2, at: at(0), role: "tool", body: { name: "a", what: "a", ok: true } },
      { seq: 3, at: at(0), role: "agent", body: { text: "y" } },
    ]);
    const a = agentOf(t[1]);
    expect(consulted(a).seconds).toBe(1);
  });
});

describe("span", () => {
  it("splits seconds into minutes and seconds", () => {
    expect(span(6)).toEqual({ minutes: 0, seconds: 6 });
    expect(span(65)).toEqual({ minutes: 1, seconds: 5 });
  });
});

describe("doingText", () => {
  it("reads what the agent is doing from its kind and its phrase", () => {
    expect(doingText({ kind: "consult", what: "the incidents of git1" })).toEqual({ key: "agent.doing_consult", values: { what: "the incidents of git1" } });
    expect(doingText({ kind: "run", what: "uptime on git1" }).key).toBe("agent.doing_run");
    expect(doingText({ kind: "repair", what: "the restart" }).key).toBe("agent.doing_repair");
    expect(doingText({ kind: "model" }).key).toBe("agent.doing_model");
  });
  it("falls back to plain work when it says nothing", () => {
    expect(doingText(null).key).toBe("agent.doing_generic");
    expect(doingText({ kind: "consult", what: "  " }).key).toBe("agent.doing_generic");
  });
});

describe("tokensOf", () => {
  it("sums the entries that carry tokens", () => {
    expect(tokensOf(entries)).toBe(900);
    expect(tokensOf([{ seq: 1, at: at(0), role: "person", body: { text: "x" } }])).toBe(0);
  });
});

describe("factKind", () => {
  it("names the kind of a reference, and no kind it does not know", () => {
    expect(factKind("incident:15")).toBe("incident");
    expect(factKind("knowledge:3")).toBe("knowledge");
    expect(factKind("mystery:1")).toBeNull();
  });
});

describe("what the screen offers", () => {
  it("shows Approve and Reject only while waiting and only to who may run commands", () => {
    expect(canDecide({ state: "waiting" }, true)).toBe(true);
    expect(canDecide({ state: "waiting" }, false)).toBe(false);
    expect(canDecide({ state: "ran" }, true)).toBe(false);
  });
  it("sends a text with something in it, and not while a step runs", () => {
    expect(canSend("hi", false)).toBe(true);
    expect(canSend("   ", false)).toBe(false);
    expect(canSend("hi", true)).toBe(false);
  });
  it("says what the agent may do for this person", () => {
    expect(mayText({ can_run: false, hosts: 2 }).key).toBe("agent.may_read");
    expect(mayText({ can_run: true, hosts: 0 }).key).toBe("agent.may_run");
    expect(mayText({ can_run: true, hosts: 2 })).toEqual({ key: "agent.may_run", values: { count: 2 } });
  });
  it("reads and writes the subject in the address", () => {
    expect(subjectOf("?incident=15")).toEqual({ incident: 15 });
    expect(subjectOf("?host=git1&incident=x")).toEqual({ host: "git1" });
    expect(subjectOf("")).toEqual({});
    expect(askLink({ incident: 15 })).toBe("/conversations?incident=15");
    expect(askLink({ host: "git1" })).toBe("/conversations?host=git1");
  });
});

// Spec 113: a change to Epiak the agent asked for closes its step like a proposal, and waits for
// the person.
describe("a change to Epiak", () => {
  const change: Entry[] = [
    { seq: 1, at: at(0), role: "person", body: { text: "mark gpu1 on demand" } },
    { seq: 2, at: at(2), role: "tool", body: { name: "get_host", what: "the host gpu1", ok: true, summary: "Read." } },
    { seq: 3, at: at(4), role: "tool", body: { name: "set_on_demand", what: "Mark gpu1 On demand", ok: false, change: "waiting" } },
    { seq: 4, at: at(9), role: "agent", body: { text: "gpu1 is On demand now" } },
  ];
  it("closes the step with the card, after what was consulted, and the answer after it is a turn of its own", () => {
    const turns = turnsOf(change);
    expect(turns.map((t) => t.kind)).toEqual(["person", "agent", "agent"]);
    const card = agentOf(turns[1]);
    expect(card.steps.map((s) => s.seq)).toEqual([2]);
    expect(card.change?.seq).toBe(3);
    expect(card.change?.body.what).toBe("Mark gpu1 On demand");
    expect(card.closedAt).toBe(at(4));
    expect(agentOf(turns[2]).answer?.text).toBe("gpu1 is On demand now");
  });
  it("a tool without a change stays a folded step", () => {
    expect(agentOf(turnsOf(change.slice(0, 2))[1]).change).toBeUndefined();
  });
  it("offers Approve and Reject only while it waits and only to who may run", () => {
    expect(canDecideChange({ change: "waiting" }, true)).toBe(true);
    expect(canDecideChange({ change: "waiting" }, false)).toBe(false);
    for (const st of ["approved", "done", "failed", "declined", "expired"] as const) expect(canDecideChange({ change: st }, true)).toBe(false);
  });
  it("marks what waits and what failed", () => {
    expect(changeTone("waiting")).toBe("medium");
    expect(changeTone("failed")).toBe("high");
    expect(changeTone("done")).toBe("plain");
  });
  it("says the server's sentence once it failed, was rejected or expired, and its state's line otherwise", () => {
    expect(changeNote({ change: "failed", summary: "It could not be done: forbidden" })).toEqual({ text: "It could not be done: forbidden" });
    expect(changeNote({ change: "declined", summary: "You rejected it. Nothing changed." })).toEqual({ text: "You rejected it. Nothing changed." });
    expect(changeNote({ change: "failed" })).toEqual({ key: "agent.change_note.failed" });
    expect(changeNote({ change: "done", summary: "Done." })).toEqual({ key: "agent.change_note.done" });
    expect(changeNote({ change: "waiting" })).toEqual({ key: "agent.change_note.waiting" });
  });
  it("the line while the change is made", () => {
    expect(doingText({ kind: "act", what: "Mark gpu1 On demand" }).key).toBe("agent.doing_act");
  });
});

describe("plans, asks and lastPage (spec 114)", () => {
  it("closes a step with a plan when a tool entry carries a numeric plan id", () => {
    const t = turnsOf([
      { seq: 1, at: at(0), role: "person", body: { text: "rewrite all drafts" } },
      { seq: 2, at: at(2), role: "tool", body: { name: "find_action", what: "actions", ok: true } },
      { seq: 3, at: at(4), role: "tool", body: { name: "do_action", what: "plan", ok: true, plan: 17 } },
    ]);
    expect(t.map((x) => x.kind)).toEqual(["person", "agent"]);
    const card = agentOf(t[1]);
    expect(card.steps.map((s) => s.seq)).toEqual([2]);
    expect(card.plan?.id).toBe(17);
    expect(card.change).toBeUndefined();
  });

  it("normalizes asks whether given as an object or a list of choices", () => {
    expect(asksOf({ question: "Which host?", choices: ["web1", "web2"] })).toEqual({ question: "Which host?", choices: ["web1", "web2"] });
    expect(asksOf(["web1", "web2"])).toEqual({ question: "", choices: ["web1", "web2"] });
    expect(asksOf({ question: " ", choices: [] })).toBeNull();
    expect(asksOf(undefined)).toBeNull();
  });

  it("remembers the last address before /conversations and ignores /conversations itself", () => {
    clearLastPage();
    expect(lastPage()).toBe("");
    rememberPage("/hosts/web1", "?period=7d");
    expect(lastPage()).toBe("/hosts/web1?period=7d");
    rememberPage("/conversations", "?new=1");
    rememberPage("/conversations/42");
    expect(lastPage()).toBe("/hosts/web1?period=7d");
    rememberPage("/knowledge", "?view=drafts");
    expect(lastPage()).toBe("/knowledge?view=drafts");
    clearLastPage();
  });
});
