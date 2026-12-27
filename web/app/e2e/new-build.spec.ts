// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A tab that outlived a release (spec 004, FR-032a; #821): the code of a screen it has not opened
// yet is gone under its old name, and the server's page names another build. The tab loads the
// page again and the screen opens, instead of "something went wrong".
import { expect, test } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  // The first sign-in of all shows the backup password: it is spent here, not on the page.
  await session(srv.url);
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

// Without the worker every request of the page passes through page.route; with it the failure is
// the same one, since a new worker drops the old build's cache.
test.use({ serviceWorkers: "block" });

test("a screen whose code is gone opens after the page loads the new build", async ({ page }) => {
  await page.goto(`${srv.url}/login`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(new RegExp(`^${srv.url}/$`));

  // The release: the screen's file answers 404 for as long as the old page lives (the browser asks
  // for it twice, to preload and to import), and the page the tab asks for names another build.
  let old = true;
  let missed = 0;
  page.on("request", (request) => {
    if (request.isNavigationRequest()) old = false;
  });
  await page.route(
    (url) => /^\/assets\/Incidents-.*\.js$/.test(url.pathname),
    (route) => {
      if (!old) return route.fallback();
      missed++;
      return route.fulfill({ status: 404, contentType: "application/json", body: "{}" });
    },
  );
  await page.route(
    (url) => url.pathname === "/",
    async (route) => {
      if (route.request().resourceType() !== "fetch") return route.fallback();
      const answer = await route.fetch();
      const body = (await answer.text()).replace(/\/assets\/index-[^"]+\.js/, "/assets/index-next.js");
      return route.fulfill({ response: answer, body });
    },
  );

  const loaded = page.waitForEvent("load");
  await page.getByRole("navigation", { name: /main|principal/i }).getByRole("link", { name: /incidents|incidentes/i }).click();
  await loaded;
  await expect(page).toHaveURL(/\/incidents/);
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.getByText(/something went wrong|algo deu errado/i)).toHaveCount(0);
  expect(missed).toBeGreaterThan(0);
});
