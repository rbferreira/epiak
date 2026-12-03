// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 089: the set-up a new installation asks of its administrator, the two-step sign-in, a
// session ended from another browser, and the re-authentication dialog repeating an action. The
// test plays the phone: it computes the codes from the secret the page shows.
import { expect, test, type Browser, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, start, totp, type Server } from "./server";

let srv: Server;
let secret = "";
let lastStep = 0;

test.beforeAll(async () => {
  // The default of a new installation: two-factor required for administrators. A short window, so
  // the dialog can be seen without waiting ten minutes.
  srv = await start({ twoFactor: true, reauthWindow: "10s" });
});
test.afterAll(async () => srv?.stop());
test.beforeEach(() => {
  test.skip(test.info().project.name !== "desktop", "one installation, one administrator");
  test.setTimeout(150_000);
});

// nextCode is a code Epiak has not accepted yet: a code works once, so each sign-in takes the next
// time step, waiting for it when the window does not reach it yet.
async function nextCode(): Promise<string> {
  const now = Math.floor(Date.now() / 30000);
  const step = Math.max(now, lastStep + 1);
  if (step > now + 1) await new Promise((r) => setTimeout(r, (step - 1) * 30000 - Date.now() + 500));
  lastStep = step;
  return totp(secret, step - Math.floor(Date.now() / 30000));
}

async function password(page: Page) {
  await page.goto(srv.url + "/login");
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

async function signIn(page: Page) {
  await password(page);
  await page.getByLabel(/code from your authenticator app|código do seu app autenticador/i).fill(await nextCode());
  await page.getByRole("button", { name: /^sign in$|^entrar$/i }).click();
  await page.waitForURL((u) => u.pathname === "/");
}

async function newPage(browser: Browser, width = 1280): Promise<Page> {
  const ctx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width, height: 844 } });
  return ctx.newPage();
}

test("a new installation asks its administrator to set up two-factor, then signs in in two steps", async ({ page, browser }) => {
  await password(page);
  // An install with no EPIAK_BACKUP_PASSWORD shows the backup password once, before anything else.
  await expect(page.getByTestId("backup-password")).toHaveText(/^\S{32}$/);
  await page.getByRole("button", { name: /i saved it/i }).click();
  await page.waitForURL((u) => u.pathname === "/two-factor");
  await expect(page.getByRole("heading", { name: /set up two-factor sign-in/i })).toBeVisible();
  await page.getByRole("button", { name: /set up two-factor/i }).click();
  await expect(page.getByRole("img", { name: /qr code/i })).toBeVisible();
  secret = ((await page.getByTestId("totp-secret").locator("code").textContent()) ?? "").trim();
  expect(secret).toMatch(/^[A-Z2-7]{32}$/);
  // Turning it on needs the window, which this server keeps for 10 s only: past it, the dialog
  // asks for the password (no code yet), and the request goes on.
  const reauth = page.getByRole("dialog", { name: /confirm it is you/i });
  const codes = page.getByTestId("recovery-codes");
  // A wrong code (the app's code rolled over while typing) says so and keeps the set-up and its
  // secret: the session is not thrown out to the sign-in.
  await page.getByLabel(/type the code the app shows/i).fill("000000");
  await page.getByRole("button", { name: /^turn on$/i }).click();
  const refused = page.locator("form").getByRole("alert");
  await expect(reauth.or(refused)).toBeVisible();
  if (await reauth.isVisible()) {
    await reauth.getByLabel(/^password/i).fill(PASSWORD);
    await reauth.getByRole("button", { name: /^confirm$/i }).click();
  }
  await expect(refused).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/two-factor");
  await expect(page.getByTestId("totp-secret").locator("code")).toHaveText(secret);
  await page.getByLabel(/type the code the app shows/i).fill(await nextCode());
  await page.getByRole("button", { name: /^turn on$/i }).click();
  await expect(reauth.or(codes)).toBeVisible();
  if (await reauth.isVisible()) {
    await reauth.getByLabel(/^password/i).fill(PASSWORD);
    await reauth.getByRole("button", { name: /^confirm$/i }).click();
  }
  await expect(codes.locator("li")).toHaveCount(10);
  await page.getByRole("button", { name: /i saved them/i }).click();
  await page.waitForURL((u) => u.pathname === "/");

  // The second step, on a phone's width: one field, no sideways scroll.
  const phone = await newPage(browser, 390);
  await password(phone);
  const field = phone.getByLabel(/code from your authenticator app/i);
  await expect(field).toHaveAttribute("autocomplete", "one-time-code");
  expect(await phone.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);
  await field.fill("000000");
  await phone.getByRole("button", { name: /^sign in$/i }).click();
  await expect(phone.getByRole("alert")).toBeVisible();
  await field.fill(await nextCode());
  await phone.getByRole("button", { name: /^sign in$/i }).click();
  await phone.waitForURL((u) => u.pathname === "/");
  await phone.context().close();
});

