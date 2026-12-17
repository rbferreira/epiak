// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Epibot's learning mode screens (spec 115) in the browser: What Epibot knows, Nights, and the
// Learning mode section in Settings › AI. The learning API is mocked with page.route, as
// agent.spec.ts mocks the conversation API.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page, type Route } from "@playwright/test";
import { agentApi } from "./agentMock";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";
import { settle } from "./settle";

let srv: Server;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname + u.search === next);
}

async function noSeriousViolations(page: Page, where: string) {
  await settle(page);
  const r = await new AxeBuilder({ page }).analyze();
  expect(
    r.violations
      .filter((v) => v.impact === "serious" || v.impact === "critical")
      .map((v) => `${where}: ${v.id} ${v.nodes[0]?.target}`),
  ).toEqual([]);
}

const overflow = (page: Page) => page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");

interface LearningMockOpts {
  canStudy?: boolean;
  whyNot?: "no_agent" | "agent_cannot_study" | "feature_off" | null;
}

async function learningApi(page: Page, opts: LearningMockOpts = {}) {
  const canStudy = opts.canStudy ?? true;
  const whyNot = opts.whyNot ?? null;
  let notes: (Record<string, unknown> & { id: number; state: string; subject: string; version: number; sources: unknown[] })[] = [
    {
      id: 1,
      subject: "host:web1",
      subject_name: "web1",
      text: "CPU spikes briefly every Sunday at 02:00 during backup.",
      kind: "pattern",
      state: "tentative",
      written_by: "agent",
      pinned: false,
      seen: 2,
      last_seen: "2026-12-13",
      every_s: 604_800,
      updated_at: "2026-12-16T03:05:00Z",
      version: 1,
      sources: [
        { kind: "incident", ref: "15", day: "2026-12-13", name: "web1 CPU high" },
        { kind: "knowledge", ref: "3", day: "2026-12-06", name: "Sunday backup notes" },
      ],
    },
    {
      id: 2,
      subject: "installation",
      subject_name: "",
      text: "Maintenance windows run on Sunday mornings.",
      kind: "fact",
      state: "settled",
      written_by: "person",
      confirmed_by: "ana",
      pinned: true,
      seen: 0,
      updated_at: "2026-12-15T12:00:00Z",
      version: 2,
      sources: [],
    },
    {
      id: 3,
      subject: "host:retired-db",
      subject_name: "",
      text: "Hosted the old reporting database.",
      kind: "fact",
      state: "archived",
      written_by: "agent",
      pinned: false,
      seen: 5,
      last_seen: "2026-10-01",
      why_archived: "subject_gone",
      archived_at: "2026-12-01T03:00:00Z",
      updated_at: "2026-12-01T03:00:00Z",
      version: 3,
      sources: [],
    },
  ];
  let nights = [
    {
      id: 10,
      kind: "night",
      state: "done",
      due_at: "2026-12-17T03:00:00Z",
      started_at: "2026-12-17T03:00:01Z",
      ended_at: "2026-12-17T03:01:00Z",
      tokens: 18_400,
      counts: { added: 2, joined: 0, corrected: 1, archived: 0, refused: 0, skipped: 0 },
      can_undo: true,
    },
    {
      id: 9,
      kind: "general",
      state: "partial",
      why: "token_ceiling",
      due_at: "2026-12-13T03:00:00Z",
      started_at: "2026-12-13T03:00:01Z",
      ended_at: "2026-12-13T03:03:00Z",
      tokens: 200_000,
      counts: { added: 0, joined: 0, corrected: 0, archived: 0, refused: 0, skipped: 1 },
      can_undo: false,
    },
  ];
  let settings = {
    enabled: canStudy,
    hour: 3,
    weekday: 0,
    max_tokens: 200_000,
    guidance: "Ignore lab hosts.",
    version: 1,
  };
  let studying = false;
  const json = (route: Route, data: unknown, status = 200) => route.fulfill({ status, json: data });

  await agentApi(page);

  await page.route(
    (u) => u.pathname.startsWith("/api/v1/agent/notes"),
    async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const method = req.method();
      const tail = url.pathname.replace("/api/v1/agent/notes", "").split("/").filter(Boolean);

      if (tail.length === 0 && method === "GET") {
        const state = url.searchParams.get("state");
        const filtered = state ? notes.filter((n) => n.state === state) : notes.filter((n) => n.state !== "archived");
        return json(route, {
          notes: filtered,
          counts: {
            settled: notes.filter((n) => n.state === "settled").length,
            tentative: notes.filter((n) => n.state === "tentative").length,
            archived: notes.filter((n) => n.state === "archived").length,
          },
        });
      }
      if (tail.length === 0 && method === "POST") {
        const body = req.postDataJSON() as { subject: string; kind: string; text: string };
        const created = {
          id: notes.length + 1,
          subject: body.subject,
          subject_name: body.subject.startsWith("host:") ? body.subject.slice(5) : "",
          text: body.text,
          kind: body.kind,
          state: "settled",
          written_by: "person",
          confirmed_by: ADMIN,
          pinned: false,
          seen: 0,
          updated_at: new Date().toISOString(),
          version: 1,
          sources: [],
        };
        notes = [created, ...notes];
        return json(route, created, 201);
      }
      const id = Number(tail[0]);
      if (tail[1] === "confirm" && method === "POST") {
        notes = notes.map((n) => (n.id === id ? { ...n, state: "settled", confirmed_by: ADMIN, version: n.version + 1 } : n));
        return json(route, notes.find((n) => n.id === id));
      }
      if (method === "PATCH") {
        const body = req.postDataJSON() as { text?: string; pinned?: boolean };
        notes = notes.map((n) => (n.id === id ? { ...n, ...body, version: n.version + 1 } : n));
        return json(route, notes.find((n) => n.id === id));
      }
      if (method === "DELETE") {
        notes = notes.filter((n) => n.id !== id);
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({ status: 404 });
    },
  );

  await page.route("**/api/v1/agent/proposals", (route) => json(route, { proposals: [], waiting: 0 }));
  await page.route(
    (u) => u.pathname.startsWith("/api/v1/agent/nights"),
    async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const method = req.method();
      const tail = url.pathname.replace("/api/v1/agent/nights", "").split("/").filter(Boolean);

      if (tail[0] === "preview" && method === "GET") {
        return json(route, {
          material: JSON.stringify({ subject: "host:web1", checks: [{ name: "http", state: "up" }] }),
          bytes: 1280,
          groups: 2,
        });
      }
      if (tail.length === 0 && method === "GET") {
        return json(route, {
          nights,
          studying,
          next: settings.enabled && canStudy ? "2026-12-18T03:00:00Z" : null,
          can_study: canStudy,
          why_not: whyNot,
        });
      }
      if (tail.length === 0 && method === "POST") {
        studying = true;
        return route.fulfill({ status: 202 });
      }
      if (tail[1] === "undo" && method === "POST") {
        const id = Number(tail[0]);
        nights = nights.map((n) => (n.id === id ? { ...n, state: "undone", can_undo: false, undone_by: ADMIN, undone_at: new Date().toISOString() } : n));
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({ status: 404 });
    },
  );

  await page.route(
    (u) => u.pathname === "/api/v1/settings/agent-learning",
    async (route) => {
      const req = route.request();
      if (req.method() === "GET") return json(route, settings);
      if (req.method() === "PUT") {
        const body = req.postDataJSON() as typeof settings;
        settings = { ...body, version: settings.version + 1 };
        return json(route, settings);
      }
      return route.fulfill({ status: 404 });
    },
  );
}

