// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Screenshots of every screen for a look by eye, against an Epiak with data (EPIAK_URL,
// EPIAK_USER, EPIAK_PASSWORD, and EPIAK_HOST for a host with metrics). Not part of CI.
import { expect, test } from "@playwright/test";

test.skip(!process.env.EPIAK_LOOK, "set EPIAK_LOOK to a directory to take the screenshots");

const base = process.env.EPIAK_URL ?? "https://127.0.0.1:8443";

test("screens", async ({ page }, info) => {
  test.setTimeout(180_000);
  await page.goto(base + "/login");
  await page.getByLabel(/username|usuário/i).fill(process.env.EPIAK_USER ?? "admin");
  await page.getByLabel(/^password|^senha/i).fill(process.env.EPIAK_PASSWORD ?? "");
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  const dir = process.env.EPIAK_LOOK ?? "look";
  const host = process.env.EPIAK_HOST ?? "";
  const paths: [string, string][] = [
    ["overview", "/"],
    ["incidents", "/incidents"],
    ["host", "/hosts/" + host],
    ["charts", "/charts"],
    ["availability", "/availability"],
    ["explore", "/explore"],
    ["panels", "/charts/panels"],
    ["settings", "/settings/me"],
    ["newhost", "/hosts/new"],
    ["newchannel", "/channels/new"],
  ];
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    for (const [name, path] of paths) {
      await page.goto(base + path);
      await page.waitForTimeout(name === "host" ? 3000 : 800);
      await page.screenshot({ path: `${dir}/${info.project.name}-${name}-${scheme}.png`, fullPage: true });
    }
  }
});
