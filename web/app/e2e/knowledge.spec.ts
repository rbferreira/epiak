// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The knowledge base in the browser (spec 009, T033): a real incident writes a draft, a person
// confirms what fixed it, and the next incident shows it; search, copy context, axe.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as NetServer } from "node:net";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let send: (method: string, path: string, data?: unknown) => Promise<unknown>;
let port = 0;
let service: NetServer | null = null;

// The service a TCP check watches: up while listening.
async function up() {
  const s = createServer((c) => c.destroy());
  await new Promise<void>((resolve) => s.listen(port, "127.0.0.1", resolve));
  service = s;
}
async function down() {
  await new Promise<void>((resolve) => (service ? service.close(() => resolve()) : resolve()));
  service = null;
}

type Incident = { id: number; state: string };

async function outage(): Promise<number> {
  const before = new Set(((await send("GET", "/incidents?state=all")) as Incident[]).map((i) => i.id));
  await down();
  return waitFor(async () => ((await send("GET", "/incidents?state=open")) as Incident[]).find((i) => !before.has(i.id))?.id);
}

test.beforeAll(async () => {
  test.setTimeout(180_000);
  srv = await start();
  ({ send } = await session(srv.url));
  const free = createServer();
  await new Promise<void>((resolve) => free.listen(0, "127.0.0.1", resolve));
  port = (free.address() as { port: number }).port;
  await new Promise<void>((resolve) => free.close(() => resolve()));
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", labels: { role: "web" }, ping: false });
  await up();
  await send("POST", "/checks", { host: "web1", name: "svc", type: "tcp", params: { port }, interval_s: 10, confirm_s: 0 });
  await send("POST", "/knowledge", {
    type: "runbook",
    title: "Web tier runbook",
    subjects: ["label:role=web"],
    fields: { when: "a web host fails", url: "https://wiki.example.com/web" },
  });
});

test.afterAll(async () => {
  await down();
  await srv?.stop();
});

async function login(page: Page, path: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(path)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(new RegExp(path + "$"));
}

test("a draft from a real incident, confirmed, shows the next time", async ({ page }) => {
  test.setTimeout(180_000);
  test.skip(test.info().project.name !== "phone", "the incident flow is designed for a phone");
  // Taken, so it writes a draft however short it was (ADR-0015, the filter).
  const first = await outage();
  await send("POST", `/incidents/${first}/ack`);
  await up();
  await waitFor(async () => ((await send("GET", `/incidents/${first}`)) as Incident).state === "resolved" || undefined);
  await waitFor(async () => ((await send("GET", "/knowledge?status=draft")) as { total: number }).total || undefined);

  await login(page, `/incidents/${first}`);
  const section = page.getByRole("region", { name: /what we know|o que sabemos/i });
  await expect(section.getByText(/what fixed it\?|o que resolveu\?/i)).toBeVisible();
  await section.getByLabel(/^fix$|^correção$/i).fill("restart the svc daemon");
  await section.getByRole("button", { name: /^confirm$|^confirmar$/i }).click();
  await expect(section.getByText("restart the svc daemon").first()).toBeVisible();

  const next = await outage();
  await page.goto(`${srv.url}/incidents/${next}`);
  const again = page.getByRole("region", { name: /what we know|o que sabemos/i });
  await expect(again.getByText(/last time|da última vez/i)).toBeVisible();
  await expect(again.getByText("restart the svc daemon").first()).toBeVisible();
  await expect(again.getByRole("link", { name: "Web tier runbook" }).first()).toHaveAttribute("href", "https://wiki.example.com/web");
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
  await up();
});

test("search, the entry page and copy context", async ({ page, context }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: srv.url });
  await send("POST", "/knowledge", { type: "note", title: "Janela de manutenção do NAS", subjects: ["host:nas"] });
  await login(page, "/knowledge");
  await page.goto(`${srv.url}/knowledge?view=library`);
  await expect(page.getByRole("button", { name: /^library|^biblioteca/i })).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("searchbox", { name: /search|buscar/i }).fill("manutencao");
  await page.getByRole("searchbox", { name: /search|buscar/i }).press("Enter");
  await expect(page).toHaveURL(/q=manutencao/);
  await page.getByRole("link", { name: /Janela de manutenção do NAS/ }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Janela de manutenção do NAS");
  for (const tab of ["/knowledge", "/knowledge?view=drafts", page.url().replace(srv.url, "")]) {
    await page.goto(srv.url + tab);
    await expect(page.getByText(/loading|carregando/i)).toHaveCount(0);
    await settle(page);
    const a11y = await new AxeBuilder({ page }).analyze();
    expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical"), tab).toEqual([]);
  }

  await page.goto(`${srv.url}/hosts/web1`);
  await page.getByRole("button", { name: /copy context|copiar contexto/i }).click();
  await expect(page.getByText(/context copied|contexto copiado/i)).toBeVisible();
  const copied = await page.evaluate<string>("navigator.clipboard.readText()");
  expect(copied.startsWith("<!-- epiak.context/v1 -->")).toBe(true);
  expect(copied).toContain("Web tier runbook");
});