test("notes tab, nights tab, and settings section work end to end", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "desk flow; phone layout is checked below");
  await learningApi(page);
  await login(page, "/conversations");

  // The tabs are first on the conversation screen, and lead back to it.
  await page.getByRole("radio", { name: "What it knows" }).click();
  await expect(page).toHaveURL(/\/conversations\/notes$/);
  await expect(page.getByRole("heading", { level: 1, name: "What Epibot knows" })).toBeVisible();
  await expect(page.getByText(/studies every night/)).toBeVisible();
  await expect(page.getByText("Tentative", { exact: true }).first()).toBeVisible();

  await page.getByRole("radio", { name: "Conversations" }).click();
  await expect(page.getByRole("link", { name: "New conversation" })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole("radio", { name: "What it knows" })).toBeChecked();

  // Folded sources open and link to /incidents/15 and /knowledge/3.
  await page.getByText("2 sources").click();
  await expect(page.getByRole("link", { name: "web1 CPU high" })).toHaveAttribute("href", "/incidents/15");
  await expect(page.getByRole("link", { name: "Sunday backup notes" })).toHaveAttribute("href", "/knowledge/3");

  // Confirm the tentative note.
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect(page.getByRole("button", { name: "Confirm", exact: true })).toHaveCount(0);

  // Switch to Archived view and see why the archived note was archived.
  await page.getByRole("button", { name: /Archived/ }).click();
  await expect(page.getByText("Its host or check was removed.")).toBeVisible();

  // Switch to Nights tab.
  await page.getByRole("radio", { name: "Nights" }).click();
  await expect(page).toHaveURL(/\/conversations\/nights$/);
  await expect(page.getByText("2 new, 1 corrected")).toBeVisible();
  await expect(page.getByText(/reached the token ceiling for one night/)).toBeVisible();

  // Undo asks for confirmation before undoing.
  await page.getByRole("button", { name: "Undo" }).click();
  const undoDialog = page.getByRole("dialog");
  await expect(undoDialog).toContainText("Undo this night's study?");
  await undoDialog.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByText(/Undone by/)).toBeVisible();

  // Settings › AI — Learning mode section and preview dialog.
  await page.goto(`${srv.url}/settings/ai`);
  await expect(page.getByRole("heading", { name: "Learning mode" })).toBeVisible();
  await page.getByRole("button", { name: "See what would be sent" }).click();
  const previewDialog = page.getByRole("dialog");
  await expect(previewDialog).toContainText('"subject": "host:web1"');
  await previewDialog.getByRole("button", { name: "Close" }).click();
});

test("both tabs and Settings › AI pass axe and fit 390 px in light and dark themes", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "sized by hand below");
  await learningApi(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page, "/conversations/notes");

  const paths = ["/conversations", "/conversations?new=1", "/conversations/notes", "/conversations/nights", "/conversations/proposals", "/settings/ai"];
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    for (const path of paths) {
      await page.goto(srv.url + path);
      await page.waitForTimeout(300);
      expect(await overflow(page), `${scheme} ${path}`).toBeLessThanOrEqual(0);
      if (path.startsWith("/conversations")) await expect(page.getByRole("radio", { checked: true }).first(), path).toBeInViewport({ ratio: 1 });
      await noSeriousViolations(page, `${scheme} ${path}`);
    }
  }
});
