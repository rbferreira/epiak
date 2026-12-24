// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Services section of a host's page (spec 118, SC-004): the failed service first, with its
// incident; the views with their counts; an operator switches a service off and on again with one
// gesture, at 390 px and at desktop width, with no sideways scroll.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "nas1", address: "127.0.0.1" });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const ago = (m: number) => new Date(Date.now() - m * 60_000).toISOString();

// off holds the units an operator left out.
function answer(off: Set<string>) {
  const svc = (unit: string, state: string, o: Record<string, unknown> = {}) => ({
    unit, state, scheduled: false, reported: true, watched: !off.has(unit),
    ...(off.has(unit) ? { unwatched_by: ADMIN, unwatched_at: ago(1) } : {}), ...o,
  });
  return {
    has_report: true,
    received_at: ago(2),
    omitted: 0,
    services: [
      svc("backup.service", "failed", { incident: 1 }),
      svc("certbot.service", "inactive", { scheduled: true }),
      svc("nginx.service", "active"),
      svc("systemd-journald.service", "active"),
    ],
  };
}

for (const width of [390, 1280]) {
  test(`an operator stops monitoring a failed service and brings it back, at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const off = new Set<string>();
    const puts: string[] = [];
    await page.route("**/api/v1/hosts/nas1/services", (route) => route.fulfill({ json: answer(off) }));
    await page.route("**/api/v1/hosts/nas1/services/*/watched", async (route) => {
      const path = new URL(route.request().url()).pathname;
      puts.push(route.request().method() + " " + path + " " + route.request().postData());
      const unit = decodeURIComponent(path.split("/").slice(-2, -1)[0] ?? "");
      if (JSON.parse(route.request().postData() ?? "{}").watched === false) off.add(unit);
      else off.delete(unit);
      await route.fulfill({ status: 204 });
    });
    await login(page, "/hosts/nas1");
    const block = page.getByRole("region", { name: "Services" });
    await expect(block).toBeVisible();
    await expect(block).toContainText(/4 services, read \d minutes? ago/);
    // It opens on what needs someone: the failed service, marked, with its incident.
    const views = block.getByRole("group", { name: "Views of the services" });
    await expect(views.getByRole("button", { name: /Failed/ })).toHaveAttribute("aria-pressed", "true");
    const rows = block.locator("li");
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText("backup");
    await expect(block.locator('li[data-state="failed"]')).toHaveCount(1);
    await expect(rows.first().getByRole("link", { name: "See the incident" })).toHaveAttribute("href", "/incidents/1");
    // One gesture switches it off; the row says who left it out, and nothing is coloured any more.
    await block.getByRole("checkbox", { name: "Monitor backup" }).click();
    await expect(block.getByRole("checkbox", { name: "Monitor backup" })).not.toBeChecked();
    await expect(rows.first()).toContainText("left out by admin");
    await expect(block.locator('li[data-state="failed"]')).toHaveCount(0);
    await views.getByRole("button", { name: /Not monitored/ }).click();
    await expect(rows).toHaveCount(1);
    await views.getByRole("button", { name: /Scheduled/ }).click();
    await expect(rows.first()).toContainText("certbot");
    await expect(rows.first()).toContainText("Scheduled");
    await views.getByRole("button", { name: /All/ }).click();
    await expect(rows).toHaveCount(4);
    await block.getByRole("searchbox", { name: "Search" }).fill("journal");
    await expect(rows).toHaveCount(1);
    await block.getByRole("searchbox", { name: "Search" }).fill("");
    await block.getByRole("checkbox", { name: "Monitor backup" }).click();
    await expect(block.getByRole("checkbox", { name: "Monitor backup" })).toBeChecked();
    expect(puts).toEqual([
      'PUT /api/v1/hosts/nas1/services/backup.service/watched {"watched":false}',
      'PUT /api/v1/hosts/nas1/services/backup.service/watched {"watched":true}',
    ]);
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow, `sideways scroll at ${width} px`).toBeLessThanOrEqual(0);
    await settle(page);
    const serious = (await new AxeBuilder({ page }).include("#services").analyze()).violations.filter((v) => v.impact === "serious" || v.impact === "critical");
    expect(serious.map((v) => v.id)).toEqual([]);
  });
}
