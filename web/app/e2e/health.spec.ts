// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health checks block of a host's page (spec 087, part 3): a verdict, the facts in words, color
// only on what needs someone, "unknown" said with its reason, and no sideways scroll on a phone.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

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
}

const booted = Date.now() / 1000 - 41 * 86400;
const health = {
  attention: 1,
  unknown: 1,
  at: new Date().toISOString(),
  items: [
    { id: "agent", state: "ok", value: { version: "0.1.0", connected: true, behind: false } },
    { id: "boot", state: "ok", chart: "uptime", since: new Date(booted * 1000).toISOString(), value: { uptime_s: 41 * 86400, shutdown: "clean" } },
    { id: "oom", state: "attention", severity: "critical", incident: 7, value: { kills_24h: 4 } },
    { id: "kernel", state: "ok", value: { flags: [] } },
    { id: "clock", state: "ok", value: { synchronised: true } },
    { id: "updates", state: "note", value: { pending: 12, security: 3, lists_age_s: 93600 } },
    { id: "reboot_required", state: "unknown", why: "no_marker" },
    { id: "swap", state: "ok", chart: "swap", value: { total_bytes: 2e9, used_percent: 4 } },
  ],
};

test("a host's health checks: verdict, facts, the one that needs someone, and what is not known", async ({ page }) => {
  await page.route("**/api/v1/hosts/web1/health", (route) => route.fulfill({ json: health }));
  await login(page, "/hosts/web1");
  const block = page.getByRole("region", { name: "Health checks" });
  await expect(block).toBeVisible();
  await expect(block.getByRole("status")).toContainText("1 to look at");
  await expect(block.getByRole("status")).toContainText("1 not known");
  const rows = block.locator("li");
  await expect(rows).toHaveCount(8);
  await expect(rows.nth(1)).toContainText("Started 41 days ago");
  await expect(rows.nth(1)).toContainText("after a clean shutdown");
  // What needs someone has its severity word and a link to its incident; nothing else does.
  const oom = block.locator('li[data-id="oom"]');
  await expect(oom).toContainText("4 programs stopped in the last 24 hours");
  await expect(oom).toContainText("critical");
  await expect(oom.getByRole("link", { name: /Incident 7/ })).toHaveAttribute("href", "/incidents/7");
  await expect(block.locator('li[data-state="attention"]')).toHaveCount(1);
  await expect(block.locator("[data-severity]")).toHaveCount(2); // the row and the word of its severity
  // Said plainly, with why.
  const reboot = block.locator('li[data-id="reboot_required"]');
  await expect(reboot).toContainText("Unknown");
  await expect(reboot).toContainText("no reboot-required marker");
  await expect(block.locator('li[data-id="updates"]')).toContainText("12 pending, 3 security");
  // No sideways scroll, on a phone (390 px) or at desktop width.
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow, `sideways scroll at ${width} px`).toBeLessThanOrEqual(0);
  }
  await settle(page);
  const serious = (await new AxeBuilder({ page }).include('section[aria-labelledby="health-checks"]').analyze()).violations.filter(
    (v) => v.impact === "serious" || v.impact === "critical",
  );
  expect(serious.map((v) => v.id)).toEqual([]);
});

test("all passing, and no block for a host with nothing to say", async ({ page }) => {
  let answer: unknown = { ...health, attention: 0, unknown: 0, items: health.items.filter((i) => i.state === "ok") };
  await page.route("**/api/v1/hosts/web1/health", (route) => route.fulfill({ json: answer }));
  await login(page, "/hosts/web1");
  const block = page.getByRole("region", { name: "Health checks" });
  await expect(block.getByRole("status")).toHaveText("All passing");
  await expect(block.locator('li[data-state="attention"]')).toHaveCount(0);
  answer = { attention: 0, unknown: 0, at: new Date().toISOString(), items: [] };
  // The block is absent while loading too: wait for the answer and the page around it first.
  const answered = page.waitForResponse("**/api/v1/hosts/web1/health");
  await page.reload();
  await answered;
  await expect(page.getByRole("heading", { name: /^(metrics|métricas)$/i, level: 2 })).toBeVisible();
  await expect(page.getByRole("region", { name: "Health checks" })).toHaveCount(0);
});
