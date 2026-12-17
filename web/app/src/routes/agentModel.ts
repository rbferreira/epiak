// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The agent's conversation (spec 109): what the screen decides without a browser. The server keeps
// one entry per thing that happened; the screen reads them as turns (a person's message, an
// agent's answer with what it consulted behind a folded line) and says what the agent is doing.
import type { AgentBody, AgentInfo, ChangeState, CommandBody, Conversation, Doing, Entry, NoteBody, ProposalBody, ProposalState, ToolBody, CommandClass } from "../api/agent";
import type { MarkTone } from "../components/Mark";

export type Group = "today" | "week" | "older";

// dayKey is the calendar day of an instant in the person's time zone, as "2026-12-03".
export function dayKey(iso: string, timeZone?: string): string {
  return new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit", timeZone }).format(new Date(iso));
}

const DAY = 86_400_000;

// groupConversations sorts the person's conversations into Today, This week (the last seven days,
// today apart) and Older, newest first inside each, and leaves out a group with nothing in it.
export function groupConversations(list: Conversation[], now: number, timeZone?: string): { key: Group; items: Conversation[] }[] {
  const today = dayKey(new Date(now).toISOString(), timeZone);
  const groups: Record<Group, Conversation[]> = { today: [], week: [], older: [] };
  const sorted = [...list].sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
  for (const c of sorted) {
    if (dayKey(c.updated_at, timeZone) === today) groups.today.push(c);
    else if (now - Date.parse(c.updated_at) < 7 * DAY) groups.week.push(c);
    else groups.older.push(c);
  }
  return (["today", "week", "older"] as const).filter((k) => groups[k].length > 0).map((key) => ({ key, items: groups[key] }));
}

export type StepItem =
  | { kind: "tool"; seq: number; at: string; body: ToolBody }
  | { kind: "command"; seq: number; at: string; body: CommandBody };

export type Turn =
  | { kind: "person"; seq: number; at: string; text: string }
  | {
      kind: "agent";
      seq: number;
      // When the step began (the entry before its first step) and when its last entry came.
      startedAt: string;
      closedAt: string | null;
      steps: StepItem[];
      answer?: AgentBody;
      proposal?: { seq: number; at: string; body: ProposalBody };
      // A change to Epiak the agent asked for, which ends the step like a proposal (spec 113).
      change?: { seq: number; at: string; body: ToolBody };
      // A plan card (spec 114), read from GET /plans/{id}.
      plan?: { seq: number; at: string; id: number; body: ToolBody };
      note?: { seq: number; at: string; body: NoteBody };
    };

// turnsOf reads the entries in order. What the agent consulted or ran piles up until its answer, a
// proposal or a note closes the step; steps still waiting for their answer are an open turn.
export function turnsOf(entries: Entry[]): Turn[] {
  const turns: Turn[] = [];
  let pending: StepItem[] = [];
  let startedAt = "";
  let prevAt = "";
  const close = (seq: number, at: string, rest: Partial<Extract<Turn, { kind: "agent" }>>) => {
    turns.push({ kind: "agent", seq, startedAt: pending.length ? startedAt : prevAt, closedAt: at, steps: pending, ...rest });
    pending = [];
  };
  for (const e of entries) {
    switch (e.role) {
      case "person":
        if (pending.length) turns.push({ kind: "agent", seq: pending[0]?.seq ?? 0, startedAt, closedAt: null, steps: pending });
        pending = [];
        turns.push({ kind: "person", seq: e.seq, at: e.at, text: e.body.text });
        break;
      case "tool":
      case "command":
        if (pending.length === 0) startedAt = prevAt || e.at;
        if (e.role === "tool" && typeof e.body.plan === "number" && Number.isInteger(e.body.plan) && e.body.plan > 0) {
          close(e.seq, e.at, { plan: { seq: e.seq, at: e.at, id: e.body.plan, body: e.body } });
          break;
        }
        if (e.role === "tool" && e.body.change) {
          close(e.seq, e.at, { change: { seq: e.seq, at: e.at, body: e.body } });
          break;
        }
        pending.push({ kind: e.role, seq: e.seq, at: e.at, body: e.body } as StepItem);
        break;
      case "agent":
        close(e.seq, e.at, { answer: e.body });
        break;
      case "proposal":
        close(e.seq, e.at, { proposal: { seq: e.seq, at: e.at, body: e.body } });
        break;
      case "note":
        close(e.seq, e.at, { note: { seq: e.seq, at: e.at, body: e.body } });
        break;
    }
    prevAt = e.at;
  }
  if (pending.length) turns.push({ kind: "agent", seq: pending[0]?.seq ?? 0, startedAt, closedAt: null, steps: pending });
  return turns;
}

// consulted is the folded line's numbers: how many things the step looked at or ran, and in how
// many seconds, from the message to the answer. A step that has not ended has no span yet.
export function consulted(turn: Extract<Turn, { kind: "agent" }>): { count: number; seconds: number | null } {
  const count = turn.steps.length;
  if (!turn.closedAt) return { count, seconds: null };
  const ms = Date.parse(turn.closedAt) - Date.parse(turn.startedAt);
  return { count, seconds: Math.max(1, Math.round((Number.isFinite(ms) ? ms : 0) / 1000)) };
}

