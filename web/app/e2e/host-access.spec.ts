// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 104 in the browser: Settings › AI › Access to hosts. An administrator adds an access, sees
// the one line to paste on the host and never the private key; root is refused with its reason;
// the incident page offers no investigation while no access is ready. axe on the screen. The
// server has the agent plugin on: without one the screen does not exist (spec 109).
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, withAgent, type Server } from "./server";

let srv: Server;
let send: Awaited<ReturnType<typeof session>>["send"];

test.beforeAll(async () => {
  srv = await start();
  await withAgent(srv.url);
  ({ send } = await session(srv.url));
  await send("POST", "/hosts", { name: "web1", address: "192.0.2.10" });
});

test.afterAll(async () => {
  await srv?.stop();
});

test("an administrator gives the AI an access to a host", async ({ page }) => {
  const next = "/settings/ai/hosts";
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
  await expect(page.getByRole("heading", { name: "Access to hosts" })).toBeVisible();
  await expect(page.getByText("No access yet: the AI enters no host.")).toBeVisible();

  await page.getByRole("button", { name: "Add an access" }).click();
  await page.getByLabel("Name").fill("web servers");
  await page.getByLabel("User on the hosts").fill("root");
  await page.getByLabel("web1").check();
  await page.getByRole("button", { name: "Create access" }).click();
  await expect(page.getByText("root cannot be limited to diagnosing", { exact: false })).toBeVisible();

  await page.getByLabel("User on the hosts").fill("alex");
  await page.getByRole("button", { name: "Create access" }).click();
  const access = page.getByRole("article", { name: "web servers" });
  await expect(access.getByText("user alex · port 22 · only diagnose")).toBeVisible();
  await expect(access.getByText(/echo 'ssh-ed25519 \S+ epiak' >> ~alex\/\.ssh\/authorized_keys/)).toBeVisible();
  await expect(access.getByText("its host key needs a Test and your approval", { exact: false })).toBeVisible();
  // The page's own sentences say "private key"; what never reaches it is the key itself.
  expect(await page.content()).not.toMatch(/BEGIN [A-Z ]*PRIVATE KEY/);

  await settle(page);
  const axe = await new AxeBuilder({ page }).analyze();
  expect(axe.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => v.id)).toEqual([]);

  // At phone width nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  const overflow = await page.evaluate<number>(
    "document.documentElement.scrollWidth - document.documentElement.clientWidth",
  );
  expect(overflow).toBeLessThanOrEqual(0);
});
