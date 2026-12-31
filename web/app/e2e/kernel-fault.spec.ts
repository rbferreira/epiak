// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 121 in the browser: the "Known fault" panel on an incident's page. An administrator accepts
// the fault for its kernel and stops accepting it; a viewer reads the offer and gets no button; a
// fault that cannot be accepted says why. The incident is a real one of this server; what the
// kernel logged is answered through page.route (as health.spec.ts does): what is under test is the
// screen, not the agent that reads the kernel log.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let incident: number;

const FAULT = "arch/x86/mm/pat/set_memory.c:721";
const RELEASE = "7.0.14-32-pve";

interface View {
  host: string;
  flag: string;
  fault: string;
  release: string;
  several: boolean;
  accepted: { by: string; at: string; fault: string; release: string } | null;
}

const one: View = { host: "web1", flag: "warning", fault: FAULT, release: RELEASE, several: false, accepted: null };

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  await send("POST", "/users", { username: "vera", password: PASSWORD, role: "viewer" });
  incident = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number }[])[0]?.id);
});

test.afterAll(async () => srv?.stop());

// A refetch of the incident may still be in flight when a test ends.
test.afterEach(async ({ page }) => page.unrouteAll({ behavior: "ignoreErrors" }));

// kernelFault answers the incident with a kernel fault on it, and the two writes of the panel. It
// returns what the page sent.
async function kernelFault(page: Page, first: View): Promise<string[]> {
  let view = first;
  const sent: string[] = [];
  await page.route(
    (u) => u.pathname === `/api/v1/incidents/${incident}`,
    async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const res = await route.fetch();
      const body = (await res.json()) as object;
      await route.fulfill({ response: res, json: { ...body, kernel_fault: view } });
    },
  );
  await page.route(
    (u) => u.pathname === `/api/v1/incidents/${incident}/kernel-fault/accept`,
    async (route) => {
      const method = route.request().method();
      sent.push(method);
      view = method === "POST" ? { ...view, accepted: { by: ADMIN, at: "2026-12-03T09:00:00Z", fault: view.fault, release: view.release } } : { ...view, accepted: null };
      await route.fulfill({ status: 200, json: view });
    },
  );
  return sent;
}

async function login(page: Page, user: string) {
  await page.goto(`${srv.url}/login?next=/incidents/${incident}`);
  await page.getByLabel(/username|usuário/i).fill(user);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === `/incidents/${incident}`);
}

// sound: nothing serious for a screen reader, and nothing wider than the screen.
async function sound(page: Page) {
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical")).toEqual([]);
  expect(await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);
}

test("an administrator accepts a known fault for its kernel, and stops accepting it", async ({ page }) => {
  const sent = await kernelFault(page, one);
  await login(page, ADMIN);
  const panel = page.getByRole("region", { name: "Known fault" });
  await expect(panel).toContainText(`the kernel ${RELEASE} logged one fault of this kind: ${FAULT}`);
  await sound(page);

  await panel.getByRole("button", { name: "Accept for this kernel" }).click();
  await expect(panel).toContainText(`${ADMIN} accepted ${FAULT} as known on kernel ${RELEASE}`);
  await expect(panel.getByRole("button", { name: "Accept for this kernel" })).toHaveCount(0);
  await sound(page);

  await panel.getByRole("button", { name: "Stop accepting" }).click();
  await expect(panel.getByRole("button", { name: "Accept for this kernel" })).toBeVisible();
  expect(sent).toEqual(["POST", "DELETE"]);
});

test("a viewer reads the offer and is given no button", async ({ page }) => {
  await kernelFault(page, one);
  await login(page, "vera");
  const panel = page.getByRole("region", { name: "Known fault" });
  await expect(panel).toContainText("An administrator who knows it is harmless can accept it for this kernel");
  await expect(panel.getByRole("button")).toHaveCount(0);
});

test("a fault that cannot be accepted says why", async ({ page }) => {
  await kernelFault(page, { ...one, fault: "", several: true });
  await login(page, ADMIN);
  const panel = page.getByRole("region", { name: "Known fault" });
  await expect(panel).toContainText("more than one fault of this kind");
  await expect(panel.getByRole("button")).toHaveCount(0);
  await sound(page);
});

test("an incident with no kernel fault has no panel", async ({ page }) => {
  await login(page, ADMIN);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("closed");
  await expect(page.getByRole("region", { name: "Known fault" })).toHaveCount(0);
});