// span splits seconds into what a sentence says: "6 s" or "1 min 5 s".
export function span(seconds: number): { minutes: number; seconds: number } {
  return { minutes: Math.floor(seconds / 60), seconds: seconds % 60 };
}

// doingText is the line under a working conversation: "Consulting the incidents of git1…". A step
// that says nothing about what it does reads as plain work.
export function doingText(d: Doing | null | undefined): { key: string; values: { what: string } } {
  const what = (d?.what ?? "").trim();
  if (!d) return { key: "agent.doing_generic", values: { what } };
  if (d.kind === "model") return { key: "agent.doing_model", values: { what } };
  if (!what) return { key: "agent.doing_generic", values: { what } };
  return { key: "agent.doing_" + d.kind, values: { what } };
}

// tokensOf is what the conversation has used so far: the sum of the entries' tokens, those that
// carry them.
export function tokensOf(entries: Entry[]): number {
  let n = 0;
  for (const e of entries) n += Math.max(0, e.tokens_in ?? 0) + Math.max(0, e.tokens_out ?? 0);
  return n;
}

export type FactKind = "incident" | "check" | "host" | "knowledge" | "chart";
const kinds: readonly string[] = ["incident", "check", "host", "knowledge", "chart"];

// factKind is the kind a fact's reference names ("incident:15"), or null for one Epiak does not
// know how to name.
export function factKind(ref: string): FactKind | null {
  const k = ref.split(":", 1)[0] ?? "";
  return kinds.includes(k) ? (k as FactKind) : null;
}

// What waits for a person or asks for care is --med; everything else is plain (DESIGN.md §4).
export function classTone(c: CommandClass): MarkTone {
  return c === "needs_person" ? "medium" : "plain";
}

export function stateTone(s: ProposalState): MarkTone {
  if (s === "waiting") return "medium";
  if (s === "failed" || s === "refused") return "high";
  return "plain";
}

export function changeTone(s: ChangeState): MarkTone {
  if (s === "waiting") return "medium";
  if (s === "failed") return "high";
  return "plain";
}

// changeNote is the line under a change: what its state means, or, once it failed or expired, the
// server's own sentence (with why it failed).
export function changeNote(b: Pick<ToolBody, "change" | "summary">): { key: string } | { text: string } {
  const state = b.change ?? "waiting";
  if ((state === "failed" || state === "expired" || state === "declined") && b.summary) return { text: b.summary };
  return { key: "agent.change_note." + state };
}

// canDecide: Approve and Reject are shown only while the proposal waits, and only to a person who
// may have commands run.
export function canDecide(p: Pick<ProposalBody, "state">, canRun: boolean): boolean {
  return p.state === "waiting" && canRun;
}

// canDecideChange: the same for a change to Epiak.
export function canDecideChange(b: Pick<ToolBody, "change">, canRun: boolean): boolean {
  return b.change === "waiting" && canRun;
}

// canSend: the field sends a text that says something, and not while a step runs.
export function canSend(text: string, busy: boolean): boolean {
  return !busy && text.trim().length > 0;
}

// mayText is the part of the foot line about what the agent may do for this person.
export function mayText(info: Pick<AgentInfo, "can_run" | "hosts">): { key: string; values: { count: number } } {
  const count = info.hosts ?? 0;
  if (!info.can_run) return { key: "agent.may_read", values: { count } };
  return { key: "agent.may_run", values: { count } };
}

// subjectOf reads what a conversation is opened about from the address: ?incident=15 or ?host=git1.
export function subjectOf(search: string): { incident?: number; host?: string } {
  const q = new URLSearchParams(search);
  const out: { incident?: number; host?: string } = {};
  const i = Number(q.get("incident"));
  if (Number.isInteger(i) && i > 0) out.incident = i;
  const h = (q.get("host") ?? "").trim();
  if (h) out.host = h;
  return out;
}

// askLink is where a button on an incident's or a host's page opens a conversation.
export function askLink(subject: { incident?: number; host?: string }): string {
  const q = new URLSearchParams();
  if (subject.incident) q.set("incident", String(subject.incident));
  if (subject.host) q.set("host", subject.host);
  return "/conversations?" + q.toString();
}

// asksOf normalizes AgentBody.asks into a question and its non-empty choices, or null when absent.
export function asksOf(asks: AgentBody["asks"]): { question: string; choices: string[] } | null {
  if (!asks) return null;
  if (Array.isArray(asks)) {
    const choices = asks.map((c) => c.trim()).filter(Boolean);
    return choices.length > 0 ? { question: "", choices } : null;
  }
  const question = (asks.question ?? "").trim();
  const choices = (asks.choices ?? []).map((c) => c.trim()).filter(Boolean);
  if (!question && choices.length === 0) return null;
  return { question, choices };
}