// Spec 084: the drafts open first, a row is two lines, and the pile goes in one selection.
test("the drafts open first and many are discarded in one step", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  for (const title of ["Draft one", "Draft two", "Draft three"]) {
    await send("POST", "/knowledge", { type: "note", title, status: "draft", subjects: ["host:web1"] });
  }
  await login(page, "/knowledge");
  await expect(page.getByRole("button", { name: /^drafts waiting for you|^rascunhos esperando/i })).toHaveAttribute("aria-pressed", "true");
  const rows = page.getByRole("row").filter({ hasText: /Draft (one|two|three)/ });
  await expect(rows).toHaveCount(3);
  for (const row of await rows.all()) {
    const box = await row.boundingBox();
    expect(box?.height ?? 999).toBeLessThanOrEqual(64);
  }
  await page.getByRole("checkbox", { name: /select every draft|selecionar todos os rascunhos/i }).check();
  await page.getByRole("button", { name: /^discard 3 drafts|^descartar 3 rascunhos/i }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("Draft two")).toBeVisible();
  await dialog.getByRole("button", { name: /discard 3 drafts|descartar 3 rascunhos/i }).click();
  await expect(dialog).toHaveCount(0); // while it is open the rest of the page is hidden from the roles, and "no rows" would mean nothing
  await expect(rows).toHaveCount(0);
  await expect.poll(async () => ((await send("GET", "/knowledge?status=draft")) as { total: number }).total).toBe(0);
  // The library kept what was confirmed, and the view is in the address.
  await page.getByRole("button", { name: /^all\b|^tudo\b/i }).click();
  await expect(page).toHaveURL(/view=all/);
  await expect(page.getByRole("link", { name: "Web tier runbook" })).toBeVisible();
});

// Spec 084, SC-003: the production queue was 128 drafts. One selection takes all of them, and the
// count is on the button before anything is confirmed.
test("every one of 128 drafts is discarded by one selection and one confirmation", async ({ page }) => {
  test.setTimeout(180_000);
  test.skip(test.info().project.name !== "desktop", "once is enough");
  const slow = expect.configure({ timeout: 30_000 }); // 128 rows, and the lab shares its cores with the other specs
  for (let i = 0; i < 128; i += 8) {
    await Promise.all(
      Array.from({ length: 8 }, (_, j) => send("POST", "/knowledge", { type: "note", title: `Stale draft ${i + j}`, status: "draft", subjects: ["host:web1"] })),
    );
  }
  expect(((await send("GET", "/knowledge?status=draft&limit=1")) as { total: number }).total).toBe(128);
  await login(page, "/knowledge");
  await slow(page.getByRole("link", { name: /^Stale draft/ })).toHaveCount(128); // all of them are on the screen
  await page.getByRole("checkbox", { name: /select every draft|selecionar todos os rascunhos/i }).check();
  await slow(page.getByText(/^128 drafts selected|^128 rascunhos selecionados/)).toBeVisible();
  await page.getByRole("button", { name: /^discard 128 drafts|^descartar 128 rascunhos/i }).click();
  const dialog = page.getByRole("dialog");
  await slow(dialog.getByRole("heading")).toContainText("128");
  await dialog.getByRole("button", { name: /discard 128 drafts|descartar 128 rascunhos/i }).click();
  await slow(dialog).toHaveCount(0);
  await slow(page.getByRole("link", { name: /^Stale draft/ })).toHaveCount(0);
  await expect.poll(async () => ((await send("GET", "/knowledge?status=draft&limit=1")) as { total: number }).total, { timeout: 30_000 }).toBe(0);
});

// A failed read says so: the screen is neither "loading" for ever nor an empty library.
test("a failed summary does not hold the screen, and a failed list is not an empty list", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await page.route("**/api/v1/knowledge/summary", (route) => route.fulfill({ status: 500, json: { error: { code: "internal" } } }));
  await login(page, "/knowledge");
  await expect(page.getByText(/loading|carregando/i)).toHaveCount(0);
  await expect(page.getByRole("button", { name: /^library|^biblioteca/i })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("link", { name: "Web tier runbook" })).toBeVisible();

  await page.unroute("**/api/v1/knowledge/summary");
  await page.route(/\/api\/v1\/knowledge\?/, (route) => route.fulfill({ status: 500, json: { error: { code: "internal" } } }));
  await page.goto(`${srv.url}/knowledge?view=library`);
  await expect(page.getByRole("alert").first()).toBeVisible();
  await expect(page.getByRole("button", { name: /try again|tentar de novo/i })).toBeVisible();
  await expect(page.getByText(/no draft is waiting|nothing in the library yet|nothing known yet|nenhum rascunho|nada na biblioteca|nada conhecido/i)).toHaveCount(0);
});
