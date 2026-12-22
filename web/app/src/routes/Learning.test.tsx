// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { Night, NightsResponse, Note, NotesResponse, ProposalsResponse } from "../api/learning";
import type { Role } from "../api/session";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import Learning, { type LearningTab } from "./Learning";

const i18n = i18next.createInstance();

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: "en",
    resources: {
      en: { translation: en },
      "pt-BR": { translation: ptBR },
    },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const baseNotes: Note[] = [
  {
    id: 1,
    subject: "host:git1",
    subject_name: "git1",
    text: "Drops briefly every Sunday morning during nas1 backup.",
    kind: "pattern",
    state: "tentative",
    written_by: "agent",
    pinned: false,
    seen: 2,
    last_seen: "2026-12-13",
    every_s: 604_800,
    updated_at: "2026-12-14T03:05:00Z",
    version: 1,
    sources: [
      { kind: "incident", ref: "15", day: "2026-12-13", name: "git1 http down" },
      { kind: "knowledge", ref: "3", day: "2026-12-06", name: "Sunday backup schedule" },
    ],
  },
  {
    id: 2,
    subject: "installation",
    subject_name: "",
    text: "Planned updates happen on Wednesday nights.",
    kind: "fact",
    state: "settled",
    written_by: "person",
    confirmed_by: "ana",
    pinned: true,
    seen: 0,
    updated_at: "2026-12-12T10:00:00Z",
    version: 4,
    sources: [],
  },
  {
    id: 3,
    subject: "host:old-box",
    subject_name: "",
    text: "Used to host the staging wiki.",
    kind: "fact",
    state: "settled",
    written_by: "agent",
    confirmed_by: "ana",
    pinned: false,
    seen: 4,
    last_seen: "2026-12-10",
    updated_at: "2026-12-11T03:05:00Z",
    version: 2,
    sources: [],
  },
];

const baseNights: NightsResponse = {
  nights: [
    {
      id: 20,
      kind: "night",
      state: "done",
      due_at: "2026-12-17T03:00:00Z",
      started_at: "2026-12-17T03:00:02Z",
      ended_at: "2026-12-17T03:01:10Z",
      tokens: 14_200,
      counts: { added: 2, joined: 0, corrected: 1, archived: 0, refused: 0, skipped: 0 },
      can_undo: true,
    },
    {
      id: 19,
      kind: "general",
      state: "partial",
      why: "token_ceiling",
      due_at: "2026-12-13T03:00:00Z",
      started_at: "2026-12-13T03:00:01Z",
      ended_at: "2026-12-13T03:03:00Z",
      tokens: 200_000,
      counts: { added: 0, joined: 0, corrected: 0, archived: 0, refused: 0, skipped: 2 },
      can_undo: false,
    },
  ],
  studying: false,
  next: "2026-12-18T03:00:00Z",
  can_study: true,
  why_not: null,
};

interface ApiCall {
  method: string;
  path: string;
  body: unknown;
  headers: Record<string, string>;
}

