// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The incident timeline as it was before spec 084 and as spec 093 put it back: cards along a line,
// alternating sides, each linking to its incident, nothing scrolling sideways.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let send: (method: string, path: string, data?: unknown) => Promise<unknown>;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  srv = await start();
  ({ send } = await session(srv.url));
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", ping: false });
  // Nothing listens on port 1: the incident opens, and is taken.
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  const id = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number }[])[0]?.id);
  await send("POST", `/incidents/${id}/ack`);
});

test.afterAll(async () => {
  await srv?.stop();
});

async function login(page: Page, path: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(path)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(/\/incidents/);
}

test("the timeline is cards along a line, alternating, each linking to its incident", async ({ page }) => {
  await login(page, "/incidents?view=timeline");
  const cards = page.locator("li[data-side]");
  await expect(cards.first()).toBeVisible();
  // The opening and the taking of the incident: two cards, one on each side of the line.
  expect(await cards.count()).toBeGreaterThanOrEqual(2);
  const sides = await cards.evaluateAll((els) => els.map((e) => e.getAttribute("data-side")));
  expect(sides[0]).toBe("right");
  sides.forEach((side, n) => expect(side).toBe(n % 2 === 0 ? "right" : "left"));
  await expect(cards.first().locator("a[href^=\"/incidents/\"]").first()).toHaveAttribute("href", /\/incidents\/\d+$/);
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
  // The cards fade in (0.35 s plus a stagger): axe reads the blended colour of a card still
  // entering, not its real one. Wait for the finite animations; the open marker pulses for ever.
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
});
