// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The incidents page as a list whose views are counters (spec 105, DESIGN.md §4 "Pages"): it opens
// on Open, each counter is a view kept in the address, the search and the severity narrow every
// view, All shows the two groups, the Timeline keeps its cards, nothing scrolls sideways at 390 px.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as NetServer } from "node:net";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let send: (method: string, path: string, data?: unknown) => Promise<unknown>;
let port = 0;
let service: NetServer | null = null;

type Incident = { id: number; root_name: string; state: string; acknowledged_by: string | null };

test.beforeAll(async () => {
  test.setTimeout(180_000);
  srv = await start();
  ({ send } = await session(srv.url));
  const free = createServer();
  await new Promise<void>((resolve) => free.listen(0, "127.0.0.1", resolve));
  port = (free.address() as { port: number }).port;
  await new Promise<void>((resolve) => free.close(() => resolve()));
  for (const name of ["alpha", "beta", "gamma"]) await send("POST", "/hosts", { name, address: "127.0.0.1", ping: false });
  // Nothing listens on ports 1 and 2: a high incident nobody takes, and a medium one somebody takes.
  await send("POST", "/checks", { host: "alpha", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0, severity: "high" });
  await send("POST", "/checks", { host: "beta", name: "shut", type: "tcp", params: { port: 2 }, interval_s: 10, confirm_s: 0, severity: "medium" });
  // gamma's service is down, then comes back: a critical incident resolved in the period.
  const check = { host: "gamma", name: "svc", type: "tcp", params: { port }, interval_s: 10, confirm_s: 0, recover_s: 0, severity: "critical" };
  await send("POST", "/checks", { ...check, flapping: false, micro_outages: false });
  const open = await waitFor(async () => {
    const all = (await send("GET", "/incidents?state=open")) as Incident[];
    return ["alpha", "beta", "gamma"].every((h) => all.some((i) => i.root_name.startsWith(h))) ? all : undefined;
  });
  const beta = open.find((i) => i.root_name.startsWith("beta")) as Incident;
  const gamma = open.find((i) => i.root_name.startsWith("gamma")) as Incident;
  await send("POST", `/incidents/${beta.id}/ack`);
  service = createServer((c) => c.destroy());
  await new Promise<void>((resolve) => service?.listen(port, "127.0.0.1", resolve));
  const resolved = await waitFor(async () => {
    const i = (await send("GET", `/incidents/${gamma.id}`)) as Incident & { resolved_at?: string };
    return i.state === "resolved" ? i : undefined;
  });
  // The page asks for what was resolved up to the current minute (its cache key is minute-precise):
  // let the minute of the resolution pass.
  const at = resolved.resolved_at ? Date.parse(resolved.resolved_at) : Date.now();
  await new Promise((r) => setTimeout(r, Math.max(0, Math.ceil(at / 60_000) * 60_000 - Date.now()) + 1_000));
});

test.afterAll(async () => {
  await new Promise<void>((resolve) => (service ? service.close(() => resolve()) : resolve()));
  await srv?.stop();
});

async function login(page: Page, path: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(path)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(/\/incidents/);
}

const views = (page: Page) => page.getByRole("group", { name: "Views of the incidents" });
const counter = (page: Page, name: string) => views(page).getByRole("button", { name: new RegExp(`^${name}`) });
const cards = (page: Page, region: string) => page.getByRole("region", { name: region, exact: true }).locator("li[data-severity]");
const resolvedRows = (page: Page, region: string) => page.getByRole("region", { name: region, exact: true }).locator('li[data-rule="resolved"]');

test("opens on Open with its count, and each counter is a view the address and the back button keep", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  const open = (await send("GET", "/incidents?state=open")) as Incident[];
  await login(page, "/incidents");
  await expect(views(page).getByRole("button")).toHaveCount(4);
  await expect(counter(page, "Open")).toHaveAttribute("aria-pressed", "true");
  await expect(counter(page, "Open")).toHaveText(new RegExp(`^Open\\s*${open.length}\\s*1 high · 1 medium$`));
  // Its number and rule are in the colour of the worst severity open.
  await expect(counter(page, "Open")).toHaveAttribute("data-alert", "high");
  await expect(counter(page, "Resolved")).toHaveText(/^Resolved\s*1\s*in the last 7 days$/);
  await expect(counter(page, "All")).toHaveText(new RegExp(`^All\\s*${open.length + 1}\\D`));
  await expect(cards(page, "Open")).toHaveCount(open.length);
  // The period is offered only where resolved incidents are shown.
  await expect(page.getByRole("button", { name: "Last 7 days", exact: true })).toHaveCount(0);

  await counter(page, "Resolved").click();
  await expect(page).toHaveURL(/[?&]view=resolved/);
  await expect(counter(page, "Resolved")).toHaveAttribute("aria-pressed", "true");
  await expect(resolvedRows(page, "Resolved")).toHaveCount(1);
  await expect(resolvedRows(page, "Resolved")).toContainText("gamma");
  await expect(page.getByRole("button", { name: "Last 7 days", exact: true })).toBeVisible();

  await page.goBack();
  await expect(page).not.toHaveURL(/view=/);
  await expect(counter(page, "Open")).toHaveAttribute("aria-pressed", "true");
  await expect(cards(page, "Open")).toHaveCount(open.length);
});

