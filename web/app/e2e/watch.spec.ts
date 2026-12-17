// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 090 in the browser, with no AI configured: someone takes an incident, Epiak watches the
// condition its rule gives, a person changes it on the page and says what they did, the service
// comes back, and the watch goes from "0 of 30 passes" to "The fix held", without closing anything
// itself. The watcher looks once a minute and the condition must cover five minutes, so this test
// takes about seven.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as TCPServer } from "node:net";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let send: Awaited<ReturnType<typeof session>>["send"];
let incident: number;
let port: number;
let service: TCPServer | undefined;

async function freePort(): Promise<number> {
  return new Promise((resolve) => {
    const s = createServer();
    s.listen(0, "127.0.0.1", () => {
      const p = (s.address() as { port: number }).port;
      s.close(() => resolve(p));
    });
  });
}

test.beforeAll(async () => {
  test.setTimeout(180_000); // the incident opens within a minute on a quiet machine, not on a busy runner
  port = await freePort(); // nothing listens on it yet: the check fails
  srv = await start();
  ({ send } = await session(srv.url));
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  await send("POST", "/checks", { host: "web1", name: "app", type: "tcp", params: { port }, interval_s: 10, confirm_s: 0 });
  incident = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number; root: string }[]).find((i) => i.root.startsWith("check:"))?.id);
  await send("POST", `/incidents/${incident}/ack`);
  // Taking it starts the rule's watch.
  await waitFor(async () => ((await send("GET", `/incidents/${incident}`)) as { watch: { current: unknown } | null }).watch?.current ?? undefined);
});

test.afterAll(async () => {
  service?.close();
  await srv?.stop();
});

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

test("a watch goes from held for none to the fix held", async ({ page }) => {
  test.setTimeout(10 * 60_000);
  await login(page, `/incidents/${incident}`);
  const panel = page.getByRole("region", { name: "Watching the fix" });
  await expect(panel).toContainText("passes 90 checks in a row");
  await expect(panel).toContainText("From the incident's rule.");
  await expect(panel).toContainText("0 of 90 passes");

  // A person chooses five minutes' worth and says what they did.
  await panel.getByRole("button", { name: "Change" }).click();
  const form = panel.getByRole("form", { name: "Watch the fix" });
  await form.getByLabel(/Passes in a row/).fill("2");
  await expect(form.getByText("From 3 to 1000 passes, covering at least 5 minutes.")).toBeVisible();
  await form.getByLabel(/Passes in a row/).fill("30");
  await form.getByLabel("What did you do?").fill("Started the app again");
  await form.getByRole("button", { name: "Start watching" }).click();
  await expect(panel).toContainText("0 of 30 passes");
  await expect(panel).toContainText("The person on it noted: “Started the app again”.");
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => v.id)).toEqual([]);

  // The service comes back: the check passes, the engine closes the incident by its own rule, and
  // the watch keeps counting until the fix held.
  service = createServer((sock) => sock.end());
  await new Promise<void>((r) => service?.listen(port, "127.0.0.1", r));
  await expect(panel.getByRole("progressbar")).not.toHaveAttribute("aria-valuenow", "0", { timeout: 3 * 60_000 });
  await expect(panel).toContainText(/The fix held\. The condition was that .*passes 30 checks in a row\./, { timeout: 8 * 60_000 });
  await expect(page.getByRole("region", { name: "What happened" })).toContainText("The fix held");

  const draft = await waitFor(async () => {
    const list = (await send("GET", "/knowledge?status=draft")) as { entries: { id: number }[] };
    return list.entries[0]?.id;
  });
  const entry = (await send("GET", `/knowledge/${draft}`)) as { body: string; fields: Record<string, string> };
  expect(entry.body).toContain("the fix held");
  expect(entry.fields.fix).toBe("Started the app again");
});

test("the watch fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page, `/incidents/${incident}`);
  await expect(page.getByRole("region", { name: "Watching the fix" })).toBeVisible();
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
});
