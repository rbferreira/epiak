// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Insights in the browser (spec 008, T032): the figures of a real incident, the link carrying the
// view, the CSV, the phone width and axe.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", labels: { role: "web", site: "lab" } });
  // A port nothing listens on, failing at once: an incident within seconds.
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  await waitFor(async () => {
    const open = (await send("GET", "/incidents?state=open")) as { id: number }[];
    return open[0]?.id;
  });
});

test.afterAll(async () => srv?.stop());

async function login(page: Page, path: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(path)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(new RegExp(path.replace(/[?]/g, "\\?") + "$"));
}

test("the overview counts the incident and the link keeps the view", async ({ page }) => {
  await login(page, "/insights");
  const summary = page.getByRole("region", { name: /summary of the period|resumo do período/i });
  await expect(summary).toContainText(/opened|abertos/i);
  await expect(summary.getByRole("link", { name: "1" })).toBeVisible(); // open now
  await expect(page.getByText(/no comparison|sem comparação/i).first()).toBeVisible();

  await page.getByRole("combobox", { name: /^label$|^rótulo$/i }).selectOption("role=web");
  await page.getByRole("radio", { name: /by object|por objeto/i }).click();
  await expect(page).toHaveURL(/tab=objects/);
  await expect(page).toHaveURL(/label=role%3Dweb/);
  await expect(page.getByText(/a filter is on|há um filtro ligado/i)).toBeVisible();
  await expect(page.getByRole("row", { name: /closed/ })).toBeVisible();

  const url = page.url();
  await page.goto("about:blank");
  await page.goto(url);
  await expect(page.getByRole("radio", { name: /by object|por objeto/i })).toHaveAttribute("aria-checked", "true");
  await expect(page.getByText(/a filter is on|há um filtro ligado/i)).toBeVisible();

  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "CSV" }).click();
  expect((await download).suggestedFilename()).toBe("epiak-insights-objects.csv");
});

test("every view fits a phone and passes axe", async ({ page }) => {
  await login(page, "/insights");
  for (const tab of ["overview", "reliability", "objects", "labels"]) {
    await page.goto(`${srv.url}/insights?tab=${tab}&key=role`);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Insights");
    await expect(page.getByText(/loading|carregando/i)).toHaveCount(0);
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow, `horizontal scroll on ${tab}`).toBeLessThanOrEqual(0);
    await settle(page);
    const a11y = await new AxeBuilder({ page }).analyze();
    expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical"), tab).toEqual([]);
  }
});
