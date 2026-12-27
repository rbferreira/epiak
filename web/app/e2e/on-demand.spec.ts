// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 020: on the page of a host a cluster reads, an administrator sees the "On demand" switch,
// drawn (not only in the page), in each look, light and dark, desktop and phone, and also on a
// host added by hand (enabled with a host check, disabled without one). With EPIAK_ONDEMAND_SHOTS
// set every cluster case also saves a screenshot under test-results/ondemand/.
import { mkdirSync } from "node:fs";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;

const LOOKS = ["instrument", "glass-a", "glass-b"] as const;
const SCHEMES = ["light", "dark"] as const;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", ping: false });
  await send("POST", "/hosts", { name: "pi1", address: "192.0.2.10" });
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

async function login(page: Page) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent("/")}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
}

// readByACluster makes the host's page receive the host as a Proxmox VE cluster's guest: the same
// answer of the API with the link to the cluster that a real reader sets.
async function readByACluster(page: Page, on: boolean) {
  await page.route(/\/api\/v1\/hosts\/web1$/, async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    await route.fulfill({ response: res, json: { ...body, proxmox: { cluster: "pve1", id: "qemu/101", created: false }, ...(on ? { stopped_normal: true, state: "maintenance" } : {}) } });
  });
}

for (const on of [false, true]) for (const look of LOOKS) {
  for (const scheme of SCHEMES) {
    test(`the On demand switch is drawn on a host a cluster reads: ${on ? "on" : "off"}, ${look}, ${scheme}`, async ({ page }, info) => {
      await readByACluster(page, on);
      await login(page);
      await page.evaluate(`localStorage.setItem("epiak.look", ${JSON.stringify(look)})`);
      await page.emulateMedia({ colorScheme: scheme });
      await page.goto(`${srv.url}/hosts/web1`);
      const box = page.getByRole("checkbox", { name: /^on demand$|^sob demanda$/i });
      await expect(box).toBeVisible();
      await settle(page);
      if (process.env.EPIAK_ONDEMAND_SHOTS) {
        mkdirSync("test-results/ondemand", { recursive: true });
        await page.screenshot({ path: `test-results/ondemand/${info.project.name}-${on ? "on" : "off"}-${look}-${scheme}.png`, fullPage: true });
      }
      // Visible to a person: it has a size and lies inside the width of the screen.
      const rect = await box.boundingBox();
      const width = page.viewportSize()?.width ?? 0;
      if (!rect) throw new Error("the switch has no box on the page");
      expect(rect.width).toBeGreaterThanOrEqual(30);
      expect(rect.height).toBeGreaterThanOrEqual(16);
      expect(rect.x).toBeGreaterThanOrEqual(0);
      expect(rect.x + rect.width).toBeLessThanOrEqual(width);
      // And what it draws is a switch: a box with a visible border and a ground of its own.
      await expect(box).toHaveCSS("appearance", "none");
      await expect(box).toHaveCSS("border-top-width", "1px");
      await expect(box).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
      if (on) await expect(box).toBeChecked();
    });
  }
}

test("the On demand switch is visible on a host added by hand, and turning it on sends stopped_normal", async ({ page }) => {
  await login(page);
  await page.goto(`${srv.url}/hosts/pi1`);
  const box = page.getByRole("checkbox", { name: /^on demand$|^sob demanda$/i });
  await expect(box).toBeVisible();
  await expect(box).toBeEnabled();
  await expect(box).not.toBeChecked();
  await expect(
    page.getByText(/nothing says whether this machine is off or broken|nada diz se esta máquina está desligada ou com problema/i),
  ).toBeVisible();
  await settle(page);
  const rect = await box.boundingBox();
  const width = page.viewportSize()?.width ?? 0;
  if (!rect) throw new Error("the switch has no box on the page");
  expect(rect.width).toBeGreaterThanOrEqual(30);
  expect(rect.height).toBeGreaterThanOrEqual(16);
  expect(rect.x).toBeGreaterThanOrEqual(0);
  expect(rect.x + rect.width).toBeLessThanOrEqual(width);
  const patchReq = page.waitForRequest((r) => r.method() === "PATCH" && /\/api\/v1\/hosts\/pi1$/.test(r.url()));
  await box.click();
  const req = await patchReq;
  expect(req.postDataJSON()).toEqual({ stopped_normal: true });
  await expect(box).toBeChecked();
});

test("the On demand switch is disabled on a host added by hand with no host check", async ({ page }) => {
  await login(page);
  await page.goto(`${srv.url}/hosts/web1`);
  const box = page.getByRole("checkbox", { name: /^on demand$|^sob demanda$/i });
  await expect(box).toBeVisible();
  await expect(box).toBeDisabled();
  await expect(
    page.getByText(/this host has no check that says whether it answers|este host não tem nenhuma checagem que diga se ele responde/i),
  ).toBeVisible();
});