test("a session ended from another browser is signed out", async ({ page, browser }) => {
  test.skip(!secret, "needs the set-up of the test before");
  await signIn(page);
  const other = await newPage(browser);
  await signIn(other);
  await page.goto(srv.url + "/settings/me");
  const sessions = page.getByRole("table", { name: /^sessions$/i });
  await expect(sessions.getByText(/this session/i)).toBeVisible();
  await page.getByRole("button", { name: /end (the|all) .*other session/i }).click();
  await expect(sessions.getByTestId("session-row")).toHaveCount(1);
  await other.goto(srv.url + "/settings/me");
  await other.waitForURL((u) => u.pathname === "/login");
  await other.context().close();
});

test("re-authentication asks for the password and a code, then repeats the action", async ({ page }) => {
  test.skip(!secret, "needs the set-up of the test before");
  await signIn(page);
  await page.goto(srv.url + "/settings/tokens");
  await page.waitForTimeout(11_000); // past the 10 s window this server was started with
  await page.getByRole("textbox", { name: "Name" }).fill("after-reauth");
  await page.getByRole("button", { name: "Create token" }).click();
  const dialog = page.getByRole("dialog", { name: /confirm it is you/i });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel(/^password/i).fill(PASSWORD);
  await dialog.getByLabel(/code from your authenticator app/i).fill(await nextCode());
  await dialog.getByRole("button", { name: /^confirm$/i }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Token created. This is its value:")).toBeVisible();
});

// Spec 110: no "Turn off" row is ever missing. Under "Administrators" it says who requires it and
// links to the policy; choosing "Nobody" says what that means for the one choosing; after turning
// two-factor off, the warning stays.
test("the row that cannot turn it off says why, and a way out ends in a standing warning", async ({ page }) => {
  test.skip(!secret, "needs the set-up of the test before");
  const reauth = page.getByRole("dialog", { name: /confirm it is you/i });
  // after clicks what asks for the password and a code, then waits for done.
  const after = async (done: () => Promise<void>) => {
    await page.waitForTimeout(600);
    if (await reauth.isVisible()) {
      await reauth.getByLabel(/^password/i).fill(PASSWORD);
      await reauth.getByLabel(/code from your authenticator app/i).fill(await nextCode());
      await reauth.getByRole("button", { name: /^confirm$/i }).click();
    }
    await done();
  };
  await signIn(page);
  await page.goto(srv.url + "/settings/me");
  const off = page.getByRole("button", { name: /^turn off$/i });
  await expect(off).toBeDisabled();
  await expect(page.getByText(/this installation requires two-factor of administrators/i)).toBeVisible();
  await page.getByRole("link", { name: /change who must use it/i }).click();
  await page.waitForURL((u) => u.pathname === "/settings/server");

  await page.getByRole("radio", { name: /^nobody/i }).check();
  await page.getByRole("button", { name: /^save$/i }).click();
  await after(async () => {
    await expect(page.getByText(/you may turn yours off in my settings/i)).toBeVisible();
  });
  await page.getByRole("link", { name: /turn yours off in my settings/i }).click();
  await page.waitForURL((u) => u.pathname === "/settings/me");
  await expect(off).toBeEnabled();
  await off.click();
  await page.getByRole("dialog", { name: /turn off two-factor sign-in/i }).getByRole("button", { name: /^turn off$/i }).click();
  await after(async () => {
    await expect(page.getByTestId("password-only-warning")).toBeVisible();
  });
  await expect(page.getByTestId("password-only-warning")).toContainText(/password alone opens everything/i);
  // It stays on a reload, and on the Settings page; at a phone's width nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(srv.url + "/settings");
  await expect(page.getByTestId("password-only-warning")).toBeVisible();
  expect(await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);
});
