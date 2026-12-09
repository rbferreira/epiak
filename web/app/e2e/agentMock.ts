// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The mocked API of the agent's conversation (spec 109, contracts/rest.md), shared by agent.spec.ts
// and the screenshots of themes.spec.ts. No agent plugin runs in the test server.
import { type Page, type Route } from "@playwright/test";

export const T0 = Date.parse("2026-12-03T09:00:00Z");
export const at = (s: number) => new Date(T0 + s * 1000).toISOString();
export const now = () => new Date().toISOString();

export type Entry = { seq: number; at: string; role: string; body: Record<string, unknown> };

export interface Mock {
  conversations: { id: number; title: string; subject_incident?: number; subject_host?: string; agent: string; state: string; created_at: string; updated_at: string }[];
  entries: Record<number, Entry[]>;
  working: Record<number, number>; // reads left before the step ends
  posted: { path: string; method: string; body: unknown }[];
}

export const answer: Entry[] = [
  { seq: 2, at: at(1), role: "tool", body: { name: "incidents", what: "the open incidents of web1", ok: true, summary: "1 found" } },
  { seq: 3, at: at(4), role: "command", body: { host: "web1", command: "uptime", reason: "to see whether it restarted", class: "read", ran: true, exit: 0, output: "up 3 days" } },
  {
    seq: 4,
    at: at(6),
    role: "agent",
    body: {
      text: "That is all I found.",
      conclusion: "The closed check on web1 has been failing since the port was shut.",
      check_first: "see what listens on port 1.",
      facts: [
        { ref: "incident:15", text: "Incident #15, open", to: "/incidents/15" },
        { ref: "knowledge:3", text: "Port closed after a restart", to: "/knowledge/3" },
      ],
      dropped: 1,
    },
  },
];

export const proposal = (state: string, extra: Record<string, unknown> = {}): Entry => ({
  seq: 3,
  at: at(5),
  role: "proposal",
  body: {
    host: "web1",
    problem: "The disk of web1 is full of old logs.",
    commands: [{ command: "journalctl --vacuum-time=7d", what: "Deletes logs older than 7 days", class: "safe_repair" }],
    expect: "The disk is under 80% full.",
    risk: "The old logs are gone for good.",
    state,
    ...extra,
  },
});

// change is a change to Epiak the agent asked for (spec 113): a tool's entry with its state.
export const change = (state: string, extra: Record<string, unknown> = {}): Entry => ({
  seq: 2,
  at: at(3),
  role: "tool",
  body: {
    name: "set_on_demand",
    what: "Mark gpu1 On demand: when it stops answering no incident opens, and the incident open about it closes.",
    ok: state === "done",
    change: state,
    ...extra,
  },
});

// agentApi answers the routes of the conversation. A conversation started here is `working` for
// two reads, then idle with the answer.
export async function agentApi(page: Page, opts: { on?: boolean; canRun?: boolean } = {}): Promise<Mock> {
  const m: Mock = { conversations: [], entries: {}, working: {}, posted: [] };
  const on = opts.on ?? true;
  const json = (route: Route, data: unknown, status = 200) => route.fulfill({ status, json: data });
  await page.route(
    (u) => u.pathname === "/api/v1/agent",
    (route) =>
      json(route, on ? { on: true, name: "Epibot", suggestions: ["What is open on web1?", "A summary of the week"], can_run: opts.canRun ?? true, hosts: 2 } : { on: false }),
  );
  await page.route(
    (u) => u.pathname.startsWith("/api/v1/conversations"),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname.replace("/api/v1/conversations", "");
      const method = req.method();
      const parts = path.split("/").filter(Boolean);
      if (method !== "GET") m.posted.push({ path, method, body: req.postDataJSON() });
      if (parts.length === 0 && method === "GET") return json(route, m.conversations);
      if (parts.length === 0 && method === "POST") {
        const body = req.postDataJSON() as { text: string; incident?: number; host?: string };
        const id = 7;
        const c = { id, title: body.text, subject_incident: body.incident, subject_host: body.host, agent: "Epibot", state: "working", created_at: now(), updated_at: now() };
        m.conversations.unshift(c);
        m.entries[id] = [{ seq: 1, at: at(0), role: "person", body: { text: body.text } }];
        m.working[id] = 2;
        return json(route, c, 201);
      }
      const id = Number(parts[0]);
      const c = m.conversations.find((x) => x.id === id);
      if (!c) return json(route, { code: "not_found", message: "not found" }, 404);
      if (method === "DELETE") {
        m.conversations = m.conversations.filter((x) => x.id !== id);
        return route.fulfill({ status: 204 });
      }
      if (parts[1] === "proposals") {
        const approve = parts[3] === "approve";
        m.entries[id] = (m.entries[id] ?? []).map((e) => {
          if (e.role === "proposal") return proposal("ran", { outcome: [{ command: "journalctl --vacuum-time=7d", exit: 0, output: "Vacuuming done" }], recovered: true });
          if (e.role === "tool" && e.seq === Number(parts[2]) && e.body.change === "waiting")
            return approve ? change("done", { summary: "Done." }) : change("declined", { summary: "You rejected it. Nothing changed." });
          return e;
        });
        c.state = "idle";
        return route.fulfill({ status: 202 });
      }
      if (method === "GET") {
        const left = m.working[id] ?? 0;
        if (left > 0) {
          m.working[id] = left - 1;
          if (left === 1) {
            c.state = "idle";
            m.entries[id] = [...(m.entries[id] ?? []).slice(0, 1), ...answer];
          }
        }
        const entries = c.state === "working" ? [...(m.entries[id] ?? []), ...answer.slice(0, 1)] : m.entries[id];
        return json(route, { conversation: c, entries, doing: c.state === "working" ? { kind: "consult", what: "the incidents of web1" } : null });
      }
      return route.fulfill({ status: 202 });
    },
  );
  return m;
}
