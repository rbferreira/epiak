// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 119, acceptance 6: a possible power cut is one card on the Overview, over the incident lists
// and on their timeline, in both languages. No test server loses power, so GET /outages is answered
// with page.route (as own-absences.spec.ts does): what is under test is the screens.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  for (const name of ["pve1", "pve2", "nas2"]) await send("POST", "/hosts", { name, address: "127.0.0.1" });
});
test.afterAll(async () => srv?.stop());

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();
const back = (host: string, min: number, machine?: string) => ({ host, machine, unclean: !machine, back_at: ago(min), state: "back" });
const cut = {
  id: 1,
  started_at: ago(60),
  ended_at: ago(50),
  settling: false,
  hosts: [
    back("pve1", 53),
    back("pve2", 52),
    back("desk", 31),
    { host: "nas2", unclean: false, back_at: null, state: "out" },
    ...["dns", "git", "logs", "web1", "web2"].map((h) => back(h, 51, "pve1")),
    ...["mail", "photos"].map((h) => back(h, 51, "pve2")),
    { host: "lab1", machine: "pve2", unclean: false, back_at: null, state: "off" },
  ],
};

async function login(page: Page, next: string) {
  await page.route(/\/api\/v1\/outages\?/, (r) => r.fulfill({ json: [cut] }));
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).not.toHaveURL(/login/);
}

async function sound(page: Page) {
  await settle(page);
  expect(await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
}

for (const [size, viewport] of [["desktop", { width: 1440, height: 900 }], ["phone", { width: 390, height: 844 }]] as const) {
  test.describe(size, () => {
    test.use({ viewport, locale: "en-US" });

    test("the overview says it once, at the top, and Show lists each machine", async ({ page }) => {
      await login(page, "/");
      const card = page.getByTestId("outage");
      await expect(card).toHaveCount(1);
      await expect(card.getByRole("heading")).toContainText("Possible power cut");
      await expect(card).toContainText("10 hosts went down and came back. 1 is not back yet: nas2. 1 is still off, without an alert: lab1.");
      await expect(page.getByText("Nothing happened in the last 24 hours.")).toHaveCount(0); // under a power cut
      await sound(page);
      await card.getByRole("button", { name: "Show" }).click();
      const list = card.getByRole("list", { name: "The hosts that went down" });
      await expect(list.getByRole("link", { name: "git" })).toHaveAttribute("href", /\/hosts\/git$/);
      await expect(list.locator(":scope > li")).toHaveCount(4);
      await expect(list).toContainText("nas2 not back yet");
      await sound(page);
    });

    test("the incident lists say it once at the top, and the timeline among its cards", async ({ page }) => {
      await login(page, "/incidents");
      await expect(page.getByTestId("outage")).toHaveCount(1);
      await sound(page);
      await page.goto(`${srv.url}/incidents?view=timeline`);
      const card = page.locator("li[data-side]", { hasText: "Possible power cut" });
      await expect(card).toHaveCount(1);
      await expect(page.getByTestId("outage")).toHaveCount(0);
      await card.getByRole("button", { name: "Show" }).click();
      await expect(card.getByRole("link", { name: "nas2" })).toBeVisible();
      await sound(page);
    });
  });
}

test.describe("in Portuguese", () => {
  test.use({ locale: "pt-BR", colorScheme: "dark" });

  test("the card is in the reader's language", async ({ page }) => {
    await login(page, "/");
    const card = page.getByTestId("outage");
    await expect(card).toContainText("Possível queda de energia");
    await expect(card).toContainText("10 hosts caíram e voltaram. 1 ainda não voltou: nas2. 1 continua desligado, sem alerta: lab1.");
    await card.getByRole("button", { name: "Mostrar" }).click();
    await sound(page);
    await page.goto(`${srv.url}/incidents?view=timeline`);
    await expect(page.locator("li[data-side]", { hasText: "Possível queda de energia" })).toHaveCount(1);
    await sound(page);
  });
});
