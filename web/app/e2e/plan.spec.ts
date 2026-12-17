// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 114 whole: a real Epiak, the real Epibot and a model whose replies are written here. A person
// asks for something, reads what would change on one card, unticks an item, approves, and sees how
// it went. With SHOTS set to a folder, every state is photographed there, in both themes.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as Http } from "node:http";
import type { AddressInfo } from "node:net";
import { ADMIN, PASSWORD, session, start, withAgent, type Server } from "./server";
import { settle } from "./settle";

let srv: Server;
let model: Http;
let replies: unknown[] = [];
const SHOTS = process.env.SHOTS;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  model = createServer((req, res) => {
    req.resume().on("end", () => {
      const content = JSON.stringify(replies.shift() ?? { say: { text: "Nothing else is written here." } });
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ model: "script-1", choices: [{ message: { role: "assistant", content } }], usage: { prompt_tokens: 10, completion_tokens: 5 } }));
    });
  }).listen(0, "127.0.0.1");
  await new Promise((r) => model.once("listening", r));
  srv = await start();
  const { send } = await session(srv.url);
  for (const [name, labels] of [["nas1", { role: "storage" }], ["pve1", { role: "hypervisor" }], ["pve2", { role: "hypervisor" }]] as const)
    await send("POST", "/hosts", { name, address: "127.0.0.1", labels });
  await withAgent(srv.url, `http://127.0.0.1:${(model.address() as AddressInfo).port}/v1`);
});
test.afterAll(async () => {
  await srv?.stop();
  model?.close();
});

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname + u.search === next);
}

async function ask(page: Page, text: string) {
  if (test.info().project.name === "phone") await page.getByRole("link", { name: /new conversation/i }).first().click(); // the list is a screen of its own
  const field = page.getByRole("textbox", { name: /Epibot/ });
  await field.fill(text);
  await field.press("Enter");
}

// look checks what every state of the card owes: no serious violation, nothing wider than the page.
async function look(page: Page, name: string) {
  await settle(page);
  const r = await new AxeBuilder({ page }).analyze();
  expect(r.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${name}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
  expect(await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);
  if (!SHOTS) return;
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    await settle(page);
    await page.screenshot({ path: `${SHOTS}/${name}-${test.info().project.name}-${colorScheme}.png` });
  }
}

test("one card for three hosts: what all share once, one unticked, approved, and how it went", async ({ page }) => {
  const { send } = await session(srv.url);
  for (const name of ["nas1", "pve1", "pve2"]) await send("PATCH", `/hosts/${name}`, { labels: { role: "storage" } }, { "If-Match": String(((await send("GET", `/hosts/${name}`)) as { version: number }).version) });
  replies = [
    { consult: { tool: "find_action", args: { words: "put a label on hosts" } } },
    { consult: { tool: "do_action", args: { action: "PATCH /hosts/{name}", args: { labels: { role: "storage", tier: "core" } }, items: [{ name: "nas1" }, { name: "pve1" }, { name: "pve2" }], note: "The three hosts everything else depends on." } } },
    { say: { text: "pve1 and nas1 have tier=core now; you left pve2 out." } },
  ];
  await login(page, "/conversations");
  await ask(page, "Put the label tier=core on pve1, pve2 and nas1");
  const card = page.getByRole("region", { name: /^Change [23] hosts$/ }); // 3 asked, 2 in the end
  await expect(card).toBeVisible();
  await expect(card.getByText("+ tier = core")).toHaveCount(1); // said once, not three times
  await look(page, "hosts-waiting");
  await card.getByRole("checkbox", { name: "pve2" }).uncheck();
  await card.getByRole("button", { name: "Approve 2" }).click();
  await expect(card.getByText(/^2 done · 1 left out$/).first()).toBeVisible();
  await expect(page.getByText("you left pve2 out")).toBeVisible();
  await look(page, "hosts-done");
  const tiers = ((await send("GET", "/hosts")) as { name: string; labels: Record<string, string> }[]).map((h) => `${h.name}=${h.labels.tier ?? ""}`).sort();
  expect(tiers).toEqual(["nas1=core", "pve1=core", "pve2="]);
});

test("a person is created with the password typed on the card, which the agent never sees", async ({ page }) => {
  const username = "bia" + test.info().project.name;
  replies = [
    { consult: { tool: "do_action", args: { action: "POST /users", args: { username, role: "operator" } } } },
    { say: { text: "The account is there." } },
  ];
  await login(page, "/conversations");
  await ask(page, `Create the user ${username} as an operator`);
  const card = page.getByRole("region", { name: "Create 1 user" });
  await expect(card.getByText(username).first()).toBeVisible();
  const create = card.getByRole("button", { name: "Create 1 user" });
  await expect(create).toBeDisabled(); // until the password is typed
  await card.getByLabel("Password").fill("a-long-password-1");
  await look(page, "user-waiting");
  await create.click();
  // Its screen asks the administrator's own password again, and so does the card.
  const again = page.getByRole("dialog");
  await expect(again.or(page.getByText("The account is there."))).toBeVisible();
  if (await again.isVisible()) {
    await again.getByLabel(/password/i).fill(PASSWORD);
    await again.getByRole("button", { name: /continue|confirm/i }).click();
  }
  await expect(page.getByText("The account is there.")).toBeVisible();
  const { send } = await session(srv.url);
  expect(((await send("GET", "/users")) as { username: string }[]).map((u) => u.username)).toContain(username);
});

test("deleting says so on its button, and declining changes nothing", async ({ page }) => {
  replies = [
    { consult: { tool: "do_action", args: { action: "DELETE /hosts/{name}", args: { name: "nas1" } } } },
    { say: { text: "Nothing was deleted." } },
  ];
  await login(page, "/hosts/nas1");
  await page.goto(`${srv.url}/conversations`);
  await ask(page, "Delete this host");
  const card = page.getByRole("region", { name: "Delete 1 host" });
  await expect(card.getByRole("button", { name: "Delete 1 host" })).toBeVisible();
  await look(page, "delete-waiting");
  await card.getByRole("button", { name: "Decline" }).click();
  await expect(card.getByText(/Nothing changed/)).toBeVisible();
  await expect(page.getByText("Nothing was deleted.")).toBeVisible();
  const { send } = await session(srv.url);
  expect(((await send("GET", "/hosts")) as { name: string }[]).map((h) => h.name)).toContain("nas1");
});

test("a question with choices is answered with one tap", async ({ page }) => {
  replies = [
    { consult: { tool: "list_hosts", args: {} } },
    { say: { text: "Two hosts could be it.", asks: { question: "Which one did you mean?", choices: ["pve1", "pve2"] } } },
    { consult: { tool: "list_hosts", args: {} } },
    { say: { text: "It is pve2, then." } },
  ];
  await login(page, "/conversations");
  await ask(page, "How is pve?");
  const choices = page.getByRole("group", { name: /choices/i });
  await expect(choices.getByRole("button", { name: "pve2" })).toBeEnabled();
  await look(page, "asks");
  await choices.getByRole("button", { name: "pve2" }).click();
  await expect(page.getByText("It is pve2, then.")).toBeVisible();
  await expect(choices.getByRole("button", { name: "pve1" })).toBeDisabled(); // already answered
});