test("the severity narrows the open cards, with its words capitalised", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await login(page, "/incidents");
  await expect(cards(page, "Open")).toHaveCount(2);
  const choice = page.getByRole("radiogroup", { name: "Severity" });
  await choice.getByRole("radio", { name: "Medium", exact: true }).click();
  await expect(page).toHaveURL(/severity=medium/);
  await expect(cards(page, "Open")).toHaveCount(1);
  await expect(cards(page, "Open")).toContainText("beta");
  // The counters count everything; only the list under them is narrowed.
  await expect(counter(page, "Open")).toHaveText(/^Open\s*2\s*1 high · 1 medium$/);
  await page.getByRole("searchbox", { name: "Search by name" }).fill("alpha");
  await expect(page.getByRole("region", { name: "Open", exact: true })).toContainText("Nothing matches the search.");
});

test("All shows the open and the resolved in two groups with their counts", async ({ page }) => {
  await login(page, "/incidents?view=all");
  await expect(counter(page, "All")).toHaveAttribute("aria-pressed", "true");
  const all = page.getByRole("region", { name: "All", exact: true });
  await expect(all.getByRole("heading", { name: /^Open\s+2$/ })).toBeVisible();
  await expect(all.getByRole("heading", { name: /^Resolved in the last 7 days\s+1$/ })).toBeVisible();
  await expect(cards(page, "All")).toHaveCount(2);
  await expect(resolvedRows(page, "All")).toHaveCount(1);
  // The open group comes first.
  const headings = await all.getByRole("heading").allTextContents();
  expect(headings[0]).toMatch(/^Open/);
  // The old address that listed both still does.
  await page.goto(`${srv.url}/incidents?state=all`);
  await expect(counter(page, "All")).toHaveAttribute("aria-pressed", "true");
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await settle(page);
    const a11y = await new AxeBuilder({ page }).analyze();
    expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${scheme}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
  }
});

test("the Timeline keeps its cards; the counters stay, and one goes back to the list", async ({ page }) => {
  await login(page, "/incidents");
  await page.getByRole("radiogroup", { name: "View" }).getByRole("radio", { name: "Timeline" }).click();
  await expect(page).toHaveURL(/view=timeline/);
  await expect(page.locator("li[data-side]").first()).toBeVisible();
  await expect(views(page).locator('[aria-pressed="true"]')).toHaveCount(0);
  await expect(counter(page, "Resolved")).toHaveText(/^Resolved\s*1\D/);
  await counter(page, "Resolved").click();
  await expect(page).toHaveURL(/view=resolved/);
  await expect(page.locator("li[data-side]")).toHaveCount(0);
  await expect(resolvedRows(page, "Resolved")).toHaveCount(1);
});

test("at 390 px nothing scrolls sideways, in any view", async ({ page }) => {
  test.skip(test.info().project.name !== "phone", "a phone");
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page, "/incidents");
  for (const v of ["", "?view=nobody", "?view=resolved", "?view=all", "?view=timeline"]) {
    await page.goto(`${srv.url}/incidents${v}`);
    await expect(views(page)).toBeVisible();
    await settle(page);
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect([v, overflow <= 0]).toEqual([v, true]);
  }
  // The counters two by two.
  const boxes = await views(page).getByRole("button").evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().top)));
  expect(new Set(boxes).size).toBe(2);
});

// Last: it takes the incident nobody had.
test("Nobody on it shows only the ones nobody took, and I'm on it takes one off its count", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await login(page, "/incidents");
  await counter(page, "Nobody on it").click();
  await expect(page).toHaveURL(/view=nobody/);
  await expect(counter(page, "Nobody on it")).toHaveAttribute("data-alert", "");
  const list = cards(page, "Nobody on it");
  await expect(list).toHaveCount(1);
  await expect(list).toContainText("alpha");
  await expect(list).not.toContainText("beta");
  const before = Number(/\d+/.exec((await counter(page, "Nobody on it").textContent()) ?? "")?.[0]);
  expect(before).toBe(1);
  await list.getByRole("button", { name: /i'm on it/i }).click();
  await expect(counter(page, "Nobody on it")).toHaveText(new RegExp(`^Nobody on it\\s*${before - 1}\\D`));
  await expect(page.getByRole("region", { name: "Nobody on it", exact: true })).toContainText("Someone is on every open incident.");
  await expect(counter(page, "Nobody on it")).not.toHaveAttribute("data-alert");
});
