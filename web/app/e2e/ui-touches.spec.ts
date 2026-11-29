// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Five interface touches (spec 083): the alert row's action and the calm facts under it, G then a
// key and Settings in the go-to, and the strip of a check's last results. The CPU line of the hosts
// list needs a host that sends metrics, which this server has none of; its unit tests draw it, and
// here only its absence for a host without the metric is checked.
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let check: number;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  // A port nothing listens on, every 10 s, failing at once: an open incident and results within seconds.
  const made = (await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 })) as { id: number };
  check = made.id;
  await waitFor(async () => {
    const open = (await send("GET", "/incidents?state=open")) as { id: number }[];
    return open[0]?.id;
  });
  await waitFor(async () => {
    const beats = (await send("GET", "/checks/heartbeats")) as Record<string, { at: number[] }>;
    return (beats[String(check)]?.at.length ?? 0) >= 2 ? true : undefined;
  });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next = "/") {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const noSidewaysScroll = async (page: Page) =>
  (await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")) <= 0;

test("the overview: an action on the alert row, and facts under the alerts", async ({ page }) => {
  await login(page);
  const alerts = page.getByRole("region", { name: /open alerts|alertas ativos/i });
  const row = alerts.getByRole("listitem").filter({ hasText: "closed" }).first();
  await expect(row).toBeVisible();
  // The check that failed is one click away, besides taking the incident.
  const see = row.getByRole("link", { name: /see check|ver checagem/i });
  await expect(see).toHaveAttribute("href", `/checks/${check}`);
  // The facts the panel keeps under few alerts: what is watched, and the last incident.
  await expect(alerts.getByText(/^(watched|vigiados)$/i)).toBeVisible();
  await expect(alerts.getByText(/^(last incident|último incidente)$/i)).toBeVisible();
  // Every check there is is counted, the host's own ping among them: "closed" and "ping".
  await expect(alerts.getByText(/1 host · 2 checks|1 host · 2 checagens|1 host · 2 verificações/i)).toBeVisible();
  expect(await noSidewaysScroll(page)).toBe(true);
});

test("G then a key goes to a place, and Settings are in the go-to", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "keyboard on the desktop");
  await login(page);
  await expect(page.getByRole("navigation", { name: /main|principal/i }).first()).toBeVisible();
  // The rail says it.
  await expect(page.getByRole("link", { name: /hosts/i }).first()).toHaveAttribute("title", /G (then|e depois) H/);
  await page.keyboard.press("g");
  await page.keyboard.press("h");
  await expect(page).toHaveURL(/\/hosts/);
  // Typing in a field does not go anywhere.
  await page.getByRole("searchbox").first().focus();
  await page.keyboard.type("gi");
  await expect(page).toHaveURL(/\/hosts/);
  await page.locator("body").click({ position: { x: 5, y: 5 } });
  await page.keyboard.press("g");
  await page.keyboard.press("i");
  await expect(page).toHaveURL(/\/incidents/);
  // "/" opens the go-to too, outside a field.
  await page.keyboard.press("/");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  // The keyboard list, from the go-to's foot.
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: /^(keyboard|teclado)$/i }).click();
  await expect(dialog.locator("kbd", { hasText: /^H$/ })).toBeVisible();
  // With the list of shortcuts on show, Enter opens nothing the person cannot see, and typing is a search again.
  await expect(dialog.getByRole("combobox")).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/incidents/);
  await expect(dialog).toBeVisible();
  await dialog.getByRole("combobox").fill("hosts");
  await expect(dialog.locator("kbd", { hasText: /^H$/ })).toHaveCount(0);
  await expect(dialog.getByRole("option").first()).toBeVisible();
  await dialog.getByRole("button", { name: /^(keyboard|teclado)$/i }).click();
  await dialog.getByRole("button", { name: /back to search|voltar à busca/i }).click();
  // A screen of Settings, found by its name or by a word of its own.
  await dialog.getByRole("combobox").fill("webhook");
  await expect(dialog.getByRole("option").first()).toContainText(/notification channels|canais de notificação/i);
  await dialog.getByRole("combobox").fill("audit");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/settings\/audit/);
});

