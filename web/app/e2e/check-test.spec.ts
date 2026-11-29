// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 088: the check editor's Test button runs the check once with the form as it is, shows the
// result and what a JSON path found, and stores nothing.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as HttpServer } from "node:http";
import type { AddressInfo } from "node:net";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
let send: Awaited<ReturnType<typeof session>>["send"];
let target: HttpServer;
let base = "";
let seen: { path: string; auth: string }[] = [];
let tokenTarget: HttpServer;
let tokenBase = "";
let tokenSeen: string[] = [];

const LONG = "Q".repeat(300);

test.beforeAll(async () => {
  srv = await start();
  ({ send } = await session(srv.url));
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  target = createServer((req, res) => {
    seen.push({ path: req.url ?? "", auth: req.headers.authorization ?? "" });
    const body: Record<string, string> = {
      "/health": JSON.stringify({ status: "degraded" }),
      "/empty": JSON.stringify({ status: "" }),
      "/long": JSON.stringify({ token: LONG }),
    };
    const answer = (): void => {
      res.setHeader("Content-Type", "application/json");
      res.end(body[req.url ?? ""] ?? "{}");
    };
    if (req.url === "/slow") setTimeout(answer, 1500);
    else answer();
  });
  await new Promise<void>((r) => target.listen(0, "127.0.0.1", r));
  base = `http://127.0.0.1:${(target.address() as AddressInfo).port}`;
  tokenTarget = createServer((req, res) => {
    tokenSeen.push(req.headers.authorization ?? "");
    res.end("{}");
  });
  await new Promise<void>((r) => tokenTarget.listen(0, "127.0.0.1", r));
  tokenBase = `http://127.0.0.1:${(tokenTarget.address() as AddressInfo).port}`;
});
test.afterAll(async () => {
  target?.close();
  tokenTarget?.close();
  await srv?.stop();
});

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

const checkCount = async () => ((await send("GET", "/checks")) as unknown[]).length;
const result = (page: Page) => page.getByTestId("check-test-result");
const testButton = (page: Page) => page.getByRole("button", { name: "Test", exact: true });
const overflow = (page: Page) => page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");

async function openNewHttp(page: Page, name: string, path: string) {
  await login(page, "/hosts/web1");
  await page.getByRole("button", { name: "Add check" }).click();
  await page.getByRole("radio", { name: /HTTP\(S\)/ }).check();
  await page.getByRole("textbox", { name: "Name" }).fill(name);
  await page.getByRole("textbox", { name: "URL" }).fill(base + path);
}

test("a new check is tried before it is saved, and nothing is stored", async ({ page }) => {
  const before = await checkCount();
  await openNewHttp(page, "health", "/health");
  // The region that announces the result is in the page before any test, and empty.
  await expect(result(page)).toHaveAttribute("role", "status");
  await expect(result(page)).toHaveAttribute("aria-live", "polite");
  await expect(result(page).locator("p")).toHaveCount(0);

  await page.getByRole("textbox", { name: "Path", exact: true }).fill("status");
  await page.getByLabel("Comparison").selectOption("equals");
  await page.getByRole("textbox", { name: "Value", exact: true }).fill("ok");
  await testButton(page).click();
  await expect(result(page)).toContainText("Down: status is degraded, expected ok");
  await expect(result(page)).toContainText("Value found: degraded");

  // Fixed in the form, tried again: up, with what the path finds.
  await page.getByRole("textbox", { name: "Value", exact: true }).fill("degraded");
  await expect(result(page).locator("p")).toHaveCount(0); // any change clears the answer
  await testButton(page).click();
  await expect(result(page)).toContainText(/Up in \d+ ms/);
  await expect(result(page)).toContainText("Value found: degraded");
  await settle(page);
  await new AxeBuilder({ page }).analyze().then((r) => {
    const serious = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
    expect(serious.map((v) => `${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
  });

  expect(await checkCount()).toBe(before);
  const audit = (await send("GET", "/audit")) as { action: string; detail: Record<string, unknown> }[];
  const tested = audit.filter((e) => e.action === "check.test");
  expect(tested).toHaveLength(2);
  expect(tested[0].detail.target).toBe(base + "/health");
});

test("an empty text found is a value, and a long one wraps at 390 px", async ({ page }) => {
  await openNewHttp(page, "empty", "/empty");
  await page.getByRole("textbox", { name: "Path", exact: true }).fill("status");
  await testButton(page).click();
  await expect(result(page)).toContainText("Value found: an empty text");

  await page.getByRole("textbox", { name: "URL" }).fill(base + "/long");
  await page.getByRole("textbox", { name: "Path", exact: true }).fill("token");
  await testButton(page).click();
  await expect(result(page)).toContainText("Value found: " + "Q".repeat(100) + "…");
  await expect(result(page)).not.toContainText("Q".repeat(101));
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(result(page).locator("p")).toBeVisible();
  expect(await overflow(page)).toBeLessThanOrEqual(0);
});

test("an answer that arrives after the form changed is not shown", async ({ page }) => {
  await openNewHttp(page, "slow", "/slow");
  await testButton(page).click();
  await expect(page.getByRole("button", { name: "Testing…" })).toBeDisabled();
  await page.getByRole("textbox", { name: "Name" }).fill("slow-edited");
  await expect(testButton(page)).toBeEnabled({ timeout: 10_000 }); // the test finished
  await expect(result(page).locator("p")).toHaveCount(0);
  // Tried again with the form as it is now, the answer is shown.
  await testButton(page).click();
  await expect(result(page)).toContainText(/Up in \d+ ms/, { timeout: 10_000 });
});

test("a stored secret is used for the stored address and never for another", async ({ page }) => {
  const made = (await send("POST", "/checks", {
    name: "secured",
    type: "http",
    host: "web1",
    params: { url: tokenBase + "/", auth_kind: "bearer" },
    secret: "tok-stored",
  })) as { id: number };
  await login(page, `/checks/${made.id}`);
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  tokenSeen = [];
  await testButton(page).click();
  await expect(result(page)).toContainText(/Up in \d+ ms/);
  expect(tokenSeen).toEqual(["Bearer tok-stored"]);

  // Another address: refused, the secret is asked for again, and nothing is sent anywhere.
  seen = [];
  await page.getByRole("textbox", { name: "URL" }).fill(base + "/health");
  await testButton(page).click();
  await expect(result(page).locator("p")).toHaveCount(1);
  await expect(result(page)).not.toContainText("Up in");
  expect(seen).toEqual([]);
  expect(tokenSeen).toEqual(["Bearer tok-stored"]);
});
