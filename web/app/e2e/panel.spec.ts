// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// US5: a panel link works once, the panel shows the overview with no login, and stops when
// revoked (spec 004, T025, SC-009). A panel with charts shows its board, and reads nothing else
// (spec 024).
import { expect, test } from "@playwright/test";
import { session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
});
test.afterAll(async () => srv?.stop());

test("panel claim, second device refused, revocation", async ({ browser }) => {
  test.skip(test.info().project.name !== "desktop", "a panel is a large screen");
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  const panel = (await send("POST", "/panels", { name: "office TV" })) as { id: number; link: string };
  const path = panel.link.slice(panel.link.indexOf("/panel"));

  const tv = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1920, height: 1080 } });
  const page = await tv.newPage();
  await page.goto(srv.url + path);
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  await expect(page.getByText("web1")).toBeVisible();
  expect(page.url()).not.toContain("#"); // the code left the address bar

  const other = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage();
  await other.goto(srv.url + path);
  await expect(other.getByRole("heading", { name: /does not work|não funciona/i })).toBeVisible();

  // The panel reads the overview only.
  expect((await page.request.get(srv.url + "/api/v1/hosts")).status()).toBe(403);

  await send("DELETE", `/panels/${panel.id}`);
  await expect(page.getByRole("heading", { name: /revoked|revogado/i })).toBeVisible({ timeout: 60_000 });
  await tv.close();
});

test("a panel with charts shows its board and reads only that", async ({ browser }) => {
  test.skip(test.info().project.name !== "desktop", "a panel is a large screen");
  const { send } = await session(srv.url);
  const panel = (await send("POST", "/panels", {
    name: "wall of charts",
    content: "charts",
    charts: [{ title: "Load of the lab", kind: "query", expr: "node_load1", unit: "none", period: "1h" }],
  })) as { id: number; link: string };
  const path = panel.link.slice(panel.link.indexOf("/panel"));

  const tv = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1920, height: 1080 } });
  const page = await tv.newPage();
  await page.goto(srv.url + path);
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Load of the lab" })).toBeVisible();

  // Its own chart's query is answered; the overview and any other query are not.
  expect((await page.request.get(srv.url + "/prometheus/api/v1/query?query=node_load1")).status()).toBe(200);
  expect((await page.request.get(srv.url + "/prometheus/api/v1/query?query=up")).status()).toBe(403);
  expect((await page.request.get(srv.url + "/prometheus/api/v1/labels")).status()).toBe(403);
  expect((await page.request.get(srv.url + "/api/v1/overview")).status()).toBe(403);

  await send("DELETE", `/panels/${panel.id}`);
  await tv.close();
});