test("a check shows the strip of its last results", async ({ page }) => {
  test.setTimeout(150_000);
  await login(page, `/checks/${check}`);
  const strip = page.getByRole("img", { name: /last \d+ results|últimos \d+ resultados/i });
  await expect(strip).toBeVisible();
  await expect(strip).toHaveAccessibleName(/down|fora do ar/i);
  // Only the results there are: no empty marks before the first one.
  const bars = await strip.locator("i").count();
  expect(bars).toBeGreaterThanOrEqual(2);
  expect(bars).toBeLessThanOrEqual(30);
  await expect(strip.locator('i[data-state="unknown"]')).toHaveCount(0);
  // A bar says when and what, and the failed one is the only colour.
  await expect(strip.locator('i[data-state="down"]').first()).toHaveAttribute("title", /(down|fora do ar)/i);
  expect(await noSidewaysScroll(page)).toBe(true);
  // The charts below agree with the strip: a check that has results has points to draw. The charts end
  // at the last whole minute, so for a check younger than that they catch up when the minute turns.
  await expect(page.getByText(/no data in this period|sem dados neste período/i)).toHaveCount(0, { timeout: 90_000 });
  // The same strip on the host's checks and on the availability report.
  await page.goto(`${srv.url}/hosts/web1`);
  await expect(page.getByRole("img", { name: /closed/ }).first()).toBeVisible();
  expect(await noSidewaysScroll(page)).toBe(true);
  await page.goto(`${srv.url}/availability`);
  await expect(page.getByRole("img", { name: /last \d+ results|últimos \d+ resultados|no result yet|sem resultado/i }).first()).toBeVisible({ timeout: 15_000 });
  expect(await noSidewaysScroll(page)).toBe(true);
});

// The numbers of a host, as an agent would have made them, answered where the page asks: this server
// has no agent, and an hour of history cannot be waited for. The page, the model and the drawing are
// the real ones.
async function agentNumbers(page: Page) {
  const now = Math.floor(Date.now() / 1000);
  await page.route(/\/prometheus\/api\/v1\/query\?/, async (route) => {
    const q = decodeURIComponent(route.request().url());
    if (!/node_(cpu|memory|filesystem)/.test(q)) return route.continue();
    const value = q.includes("timestamp(") ? String(now) : /node_cpu/.test(q) ? "37" : /node_memory/.test(q) ? "52" : "41";
    return route.fulfill({ json: { status: "success", data: { resultType: "vector", result: [{ metric: { host: "web1", mountpoint: "/" }, value: [now, value] }] } } });
  });
  await page.route(/\/prometheus\/api\/v1\/query_range/, (route) => {
    // The points sit on the grid the page asked for (its start and step), as a real answer's do.
    const asked = new URLSearchParams(route.request().postData() ?? "");
    const start = Number(asked.get("start")), step = Number(asked.get("step"));
    const values = Array.from({ length: 21 }, (_, i) => [start + i * step, String(i < 8 ? 12 + i : i < 14 ? 60 + (i % 3) * 8 : 30 - (i - 14))]);
    return route.fulfill({ json: { status: "success", data: { resultType: "matrix", result: [{ metric: { host: "web1" }, values }] } } });
  });
}

test("the hosts list draws the last hour of CPU for a host that sends it, scaled to its own range, with a dot for now", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "the line is for a desk: a phone has no room for it");
  await agentNumbers(page);
  await login(page, "/hosts?view=all");
  const line = page.getByRole("img", { name: /last hour|última hora/i });
  await expect(line).toHaveCount(1);
  const d = await line.locator("path").first().getAttribute("d");
  expect((d ?? "").match(/[ML]/g)?.length).toBe(21); // one point for every step of the hour
  // The newest point is marked, and the whole thing says what it is.
  await expect(line.locator("path")).toHaveCount(2);
  await expect(line.locator("title")).toContainText(/the dot is now|o ponto é agora/i);
  // The row does not say "no data yet" next to its numbers.
  const row = page.getByRole("row").filter({ has: page.getByRole("link", { name: "web1", exact: true }) });
  await expect(row.getByText(/no data yet|sem dados ainda/i)).toHaveCount(0);
  // Scaled to its own range: the line spans most of the box, it is not a flat stroke near the floor.
  const ys = ((d ?? "").match(/ (\d+(?:\.\d+)?)/g) ?? []).map((v) => Number(v));
  expect(Math.max(...ys) - Math.min(...ys)).toBeGreaterThan(8);
  expect(await noSidewaysScroll(page)).toBe(true);
});

test("the hosts list draws no CPU line for a host without the metric", async ({ page }) => {
  await login(page, "/hosts?view=all");
  await expect(page.getByRole("link", { name: "web1", exact: true })).toBeVisible();
  await expect(page.getByRole("img", { name: /last hour|última hora/i })).toHaveCount(0);
  expect(await noSidewaysScroll(page)).toBe(true);
});
