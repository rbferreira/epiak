// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 010 in the browser: Settings › AI, the probable cause on an incident with its rating, and
// rewriting a draft, against a fake OpenAI-compatible provider; axe on each screen.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as HTTPServer } from "node:http";
import type { AddressInfo } from "node:net";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let fake: HTTPServer;
let fakeURL: string;
let send: Awaited<ReturnType<typeof session>>["send"];
let incident: number;
let draft: number;

const cause = "The port is closed because nothing listens on it since web1 was added.";

// The fake answers each feature as a model would: plain text for the cause, JSON for a rewrite.
function answer(system: string): string {
  if (system.includes('"title"')) return JSON.stringify({ title: "NAS drops off the network", body: "The NIC hangs after a firmware update.", symptom: "no reply to ping", fix: "reboot the NIC" });
  if (system.includes("postmortem")) return JSON.stringify({ summary: "web1's port was closed." });
  if (system.includes("single word")) return "ok";
  return cause;
}

test.beforeAll(async () => {
  fake = createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      const msg = JSON.parse(body || "{}") as { messages?: { content: string }[] };
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ model: "fake-1", choices: [{ message: { content: answer(msg.messages?.[0]?.content ?? "") } }], usage: { prompt_tokens: 120, completion_tokens: 30 } }));
    });
  });
  await new Promise<void>((r) => fake.listen(0, "127.0.0.1", r));
  fakeURL = `http://127.0.0.1:${(fake.address() as AddressInfo).port}/v1`;

  srv = await start();
  ({ send } = await session(srv.url));
  await send("PUT", "/ai/provider", { kind: "openai", base_url: fakeURL, model: "fake-1", key: "sk-e2e" });
  const features = (await send("GET", "/ai/features")) as { feature: string; version: number }[];
  for (const f of features.filter((x) => x.feature !== "incident_summary")) {
    await send("PUT", `/ai/features/${f.feature}`, { enabled: true }, { "If-Match": String(f.version) });
  }
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  incident = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number }[])[0]?.id);
  await waitFor(async () => ((await send("GET", `/incidents/${incident}`)) as { probable_cause: { model_text: string | null } | null }).probable_cause?.model_text ?? undefined);
  draft = ((await send("POST", "/knowledge", { type: "resolution", title: "nas down", status: "draft", subjects: ["host:web1"], fields: { symptom: "no ping", fix: "reboot nic" } })) as { id: number }).id;
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => {
  await srv?.stop();
  fake?.close();
});

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

async function noSeriousViolations(page: Page, where: string) {
  await settle(page);
  const r = await new AxeBuilder({ page }).analyze();
  const serious = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${where}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
}

