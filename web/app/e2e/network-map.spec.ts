// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The network map (spec 068, #245): the whole network is one tree, or one per subnet; the view is
// remembered, the legend keeps one kind, and clicking a node opens its details card with a link to
// the host (or a second click opens the host directly).
import { expect, test } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "192.0.2.10" });
  await send("POST", "/hosts", { name: "db1", address: "192.0.2.11" });
});
test.afterAll(async () => srv?.stop());

test("the map draws the network, groups it by subnet, remembers the view, inspects a node and opens a host", async ({ page }) => {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent("/network-map")}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("region", { name: /^(whole network|rede inteira)$/i })).toBeVisible();
  await expect(page.getByRole("link", { name: /web1/ })).toBeVisible();

  await page.getByRole("button", { name: /^host\s*\d+$/i }).click();
  await expect(page.getByRole("button", { name: /^host\s*\d+$/i })).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("button", { name: /show all|mostrar tudo/i }).click();

  await page.getByRole("radio", { name: /^(subnet|sub-rede)$/i }).click();
  await expect(page.getByRole("region", { name: "192.0.2.0/24", exact: true })).toBeVisible();

  await page.getByRole("radio", { name: /radial/i }).click();
  await page.reload();
  await expect(page.getByRole("radio", { name: /radial/i })).toBeChecked();

  await page.getByRole("link", { name: /web1/ }).click();
  const details = page.getByRole("complementary", { name: /node details|detalhes do nó/i });
  await expect(details).toBeVisible();
  await details.getByRole("link", { name: /open host|abrir host/i }).click();
  await expect(page).toHaveURL(/\/hosts\/web1$/);
});
