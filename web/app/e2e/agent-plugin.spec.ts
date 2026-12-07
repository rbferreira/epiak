// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 109 against real servers, no mocked route: with the agent plugin installed and on, the place
// of the agent and Settings › AI › Access to hosts exist; on a plain server (no plugin) neither
// does, and the address of the screen is not found.
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, withAgent, type Server } from "./server";

let plain: Server;
let withPlugin: Server;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  plain = await start();
  // A host, as the other specs seed one: an empty server first shows the backup password.
  await (await session(plain.url)).send("POST", "/hosts", { name: "web1", address: "192.0.2.10" });
  withPlugin = await start();
  await withAgent(withPlugin.url);
});
test.afterAll(async () => {
  await plain?.stop();
  await withPlugin?.stop();
});

async function login(page: Page, url: string, next: string) {
  await page.goto(`${url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
}

test("with the plugin on, Epibot is in the side bar and Access to hosts is offered", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the side bar is a desk's");
  await login(page, withPlugin.url, "/");
  const place = page.getByRole("link", { name: "Epibot", exact: true });
  await expect(place).toBeVisible();
  await place.click();
  await expect(page).toHaveURL(/\/conversations$/);
  await expect(page.getByRole("group", { name: /suggest/i }).getByRole("button").first()).toBeVisible();
  await page.goto(`${withPlugin.url}/settings/ai`);
  await expect(page.getByRole("heading", { name: "Access to hosts" })).toBeVisible();
  await page.getByRole("link", { name: /access to hosts|open/i }).first().click();
  await expect(page).toHaveURL(/\/settings\/ai\/hosts$/);
});

test("on a plain server there is no Epibot, no Access to hosts, and its address is not found", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the side bar is a desk's");
  await login(page, plain.url, "/");
  await expect(page.getByRole("link", { name: "Hosts", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Epibot" })).toHaveCount(0);
  await page.goto(`${plain.url}/settings/ai`);
  await expect(page.getByRole("heading", { level: 2 }).first()).toBeVisible();
  await expect(page.getByRole("heading", { name: "Access to hosts" })).toHaveCount(0);
  await page.goto(`${plain.url}/settings/ai/hosts`);
  await expect(page.getByRole("heading", { name: "There is nothing at this address" })).toBeVisible();
});

// #413: Test of the agent plugin threw the screen away ("Something went wrong"): it finds no
// objects, and the answer had no list. Against the real module.
test("Test of the agent plugin says it loaded and answered, and the screen stays", async ({ page }) => {
  await login(page, withPlugin.url, "/settings/plugins");
  const row = page.locator('[data-plugin="epibot"]');
  await expect(row).toContainText("an assistant: it answers questions and reads no hosts");
  await expect(row).not.toContainText(/objects|not read yet/i);
  await row.getByRole("button", { name: "Open" }).click();
  await page.getByRole("button", { name: "Test", exact: true }).click();
  await expect(page.getByRole("status").filter({ hasText: "The module loaded and answered." })).toBeVisible();
  await expect(page.getByText("Something went wrong while showing this screen.")).toHaveCount(0);
  await expect(row).toBeVisible();
});