test("story 2: the provider is tested and a feature shows what it would send before it is switched on", async ({ page }) => {
  await login(page, "/settings/ai");
  await expect(page.getByRole("heading", { level: 1, name: "AI" })).toBeVisible();
  await expect(page.getByText("Key", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Test" }).click();
  await expect(page.getByRole("status").filter({ hasText: /fake-1 answered in \d+ ms with 150 tokens/ })).toBeVisible();

  const summary = page.locator('[data-feature="incident_summary"]');
  await expect(summary.getByText(/Open "What would be sent" before switching it on/)).toBeVisible();
  await summary.getByRole("button", { name: "What would be sent" }).click();
  const request = summary.getByRole("region", { name: /Request of Incident summary/ });
  await expect(request).toContainText('"model": "fake-1"');
  await expect(request).toContainText("Answer in English.");
  // Switching a feature on stays in the draft until Save in the screen's single SaveBar.
  await summary.getByRole("checkbox", { name: "Incident summary" }).click();
  await expect(summary.getByRole("checkbox", { name: "Incident summary" })).toBeChecked();
  const bar = page.getByRole("group", { name: "Save or discard" });
  await expect(bar).toContainText("1 change not saved: Incident summary.");
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(bar.getByText("Saved", { exact: true })).toBeVisible();
  await expect(page.getByRole("table")).toContainText("Probable cause");
  await noSeriousViolations(page, "settings ai");
});

test("every switch on the screen is a switch, never a tall square with its knob in a corner (#393)", async ({ page }) => {
  await login(page, "/settings/ai");
  const switches = page.locator('input[type="checkbox"]');
  await expect(switches.first()).toBeVisible();
  const boxes = await switches.evaluateAll((els) =>
    els
      .filter((e) => e.getClientRects().length > 0)
      .map((e) => {
        const r = e.getBoundingClientRect();
        return { width: r.width, height: r.height };
      }),
  );
  expect(boxes.length).toBeGreaterThan(3);
  for (const b of boxes) {
    expect(b.width, "a switch is wider than it is high").toBeGreaterThan(b.height);
    expect(b.height).toBeLessThanOrEqual(30);
  }
});

test("stories 1 and 3: the model's cause on the incident, with the rules' facts, rated", async ({ page }) => {
  await login(page, `/incidents/${incident}`);
  const block = page.getByRole("region", { name: "Probable cause" });
  await expect(block).toContainText(cause);
  await expect(block).toContainText("Written by fake-1");
  await expect(block).toContainText(/web1 added by admin/);
  await block.getByRole("button", { name: "Yes, this was the cause" }).click();
  await expect(block).toContainText("admin said this was the cause");
  await expect(block.getByRole("button", { name: "Yes, this was the cause" })).toHaveAttribute("aria-pressed", "true");
  await noSeriousViolations(page, "incident cause");
});

// Spec 105, US3: structured probable cause shows summary and optional check_first upfront and folds
// claims with their counts behind a <details> line that opens.
test("structured probable cause shows check_first and folds reasoning until opened", async ({ page }) => {
  await page.route(`**/api/v1/incidents/${incident}`, async (route) => {
    const response = await route.fetch();
    const data = (await response.json()) as Record<string, unknown>;
    const existing = (data.probable_cause as Record<string, unknown> | null) ?? {};
    data.probable_cause = {
      ...existing,
      found_at: (existing.found_at as string | undefined) ?? "2026-12-02T16:10:00Z",
      candidates: (existing.candidates as unknown[] | undefined) ?? [],
      model: "fake-1",
      model_text: "Abrupt loss of network path to web1.",
      model_at: "2026-12-02T16:10:46Z",
      model_answer: {
        summary: "Abrupt loss of network path to web1, not resource exhaustion.",
        check_first: "Verify the uplink firmware version between switch-floor2 and switch-core.",
        confidence: "medium",
        claims: [
          {
            text: "Metrics stopped arriving seven minutes before the incident opened.",
            facts: [
              { id: "event:1", kind: "event", at: "2026-12-02T19:07:00Z", text: "19:07 UTC incident opened" },
              { id: "object:host:web1", kind: "object", at: null, text: "host web1 is down" },
            ],
          },
          {
            text: "A prior resolution on the same host points to mismatched switch firmware.",
            facts: [{ id: "knowledge:50", kind: "knowledge", at: null, text: "#50 web1: no reply to ping" }],
          },
        ],
        dropped: 0,
        structured: true,
        model: "fake-1",
        at: "2026-12-02T16:10:46Z",
      },
    };
    await route.fulfill({ response, json: data });
  });
  await login(page, `/incidents/${incident}`);
  const block = page.getByRole("region", { name: "Probable cause" });
  await expect(block.getByText("Abrupt loss of network path to web1, not resource exhaustion.")).toBeVisible();
  await expect(block.getByText("What to check first:")).toBeVisible();
  await expect(block.getByText("Verify the uplink firmware version between switch-floor2 and switch-core.")).toBeVisible();
  await expect(block.getByText("Fairly sure")).toBeVisible();

  const summary = block.locator("details summary");
  await expect(summary).toContainText("See reasoning and evidence");
  await expect(summary).toContainText("2 points · 3 facts");
  await expect(block.getByText("Metrics stopped arriving seven minutes before the incident opened.")).toBeHidden();

  await summary.click();
  await expect(block.getByText("Metrics stopped arriving seven minutes before the incident opened.")).toBeVisible();
  await expect(block.getByText("A prior resolution on the same host points to mismatched switch firmware.")).toBeVisible();
  await expect(block.getByRole("link", { name: "#50 web1: no reply to ping" })).toBeVisible();
  await noSeriousViolations(page, "incident cause structured");
});

test("story 4: a draft rewritten by the model, compared, and taken", async ({ page }) => {
  await login(page, `/knowledge/${draft}`);
  await page.getByRole("button", { name: "Rewrite with AI" }).click();
  await expect(page.getByText("Proposed by fake-1")).toBeVisible();
  await expect(page.getByText("NAS drops off the network")).toBeVisible();
  await noSeriousViolations(page, "rewrite");
  await page.getByRole("button", { name: "Use the proposal" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "NAS drops off the network" })).toBeVisible();
  await expect(page.getByText(/To review|draft/i).first()).toBeVisible();
});

test("story 5: the MCP server is switched on, with its address", async ({ page }) => {
  await login(page, "/settings/ai");
  const mcp = page.getByRole("region", { name: "MCP server" });
  await mcp.getByRole("checkbox", { name: "Answer MCP clients" }).click();
  await expect(mcp.getByRole("checkbox", { name: "Answer MCP clients" })).toBeChecked();
  const bar = page.getByRole("group", { name: "Save or discard" });
  await expect(bar).toContainText("1 change not saved: Answer MCP clients.");
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(bar.getByText("Saved", { exact: true })).toBeVisible();
  await expect(mcp.getByRole("textbox", { name: "Address" })).toHaveValue(/\/api\/v1\/mcp$/);
});
