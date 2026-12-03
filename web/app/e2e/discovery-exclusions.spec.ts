// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The addresses discovery never scans (spec 106), in Settings › Discovery: an administrator adds an
// address, a range of addresses and a network, sees them listed, is told what to write when an entry
// is refused, is warned when an entry covers a whole registered range, and removes one.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { settle } from "./settle";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/discovery/ranges", { name: "lab", cidr: "192.0.2.64/28" });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

test("the list of addresses never scanned: add the three forms, a refusal, a warning, remove one", async ({ page }) => {
  await login(page, "/settings/discovery");
  const section = page.getByRole("region", { name: "Never scanned" });
  await expect(section.getByText("Nothing is left out")).toBeVisible();

  const add = async (entry: string, note = "") => {
    await section.getByRole("button", { name: "Add an address, range or network" }).first().click();
    const form = section.getByRole("form", { name: "Add an address, range or network" });
    await form.getByLabel("Address, range or network").fill(entry);
    if (note) await form.getByLabel("Why").fill(note);
    return form;
  };

  // An address, with a note.
  let form = await add("192.0.2.7", "a printer that crashes when probed");
  await expect(form.getByText("One address.")).toBeVisible();
  await form.getByRole("button", { name: "Create exclusion" }).click();
  const item = (text: string) => section.getByRole("listitem").filter({ hasText: text });
  await expect(item("192.0.2.7")).toContainText("a printer that crashes when probed");
  await expect(item("192.0.2.7")).toContainText("Address");

  // A range of addresses: the form says what it reads as before it is saved.
  form = await add("192.0.2.10 - 192.0.2.20");
  await expect(form.getByText("A range of 11 addresses.")).toBeVisible();
  await form.getByRole("button", { name: "Create exclusion" }).click();
  await expect(item("192.0.2.10-192.0.2.20")).toContainText("Range of addresses");

  // A refused entry says what to write, and nothing is saved.
  form = await add("web1");
  await form.getByRole("button", { name: "Create exclusion" }).click();
  await expect(form.getByRole("alert")).toContainText("Write an address (192.0.2.7), a range of addresses (192.0.2.10-192.0.2.20) or a network (192.0.2.0/28).");
  await form.getByLabel("Address, range or network").fill("192.0.2.20-192.0.2.10");
  await form.getByRole("button", { name: "Create exclusion" }).click();
  await expect(form.getByRole("alert")).toContainText("The range ends before it starts");
  await form.getByLabel("Address, range or network").fill("2001:db8::/32");
  await form.getByRole("button", { name: "Create exclusion" }).click();
  await expect(form.getByRole("alert")).toContainText("Only IPv4 can be left out for now");
  await settle(page);
  const axe = await new AxeBuilder({ page }).analyze();
  expect(axe.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${v.id} ${v.nodes[0]?.target}`)).toEqual([]);

  // A network that covers the whole registered range is accepted, with a warning in place.
  await form.getByLabel("Address, range or network").fill("192.0.2.64/28");
  await expect(form.getByText("A network of 16 addresses.")).toBeVisible();
  await form.getByRole("button", { name: "Create exclusion" }).click();
  await expect(item("192.0.2.64/28")).toContainText("Network");
  await expect(item("192.0.2.64/28")).toContainText("It covers the whole range lab: that range will find nothing.");
  await expect(section.getByRole("listitem")).toHaveCount(3);

  // The range's own row says how many of its addresses are left alone.
  await expect(page.getByRole("region", { name: "Ranges" })).toContainText("14 addresses, 14 never scanned");

  // Remove one: the confirmation says what happens next.
  await item("192.0.2.7").getByRole("button", { name: "Edit" }).click();
  await item("192.0.2.7").getByRole("button", { name: "Remove entry" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("The next scan reaches these addresses again");
  await dialog.getByRole("button", { name: "Remove entry" }).click();
  await expect(item("192.0.2.7")).toHaveCount(0);
  await expect(section.getByRole("listitem")).toHaveCount(2);

  // It is still there after a reload, in the order of the addresses.
  await page.reload();
  await expect(section.getByRole("listitem").first()).toContainText("192.0.2.10-192.0.2.20");
});
