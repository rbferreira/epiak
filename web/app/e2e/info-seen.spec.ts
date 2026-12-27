// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 117, SC-001 and SC-002: an info incident is seen, not taken. The overview offers "Got it" on
// it and "I'm on it" on a high one; pressing "Got it" turns the info row into "Seen by ..." and, a
// minute after the acknowledgment, takes it off the active alerts and their count by itself, with
// no reload; the incidents list still has it, open, with who saw it. The page's clock is Playwright's,
// so the test does not wait a minute.
import { settle } from "./settle";
import { expect, test } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  srv = await start();
  const { send } = await session(srv.url);
  for (const name of ["notice1", "outage1"]) await send("POST", "/hosts", { name, address: "127.0.0.1", ping: false });
  // Nothing listens on ports 1 and 2: an info incident and a high one, both open within seconds.
  await send("POST", "/checks", { host: "notice1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0, severity: "info" });
  await send("POST", "/checks", { host: "outage1", name: "shut", type: "tcp", params: { port: 2 }, interval_s: 10, confirm_s: 0, severity: "high" });
  await waitFor(async () => {
    const open = (await send("GET", "/incidents?state=open")) as { root_name: string }[];
    return ["notice1", "outage1"].every((h) => open.some((i) => i.root_name.startsWith(h))) ? true : undefined;
  });
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

test("an info incident seen with Got it stays a minute, then leaves the active alerts, and stays in the list", async ({ page }) => {
  await page.clock.install();
  // The screens count with the server's clock, read from the Date of its answers (spec 117; its
  // arithmetic has its own test, api/clock.test.ts). Time passes here by moving the page's clock,
  // which the server's does not follow: the answers go without their Date, so the page's clock is
  // the only one, as when the two agree. The live stream never ends and is left alone.
  await page.route("**/api/v1/**", async (route) => {
    if (route.request().resourceType() === "eventsource") return route.continue();
    const res = await route.fetch();
    const headers = { ...res.headers() };
    delete headers.date;
    await route.fulfill({ response: res, headers });
  });
  await page.goto(`${srv.url}/login`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  const alerts = page.getByRole("region", { name: /open alerts|alertas ativos/i });
  const notice = alerts.getByRole("listitem").filter({ hasText: /notice1/ });
  const outage = alerts.getByRole("listitem").filter({ hasText: /outage1/ });
  const seenBy = /seen by admin|ciente: admin/i;
  const bar = page.locator('header a[href="/incidents"]');

  // Got it on the info row, I'm on it on the high one; nobody "is on" a notice.
  await expect(notice.getByRole("button", { name: /^(got it|ciente)$/i })).toBeVisible();
  await expect(notice.getByRole("button", { name: /i'm on it|atuar/i })).toHaveCount(0);
  await expect(notice.getByText(/nobody took it|ninguém atuando/i)).toHaveCount(0);
  await expect(outage.getByRole("button", { name: /i'm on it|atuar/i })).toBeVisible();
  await expect(outage.getByText(/nobody took it|ninguém atuando/i)).toBeVisible();

  if (test.info().project.name === "phone") {
    await page.setViewportSize({ width: 390, height: 844 });
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow).toBeLessThanOrEqual(0);
  }

  await notice.getByRole("button", { name: /^(got it|ciente)$/i }).click();
  // Not at once: the row stays, saying who saw it in place of the button; the high one is as it was.
  await expect(notice.getByText(seenBy)).toBeVisible();
  await expect(notice.getByRole("button")).toHaveCount(0);
  await expect(outage.getByRole("button", { name: /i'm on it|atuar/i })).toBeVisible();
  await expect(bar).toContainText(/info/);

  // A reload within the minute shows it still: the minute comes from acknowledged_at.
  await page.reload();
  await expect(notice.getByText(seenBy)).toBeVisible();

  // The page's clock runs ahead, not the test's: 50 s later it is there, 70 s later it left by
  // itself, with the count, and with no reload.
  await page.clock.fastForward(50_000);
  await expect(notice.getByText(seenBy)).toBeVisible();
  await page.clock.fastForward(20_000);
  await expect(notice).toHaveCount(0);
  await expect(bar).not.toContainText(/info/);
  await expect(outage).toBeVisible();

  // The incidents list still has it, open, with who saw it.
  await page.goto(`${srv.url}/incidents`);
  const row = page.getByRole("listitem").filter({ hasText: /notice1/ });
  await expect(row).toBeVisible();
  await expect(row.getByText(seenBy)).toBeVisible();
  await settle(page);
});
