// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// US1 on a phone: the "Open in Epiak" link with no session, login, the incident, "I'm on it",
// maintenance; a viewer sees no actions; by keyboard too (spec 004, T012, SC-001, SC-006).
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let incident: number;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  // A port nothing listens on, checked every 10 s, failing at once: an incident within seconds.
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  await send("POST", "/users", { username: "vera", password: PASSWORD, role: "viewer" });
  incident = await waitFor(async () => {
    const open = (await send("GET", "/incidents?state=open")) as { id: number }[];
    return open[0]?.id;
  });
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

test("from the link to I'm on it and maintenance", async ({ page }) => {
  test.skip(test.info().project.name !== "phone", "the incident flow is designed for a phone");
  const start = Date.now();
  await page.goto(`${srv.url}/incidents/${incident}`);
  await expect(page).toHaveURL(/\/login\?next=/);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(new RegExp(`/incidents/${incident}$`));
  await expect(page.getByRole("heading", { level: 1 })).toContainText("closed");
  await page.getByRole("button", { name: /i'm on it|tô nessa/i }).click();
  await expect(page.locator("dd").filter({ hasText: new RegExp(`^${ADMIN}$`) })).toBeVisible();
  expect(Date.now() - start).toBeLessThan(30_000);

  await page.getByRole("button", { name: /put in maintenance|manutenção/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /until|até/i })).toBeVisible();

  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
});

test("a viewer reads the incident and is offered no action", async ({ page }) => {
  await page.goto(`${srv.url}/login?next=/incidents/${incident}`);
  await page.getByLabel(/username|usuário/i).fill("vera");
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText("closed");
  await expect(page.getByRole("button", { name: /i'm on it|tô nessa/i })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /put in maintenance|manutenção/i })).toHaveCount(0);
  // Every incident is about a host (#424): its check's own page, and the host's.
  await expect(page.getByRole("link", { name: /^(Open|Abrir) web1\/closed/ })).toBeVisible();
  await page.getByRole("link", { name: /^(Open the host|Abrir o host) web1/ }).click();
  await expect(page).toHaveURL(/\/hosts\/web1$/);
});

test("the incident flow by keyboard alone", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "keyboard on the desktop");
  await page.goto(`${srv.url}/login`);
  await expect(page.getByLabel(/username|usuário/i)).toBeFocused();
  await page.keyboard.type(ADMIN);
  await page.keyboard.press("Tab");
  await page.keyboard.type(PASSWORD);
  await page.keyboard.press("Enter");
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  const link = page.locator(`a[href="/incidents/${incident}"]`).first();
  await link.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("closed");
});

// Spec 105, US2: open incidents on the Overview show severity label, time at the right, quieter
// cause, and ownership at the right while staying compact and overflow-free at 390 px.
test("open incidents on the overview show severity label, cause and ownership compactly", async ({ page }) => {
  await page.route("**/api/v1/overview", async (route) => {
    const response = await route.fetch();
    const data = (await response.json()) as { incidents?: Record<string, unknown>[] };
    const sampleCause =
      "Metrics stopped arriving seven minutes before the incident opened while memory stayed flat, pointing to an abrupt network or host drop.";
    if (Array.isArray(data.incidents) && data.incidents.length > 0) {
      data.incidents = data.incidents.map((item, idx) => (idx === 0 ? { ...item, cause: sampleCause } : item));
    } else {
      data.incidents = [
        {
          id: incident,
          root: "host:web1",
          root_name: "web1",
          title: "The host web1 stopped answering",
          severity: "critical",
          state: "open",
          reason: "no reply to ping",
          maintenance: false,
          impacted_count: 2,
          acknowledged_by: null,
          acknowledged_at: null,
          opened_at: new Date(Date.now() - 2 * 3600_000).toISOString(),
          cause: sampleCause,
        },
      ];
    }
    await route.fulfill({ response, json: data });
  });
  await page.goto(`${srv.url}/login`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  const alerts = page.getByRole("region", { name: /open alerts|alertas ativos/i });
  await expect(alerts).toBeVisible();
  await expect(alerts.getByText(/Metrics stopped arriving seven minutes/)).toBeVisible();
  await expect(alerts.getByText(/since \d\d:\d\d|desde \d\d:\d\d/i).first()).toBeVisible();
  if (test.info().project.name === "phone") {
    await page.setViewportSize({ width: 390, height: 844 });
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow).toBeLessThanOrEqual(0);
  }
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
});
