// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What opens over a screen is over all of it (#456): in the glass looks each panel is a layer of its
// own, and a menu opened in one was covered by the next. Every menu that opens in place, in each look.
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";
import { settle } from "./settle";

let srv: Server;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  srv = await start();
  const { send } = await session(srv.url);
  for (const [i, name] of ["nas1", "web1", "web2"].entries())
    await send("POST", "/hosts", { name, address: "127.0.0.1", ping: false, labels: { role: i ? "web" : "storage", site: "a" } });
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 60, confirm_s: 0, severity: "high" });
  await send("POST", "/me/views", { name: "web tier", search: "web", label: "" }); // the button of the saved views shows once there is one
  await send("POST", "/users", { username: "bia", password: PASSWORD, role: "viewer" });
});
test.afterAll(async () => srv?.stop());

const range = (p: Page) => p.locator("main button[aria-expanded][aria-controls]:not([aria-controls=saved-views-panel])").first().click();
const views = (p: Page) => p.locator("main [aria-controls=saved-views-panel]").click();
const row = (which: "first" | "last") => (p: Page) => p.locator("main [class*=menuWrap] > button")[which]().click();
const MENUS: [string, (p: Page) => Promise<void>][] = [
  ["/availability", range],
  ["/availability", (p) => p.locator("main [class*=pickButton]").click()],
  ["/incidents?view=resolved", range],
  ["/insights", range],
  ["/insights", views],
  ["/settings/inside", range],
  ["/hosts", views],
  ["/hosts", row("first")],
  ["/hosts", row("last")],
  ["/settings/users", row("last")],
  ["/hosts/new", async (p) => {
    await p.getByRole("button", { name: /add (a )?label/i }).click();
    await p.locator("main [role=combobox]").first().press("ArrowDown");
  }],
];

async function login(page: Page) {
  await page.goto(`${srv.url}/login`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
}

// covered is the points of the open menu, on a grid, where something else is drawn over it.
const covered = `(() => {
  const m = [...document.querySelectorAll("main [data-float]:not([hidden])")].find((e) => e.getClientRects().length);
  if (!m) return "nothing opened";
  m.scrollIntoView({ block: "center", inline: "center" });
  const r = m.getBoundingClientRect(), out = [];
  for (let i = 1; i < 12; i++) for (let j = 1; j < 12; j++) {
    const x = r.left + (r.width * i) / 12, y = r.top + (r.height * j) / 12;
    if (x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) continue;
    const at = document.elementFromPoint(x, y);
    if (at && !m.contains(at) && !at.closest("header, nav")) out.push(at.tagName + "." + at.className);
  }
  return [...new Set(out)].join(" | ");
})()`;

for (const look of ["instrument", "glass-a", "glass-b"])
  test(`nothing covers an open menu in ${look}`, async ({ page }) => {
    test.setTimeout(120_000);
    page.setDefaultTimeout(8_000); // a menu that is not there fails at once
    await login(page);
    await page.evaluate(`localStorage.setItem("epiak.look", ${JSON.stringify(look)})`);
    for (const [i, [path, open]] of MENUS.entries()) {
      await page.goto(srv.url + path);
      await settle(page);
      await open(page).catch((e: Error) => expect.soft(e.message.split("\n")[0], `${i} ${path} opens`).toBe(""));
      await settle(page);
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${test.info().project.name}-${look}-${i}.png` });
      expect.soft(await page.evaluate(covered), `${i} ${path}`).toBe("");
    }
  });
