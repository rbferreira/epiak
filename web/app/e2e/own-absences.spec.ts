// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 111, SC-002: the time Epiak itself was away on the availability screen. A test server is
// never away for hours, so the reports are answered with page.route (as health.spec.ts does): what
// is under test is the screen. The hosts, the overview and the page are the real ones.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page, type Route } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
const HOSTS = ["pve1", "web1", "web2", "web3", "db1", "db2", "nas2"];
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  for (const name of HOSTS) await send("POST", "/hosts", { name, address: "127.0.0.1" });
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const ago = (h: number) => new Date(Date.now() - h * 3600_000).toISOString();
// A power cut three days ago (2 h) and an upgrade yesterday (10 min).
const cut = { start: ago(72), end: ago(70), how: "unclean" };
const upgrade = { start: ago(24), end: ago(24 - 10 / 60), how: "clean" };

function report(route: Route) {
  const q = new URL(route.request().url()).searchParams;
  const host = q.get("host") ?? "";
  const base = { from: q.get("from"), to: q.get("to"), include_maintenance: false, maintenance_s: 0, no_data_s: 0, incidents: [], epiak_host: false };
  if (host === "pve1") {
    // Epiak's own host: the power cut is down, an outage; the upgrade is not measured.
    return route.fulfill({ json: { ...base, epiak_host: true, availability_percent: 99.7, up_s: 2_400_000, down_s: 7200, away_s: 600,
      absences: [{ ...upgrade, down: false }, { ...cut, down: true }] } });
  }
  if (host.startsWith("web")) {
    return route.fulfill({ json: { ...base, availability_percent: 100, up_s: 2_400_000, down_s: 0, away_s: 7800,
      absences: [{ ...upgrade, down: false }, { ...cut, down: false }] } });
  }
  // Added after both: nothing of theirs was missed.
  return route.fulfill({ json: { ...base, availability_percent: 100, up_s: 600_000, down_s: 0, away_s: 0, absences: [] } });
}

test("time not measured is said once at the head and on its rows, and never as no outage", async ({ page }) => {
  await page.route(/\/api\/v1\/availability\?/, report);
  await login(page, "/availability");

  const head = page.getByTestId("away-line");
  await expect(head).toContainText("Epiak was away for 2 h 10 min in this period, in 2 stretches: that time is not measured.");
  await head.locator("summary").click();
  const stretches = head.getByRole("list", { name: "When Epiak was away" }).getByRole("listitem");
  await expect(stretches).toHaveCount(2);
  await expect(stretches.nth(0)).toContainText("Epiak was stopped");
  await expect(stretches.nth(0)).toContainText("10 min");
  await expect(stretches.nth(1)).toContainText("Epiak went off without a clean shutdown");
  await expect(stretches.nth(1)).toContainText("2 h");

  // Epiak's own host: the power cut is an outage, on the strip, with no incident to open.
  const own = page.getByRole("row", { name: /pve1/ });
  await expect(own).toContainText("1 outage");
  await expect(own.getByRole("img", { name: /Epiak itself was off/ })).toBeVisible();

  // Two folds: no outage, and no outage seen with time not measured.
  const unmeasured = page.locator("details", { has: page.getByText("3 hosts with no outage seen, not measured for part of the period", { exact: true }) });
  const clean = page.locator("details", { has: page.getByText("3 hosts with no outage", { exact: true }) });
  await clean.locator("summary").first().click();
  for (const name of ["db1", "db2", "nas2"]) await expect(clean.getByRole("link", { name, exact: true })).toBeVisible();
  await expect(clean.getByRole("link", { name: "web1", exact: true })).toHaveCount(0);
  await unmeasured.locator("summary").first().click();
  const web1 = unmeasured.getByRole("row", { name: /web1/ });
  const mark = web1.getByText("Not measured for 2 h 10 min");
  await expect(mark).toBeVisible();
  await expect(web1.locator("summary").first()).toHaveAttribute("title", /Epiak went off without a clean shutdown/);
  await mark.click();
  await expect(web1.getByRole("list", { name: "When Epiak was away" }).getByRole("listitem")).toHaveCount(2);

  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
});

test("the head's line and the marks in every look, light and dark, and at 390 px", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "the looks once; a narrow window is set here");
  test.setTimeout(180_000);
  await page.route(/\/api\/v1\/availability\?/, report);
  await login(page, "/availability");
  await expect(page.getByTestId("away-line")).toBeVisible();
  const found: string[] = [];
  for (const look of ["instrument", "glass-a", "glass-b"]) {
    await page.evaluate(`localStorage.setItem("epiak.look", ${JSON.stringify(look)})`);
    for (const scheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width: scheme === "light" ? 390 : 1280, height: 844 });
      await page.goto(srv.url + "/availability");
      await expect(page.locator("html")).toHaveAttribute("data-look", look);
      await page.getByTestId("away-line").locator("summary").click();
      await page.locator("summary", { hasText: "not measured for part of the period" }).click();
      await settle(page);
      const over = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
      if (over > 0) found.push(`${look} ${scheme}: ${over}px sideways`);
      const r = await new AxeBuilder({ page }).analyze();
      for (const v of r.violations.filter((v) => v.impact === "serious" || v.impact === "critical")) found.push(`${look} ${scheme}: ${v.id} ${v.nodes[0]?.target}`);
    }
  }
  expect(found).toEqual([]);
});

test("Epiak's own host says so on its page", async ({ page }) => {
  await page.route("**/api/v1/hosts/pve1", async (route) => {
    const real = await route.fetch();
    await route.fulfill({ response: real, json: { ...(await real.json()), epiak_runs_here: true } });
  });
  await login(page, "/hosts/pve1");
  await expect(page.getByText("Runs here", { exact: true })).toBeVisible();
  await page.goto(`${srv.url}/hosts/web1`);
  await expect(page.getByRole("heading", { name: "web1" }).first()).toBeVisible();
  await expect(page.getByText("Runs here", { exact: true })).toHaveCount(0);
});
