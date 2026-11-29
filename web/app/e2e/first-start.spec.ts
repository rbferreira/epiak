// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// US4: a fresh install, the forced password change, the backup password shown once, the first
// steps, a host added with ping and a Telegram channel with a test (spec 004, T021, SC-004). There
// is no default password: the administrator's one-time password comes from the log (spec 082).
import { expect, test } from "@playwright/test";
import { start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start({ firstStart: true });
});
test.afterAll(async () => srv?.stop());

test("first five minutes", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "one fresh install is enough");
  const oneTime = srv.oneTime ?? "";
  await page.goto(srv.url);
  await page.getByLabel(/username|usuário/i).fill("admin");
  await page.getByLabel(/^password|^senha/i).fill("admin");
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("alert")).toBeVisible(); // admin/admin is not a password any more

  await page.getByLabel(/^password|^senha/i).fill(oneTime);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.getByLabel(/current password|senha atual/i).fill(oneTime);
  await page.getByLabel(/12/).fill("a-much-better-password");
  await page.getByLabel(/again|novamente|de novo/i).fill("a-much-better-password");
  await page.getByRole("button", { name: /change password|alterar senha/i }).click();

  await expect(page.getByTestId("backup-password")).toHaveText(/^\S{32}$/);
  await page.getByRole("button", { name: /saved|salvei/i }).click();

  await page.getByRole("link", { name: /add a host|adicionar um host/i }).first().click();
  await page.getByLabel(/^name|^nome/i).fill("web1");
  await page.getByLabel(/^address|^endereço/i).fill("127.0.0.1");
  await page.getByRole("button", { name: /^add$|^adicionar$/i }).click();
  await expect(page.getByRole("heading", { name: /web1/ })).toBeVisible();

  await page.goto(srv.url + "/channels/new");
  await page.getByLabel(/bot token|token do bot/i).fill("123456789:AAFakeTokenForTestsOnly_0123456789abc");
  await page.getByLabel(/chat id|id do chat/i).fill("123456789");
  await page.getByRole("button", { name: /add the channel|adicionar o canal|adicionar canal/i }).click();
  await page.getByRole("button", { name: /send a test|enviar um teste|enviar teste/i }).click();
  // No real Telegram here: the screen must say clearly whether the test was delivered.
  await expect(page.getByRole("alert").or(page.getByRole("status"))).toBeVisible({ timeout: 30_000 });
});