function stubApi(opts: {
  role?: Role;
  notes?: NotesResponse;
  nights?: NightsResponse;
  hosts?: { name: string }[];
  proposals?: ProposalsResponse;
  onWrite?: (method: string, path: string, body: unknown, headers: Record<string, string>) => { status?: number; json?: unknown } | undefined;
} = {}) {
  const calls: ApiCall[] = [];
  const role = opts.role ?? "operator";
  const notesRes: NotesResponse = opts.notes ?? {
    notes: baseNotes,
    counts: { settled: 2, tentative: 1, archived: 1 },
  };
  const nightsRes: NightsResponse = opts.nights ?? baseNights;
  const hosts = opts.hosts ?? [{ name: "git1" }, { name: "nas1" }];

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.replace(/^\/api\/v1/, "");
      const method = (init?.method ?? "GET").toUpperCase();
      const rawBody = typeof init?.body === "string" ? init.body : undefined;
      const body = rawBody ? JSON.parse(rawBody) : undefined;
      const headers = Object.fromEntries(new Headers(init?.headers).entries());
      calls.push({ method, path, body, headers });

      if (path === "/me") {
        return new Response(JSON.stringify({ id: 1, username: "ana", role, kind: "user", utc: true, must_change_password: false, disabled: false, version: 1 }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (path === "/agent") {
        return new Response(JSON.stringify({ on: true, name: "Epibot" }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (path === "/hosts") {
        return new Response(JSON.stringify(hosts), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (method === "GET" && path.startsWith("/agent/notes")) {
        return new Response(JSON.stringify(notesRes), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (method === "GET" && path === "/agent/nights") {
        return new Response(JSON.stringify(nightsRes), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (path === "/agent/proposals") {
        if (role === "viewer") return new Response(JSON.stringify({ code: "forbidden", message: "no" }), { status: 403, headers: { "Content-Type": "application/json" } });
        return new Response(JSON.stringify(opts.proposals ?? { proposals: [], waiting: 0 }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (opts.onWrite) {
        const res = opts.onWrite(method, path, body, headers);
        if (res) {
          const status = res.status ?? 200;
          if (status === 204 || res.json === undefined) return new Response(null, { status });
          return new Response(JSON.stringify(res.json), { status, headers: { "Content-Type": "application/json" } });
        }
      }
      return new Response(null, { status: 204 });
    }),
  );
  return calls;
}

function mount(tab: LearningTab = "notes") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const initial = `/conversations/${tab}`;
  return render(
    <QueryClientProvider client={qc}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter initialEntries={[initial]}>
          <Routes>
            <Route path="/conversations/notes" element={<Learning tab="notes" />} />
            <Route path="/conversations/nights" element={<Learning tab="nights" />} />
            <Route path="/conversations/proposals" element={<Learning tab="proposals" />} />
          </Routes>
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

describe("What Epibot knows (/conversations/notes)", () => {
  it("groups with installation first, links live subjects, marks gone subjects, and filters with search", async () => {
    const user = userEvent.setup();
    stubApi();
    mount("notes");

    const region = await screen.findByRole("region", { name: "Notes" });
    const sections = within(region).getAllByRole("region");
    const [firstSec, secondSec, thirdSec] = sections;
    if (!firstSec || !secondSec || !thirdSec) throw new Error("expected 3 subject groups");
    // Installation group comes first, then git1, then removed old-box.
    expect(firstSec).toHaveAccessibleName("The installation");
    expect(secondSec).toHaveAccessibleName("git1");
    expect(thirdSec).toHaveAccessibleName("old-box");

    // Live host links to its page; gone host has no link and carries the Removed mark.
    expect(screen.getByRole("link", { name: "git1" })).toHaveAttribute("href", "/hosts/git1");
    expect(screen.queryByRole("link", { name: "old-box" })).toBeNull();
    expect(within(thirdSec).getByText("Removed")).toBeInTheDocument();

    // Folded sources open and link to /incidents/N and /knowledge/N.
    await user.click(screen.getByText("2 sources"));
    expect(screen.getByRole("link", { name: "git1 http down" })).toHaveAttribute("href", "/incidents/15");
    expect(screen.getByRole("link", { name: "Sunday backup schedule" })).toHaveAttribute("href", "/knowledge/3");

    // Search filters across text and subject names.
    const search = screen.getByRole("searchbox", { name: "Search" });
    await user.type(search, "Wednesday");
    expect(screen.getByText("Planned updates happen on Wednesday nights.")).toBeInTheDocument();
    expect(screen.queryByText(/Drops briefly/)).toBeNull();
  });

  it("confirms a tentative note", async () => {
    const user = userEvent.setup();
    const calls = stubApi({
      onWrite: (method, path) => {
        if (method === "POST" && path === "/agent/notes/1/confirm") {
          return { status: 200, json: { ...baseNotes[0], state: "settled", confirmed_by: "ana" } };
        }
        return undefined;
      },
    });
    mount("notes");

    const confirmBtn = await screen.findByRole("button", { name: "Confirm" });
    await user.click(confirmBtn);
    // The version the person read goes with it: a night may have corrected the text since.
    await waitFor(() => {
      const post = calls.find((c) => c.method === "POST" && c.path === "/agent/notes/1/confirm");
      expect(post?.headers["if-match"]).toBe("1");
    });
  });

  it("reads the notes again when a note changed since they were read, so the next press carries the new version", async () => {
    const user = userEvent.setup();
    const calls = stubApi({
      onWrite: (method, path) => (method === "POST" && path === "/agent/notes/1/confirm" ? { status: 409, json: { code: "version_conflict", message: "It changed." } } : undefined),
    });
    mount("notes");
    await user.click(await screen.findByRole("button", { name: "Confirm" }));
    expect(await screen.findByText("It changed.")).toBeInTheDocument();
    const reads = () => calls.filter((c) => c.method === "GET" && c.path.startsWith("/agent/notes")).length;
    await waitFor(() => expect(reads()).toBeGreaterThan(1));
  });

  it("puts the keyboard in the form that opens, and back on its button when it closes", async () => {
    const user = userEvent.setup();
    stubApi();
    mount("notes");
    await user.click(await screen.findByRole("button", { name: "Write a note" }));
    expect(screen.getByRole("textbox", { name: "Note" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getByRole("button", { name: "Write a note" })).toHaveFocus();
  });

  it("restores an archived note by confirming it at the version read", async () => {
    const user = userEvent.setup();
    const archived: Note = { ...(baseNotes[2] as Note), id: 9, state: "archived", why_archived: "subject_gone", version: 6 };
    const calls = stubApi({
      notes: { notes: [archived], counts: { settled: 0, tentative: 0, archived: 1 } },
      onWrite: (method, path) => (method === "POST" && path === "/agent/notes/9/confirm" ? { status: 200, json: { ...archived, state: "settled" } } : undefined),
    });
    mount("notes");

    await user.click(await screen.findByRole("button", { name: /Archived/ }));
    await user.click(await screen.findByRole("button", { name: "Restore" }));
    await waitFor(() => {
      const post = calls.find((c) => c.method === "POST" && c.path === "/agent/notes/9/confirm");
      expect(post?.headers["if-match"]).toBe("6");
    });
  });

  it("blocks saving when a note is edited past the 300-character limit and saves once trimmed", async () => {
    const user = userEvent.setup();
    const calls = stubApi({
      onWrite: (method, path, body) => {
        if (method === "PATCH" && path === "/agent/notes/2") {
          return { status: 200, json: { ...baseNotes[1], text: (body as { text: string }).text, version: 5 } };
        }
        return undefined;
      },
    });
    mount("notes");

    const editBtns = await screen.findAllByRole("button", { name: "Edit" });
    const firstEdit = editBtns[0];
    if (!firstEdit) throw new Error("expected an Edit button");
    await user.click(firstEdit);

    const textarea = screen.getByRole("textbox", { name: "Note" });
    await user.clear(textarea);
    await user.click(textarea);
    await user.paste("x".repeat(301));

    expect(screen.getByText("301 / 300")).toBeInTheDocument();
    expect(screen.getByText("Use at most 300 characters.")).toBeInTheDocument();
    const saveBtn = screen.getByRole("button", { name: "Save" });
    expect(saveBtn).toBeDisabled();
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);

    await user.type(textarea, "{Backspace}");
    expect(screen.getByText("300 / 300")).toBeInTheDocument();
    expect(saveBtn).toBeEnabled();
    await user.click(saveBtn);

    await waitFor(() => {
      const patch = calls.find((c) => c.method === "PATCH" && c.path === "/agent/notes/2");
      expect(patch?.body).toEqual({ text: "x".repeat(300) });
      expect(patch?.headers["if-match"]).toBe("4");
    });
  });

  it("deletes a note only after the house Confirm dialog is confirmed", async () => {
    const user = userEvent.setup();
    const calls = stubApi();
    mount("notes");

    const menuButtons = await screen.findAllByRole("button", { name: /More for/ });
    const firstMenu = menuButtons[0];
    if (!firstMenu) throw new Error("expected a row menu button");
    await user.click(firstMenu);
    await user.click(screen.getByRole("button", { name: "Delete" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Delete this note?")).toBeInTheDocument();
    // Cancelling sends no DELETE request.
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);

    // Reopen and confirm deletion.
    await user.click(firstMenu);
    await user.click(screen.getByRole("button", { name: "Delete" }));
    const dialog2 = await screen.findByRole("dialog");
    await user.click(within(dialog2).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(calls.some((c) => c.method === "DELETE" && c.path === "/agent/notes/2")).toBe(true));
  });

  it("shows no write or mutation actions to a viewer", async () => {
    stubApi({ role: "viewer" });
    mount("notes");

    expect(await screen.findByText(/Drops briefly every Sunday/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Confirm" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Write a note" })).toBeNull();
    expect(screen.queryByRole("button", { name: /More for/ })).toBeNull();
  });

  it("draws empty states when mode is off and when mode is on with no night yet, and paginates 300 notes", async () => {
    stubApi({
      notes: { notes: [], counts: { settled: 0, tentative: 0, archived: 0 } },
      nights: { nights: [], studying: false, next: null, can_study: true, why_not: null },
    });
    mount("notes");
    expect(await screen.findByText(/Learning mode is off/)).toBeInTheDocument();
    cleanup();

    stubApi({
      notes: { notes: [], counts: { settled: 0, tentative: 0, archived: 0 } },
      nights: { nights: [], studying: false, next: "2026-12-18T03:00:00Z", can_study: true, why_not: null },
    });
    mount("notes");
    expect(await screen.findByText(/will study on its first night/)).toBeInTheDocument();
    cleanup();

    const many: Note[] = Array.from({ length: 300 }, (_, i) => ({
      id: i + 1,
      subject: `host:node-${String(i + 1).padStart(3, "0")}`,
      subject_name: `node-${String(i + 1).padStart(3, "0")}`,
      text: `Observed pattern #${i + 1}`,
      kind: "fact",
      state: "settled",
      written_by: "agent",
      pinned: false,
      seen: 3,
      last_seen: "2026-12-13",
      updated_at: "2026-12-14T03:00:00Z",
      version: 1,
    }));
    stubApi({ notes: { notes: many, counts: { settled: 300, tentative: 0, archived: 0 } } });
    mount("notes");
    expect(await screen.findByText("Showing 100 of 300 notes")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show 100 more" })).toBeInTheDocument();
  });
});

describe("Nights (/conversations/nights)", () => {
  it("lists nights with results, plain-language reasons, Undo with Confirm, and Study now for admins", async () => {
    const user = userEvent.setup();
    const nights: Night[] = [
      ...baseNights.nights,
      {
        id: 18,
        kind: "now",
        state: "done",
        due_at: "2026-12-12T10:00:00Z",
        ended_at: "2026-12-12T10:05:00Z",
        started_at: "2026-12-12T10:00:00Z",
        tokens: 800,
        counts: { added: 0, joined: 0, corrected: 0, archived: 0, refused: 0, skipped: 0 },
        can_undo: false,
      },
    ];
    const calls = stubApi({ role: "admin", nights: { ...baseNights, nights } });
    mount("nights");

    expect(await screen.findByText("2 new, 1 corrected")).toBeInTheDocument();
    expect(screen.getByText("Nothing new")).toBeInTheDocument();
    expect(screen.getByText(/reached the token ceiling for one night/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Undo" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Undo this night's study?")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/agent/nights/20/undo")).toBe(true));

    await user.click(screen.getByRole("button", { name: "Study now" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/agent/nights")).toBe(true));
  });

  it("hides Study now and Undo from a viewer", async () => {
    stubApi({ role: "viewer" });
    mount("nights");

    expect(await screen.findByText("2 new, 1 corrected")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Study now" })).toBeNull();
  });
});

// The cards of the weekly study (spec 115): what waits is a whole card, what was decided one line.
describe("Proposals (/conversations/proposals)", () => {
  const proposals: ProposalsResponse = {
    waiting: 1,
    proposals: [
      { id: 7, action: "accept_rewrites", says: "Accept the AI rewrites.", state: "waiting", items: 1, created_at: "2026-12-20T06:05:00Z", expires_at: "2026-12-27T06:05:00Z" },
      { id: 4, action: "POST /knowledge/{id}/archive", says: "Archive an entry.", state: "declined", items: 3, created_at: "2026-12-13T06:05:00Z", expires_at: "2026-12-20T06:05:00Z", decided_by: "bia" },
    ],
  };
  const plan = {
    id: 7, agent: "Epibot", action: "accept_rewrites", says: "Accept the AI rewrites.", risk: "change", note: "", secrets: [], state: "waiting",
    created_at: "2026-12-20T06:05:00Z", expires_at: "2026-12-27T06:05:00Z",
    items: [{ n: 1, name: "git1 503", args: { id: 3, rewrite: "r" }, version: "1", changes: [{ field: "title", before: "git1 503", after: "git1 answers 503 after a restart" }], chosen: true, state: "waiting" }],
  };
  it("shows the waiting card whole, to approve, and the decided ones as a line", async () => {
    const calls = stubApi({ proposals, onWrite: (method, path) => (method === "GET" && path === "/plans/7" ? { json: plan } : path === "/plans/7/decide" ? { status: 202 } : undefined) });
    mount("proposals");
    expect(await screen.findAllByText("git1 503")).not.toHaveLength(0); // its name, and what it was before
    expect(screen.getByRole("radio", { name: "Proposals (1)" })).toBeInTheDocument();
    expect(screen.getByText(/What the draft did not say/)).toBeInTheDocument();
    expect(screen.getByText("Archive 3 knowledge entries")).toBeInTheDocument();
    expect(screen.getByText("bia")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /^Approve/ }));
    await waitFor(() => expect(calls.some((c) => c.path === "/plans/7/decide" && (c.body as { approve: boolean }).approve)).toBe(true));
  });
  it("keeps the card whole when what was open settles, so its outcome stays in view", async () => {
    const live = structuredClone({ proposals, plan });
    const calls = stubApi({
      proposals: live.proposals,
      onWrite: (method, path) => {
        if (method === "GET" && path === "/plans/7") return { json: live.plan };
        if (path === "/plans/7/decide") {
          Object.assign(live.plan, { state: "done" });
          for (const it of live.plan.items) it.state = "done";
          for (const p of live.proposals.proposals) if (p.id === 7) p.state = "done";
          return { status: 202 };
        }
        return undefined;
      },
    });
    mount("proposals");
    await userEvent.click(await screen.findByRole("button", { name: /^Approve/ }));
    await waitFor(() => expect(calls.some((c) => c.path === "/plans/7/decide")).toBe(true));
    expect(await screen.findByText("1 done")).toBeInTheDocument(); // the ended card, not a line in the past list
    expect(screen.queryByRole("button", { name: /^Approve/ })).toBeNull();
  });
  it("is not there for a viewer, who reads the notes", async () => {
    const calls = stubApi({ role: "viewer", proposals });
    mount("proposals");
    expect(await screen.findByText("Planned updates happen on Wednesday nights.")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /^What it knows/ })).toBeChecked(); // the address moved to the notes, which has its tab
    expect(screen.queryByRole("radio", { name: /Proposals/ })).toBeNull();
    expect(calls.some((c) => c.path === "/agent/proposals")).toBe(false);
  });
});
