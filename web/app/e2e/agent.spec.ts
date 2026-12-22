// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The agent's conversation of spec 109 in the browser. No agent plugin runs in this test server, so
// the API of the conversation (contracts/rest.md) is mocked with page.route, as containers.spec.ts
// mocks the containers: what is under test is the screen. The incident's and the host's pages are
// real, to see the "Ask Epibot" button open the conversation about them.
import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { agentApi, answer, at, change, now, proposal } from "./agentMock";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";
import { settle } from "./settle";

let srv: Server;
let incident: number;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  incident = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number }[])[0]?.id);
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname + u.search === next);
}

async function noSeriousViolations(page: Page, where: string) {
  await settle(page);
  const r = await new AxeBuilder({ page }).analyze();
  expect(r.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${where}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
}

const overflow = (page: Page) => page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");

test("ask, see what it is doing, then the answer with its links and the folded steps", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the side bar is a desk's; the phone has its own test");
  const m = await agentApi(page);
  await login(page, "/conversations");
  await expect(page.getByRole("link", { name: "Epibot", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { level: 1, name: "New conversation" })).toBeVisible();

  // The suggestion fills the field; Enter sends, Shift+Enter breaks a line.
  await page.getByRole("button", { name: "What is open on web1?" }).click();
  const field = page.getByRole("textbox", { name: /Your question for Epibot/ });
  await expect(field).toHaveValue("What is open on web1?");
  await field.press("Shift+Enter");
  await expect(field).toHaveValue("What is open on web1?\n");
  await field.press("Backspace");
  await field.press("Enter");

  await expect(page.getByRole("status").filter({ hasText: "Consulting the incidents of web1…" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Ask", exact: true })).toBeDisabled();
  expect(m.posted[0]?.body).toEqual({ text: "What is open on web1?" });
  await expect(page).toHaveURL(/\/conversations\/7$/);

  const conclusion = page.getByText("The closed check on web1 has been failing since the port was shut.");
  await expect(conclusion).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText("Check first:")).toBeVisible();
  const fact = page.getByRole("link", { name: "Incident #15, open" });
  await expect(fact).toHaveAttribute("href", "/incidents/15");
  await expect(page.getByText("1 fact was left out because it had no source.")).toBeVisible();
  await expect(page.getByText("Incident", { exact: true })).toBeVisible(); // the fact's kind, as a mark
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("What is open on web1?");

  // The folded line opens the tools and the commands of the step.
  const line = page.getByText("Consulted 2 things in 6 s");
  await expect(line).toBeVisible();
  await expect(page.getByText("uptime")).toBeHidden();
  await line.click();
  await expect(page.getByText("the open incidents of web1")).toBeVisible();
  await expect(page.getByText("uptime")).toBeVisible();
  await expect(page.getByText("Why: to see whether it restarted")).toBeVisible();
  await expect(page.getByText("Reads only", { exact: true })).toBeVisible();
  await expect(page.getByText("up 3 days")).toBeHidden();
  await page.getByText("Output, 1 line").click();
  await expect(page.getByText("up 3 days")).toBeVisible();

  // The foot says what this conversation counts for and what the agent may do for this person.
  await expect(page.getByText(/The monthly token limit is set in Settings › AI/)).toBeVisible();
  await expect(page.getByText(/can look inside 2 hosts and proposes repairs and changes to Epiak/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Ask", exact: true })).toBeDisabled(); // nothing typed
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  await noSeriousViolations(page, "conversation");

  // The list names it, and a row's menu deletes it after a confirmation.
  await page.getByRole("link", { name: "New conversation" }).click();
  await expect(page.getByRole("link", { name: "What is open on web1?" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Today" })).toBeVisible();
  await page.getByRole("button", { name: "Actions for What is open on web1?" }).click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  await expect(page.getByRole("dialog")).toContainText("Delete “What is open on web1?”?");
  await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByRole("link", { name: "What is open on web1?" })).toHaveCount(0);
  expect(m.posted.at(-1)).toMatchObject({ method: "DELETE", path: "/7" });
});

test("a proposal waits for Approve and Reject, and afterwards says what ran and whether it recovered", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  const m = await agentApi(page);
  m.conversations.push({ id: 8, title: "Clean the disk of web1", subject_host: "web1", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() });
  m.entries[8] = [{ seq: 1, at: at(0), role: "person", body: { text: "Clean the disk of web1" } }, proposal("waiting")];
  await login(page, "/conversations/8");

  await expect(page.getByRole("heading", { name: "Proposed repair on web1" })).toBeVisible();
  await expect(page.getByText("The disk of web1 is full of old logs.")).toBeVisible();
  await expect(page.getByText("journalctl --vacuum-time=7d")).toBeVisible();
  await expect(page.getByText("Safe repair", { exact: true })).toBeVisible();
  await expect(page.getByText("The disk is under 80% full.")).toBeVisible();
  await expect(page.getByText("The old logs are gone for good.")).toBeVisible();
  await expect(page.getByText("Waiting", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Reject" })).toBeVisible();
  await noSeriousViolations(page, "proposal");

  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByText("The check stopped failing.")).toBeVisible();
  await expect(page.getByText("Done", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await page.getByText("What 1 command did").click();
  await expect(page.getByText("Vacuuming done")).toBeVisible();
  expect(m.posted.at(-1)).toMatchObject({ method: "POST", path: "/8/proposals/3/approve" });
});

// Spec 113: a change to Epiak the agent asked for is a card in Epiak's words, and nothing changes
// before Approve.
test("a change to Epiak waits for Approve and Reject, and afterwards says it was made", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  const m = await agentApi(page);
  m.conversations.push({ id: 9, title: "Mark gpu1 on demand", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() });
  m.entries[9] = [{ seq: 1, at: at(0), role: "person", body: { text: "Mark gpu1 on demand" } }, change("waiting")];
  await login(page, "/conversations/9");

  await expect(page.getByRole("heading", { name: "Change to Epiak" })).toBeVisible();
  await expect(page.getByText(/^Mark gpu1 On demand: when it stops answering/)).toBeVisible();
  await expect(page.getByText("Nothing changes until you approve it.")).toBeVisible();
  await expect(page.getByText("Waiting", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Reject" })).toBeVisible();
  await noSeriousViolations(page, "change");

  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByText("Made in your name, as from its own screen; the audit log has it.")).toBeVisible();
  await expect(page.getByText("Done", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  expect(m.posted.at(-1)).toMatchObject({ method: "POST", path: "/9/proposals/2/approve" });
});

test("a rejected change says nothing changed", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  const m = await agentApi(page);
  m.conversations.push({ id: 9, title: "Mark gpu1 on demand", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() });
  m.entries[9] = [{ seq: 1, at: at(0), role: "person", body: { text: "Mark gpu1 on demand" } }, change("waiting")];
  await login(page, "/conversations/9");
  await page.getByRole("button", { name: "Reject" }).click();
  await expect(page.getByText("You rejected it. Nothing changed.")).toBeVisible();
  await expect(page.getByText("Rejected", { exact: true })).toBeVisible();
  expect(m.posted.at(-1)).toMatchObject({ method: "POST", path: "/9/proposals/2/reject" });
});

test("a person who may not run commands is not offered Approve or Reject", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  const m = await agentApi(page, { canRun: false });
  m.conversations.push({ id: 8, title: "Clean the disk of web1", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() });
  m.entries[8] = [{ seq: 1, at: at(0), role: "person", body: { text: "Clean the disk of web1" } }, proposal("waiting")];
  await login(page, "/conversations/8");
  await expect(page.getByText("Only an operator or an administrator can approve this.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Reject" })).toHaveCount(0);
  await expect(page.getByText(/Epibot reads only and changes nothing/)).toBeVisible();
});

test("with no agent on, the place is gone and its address is not found", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  await agentApi(page, { on: false });
  await login(page, "/");
  await expect(page.getByRole("link", { name: "Hosts", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Epibot" })).toHaveCount(0);
  await page.goto(`${srv.url}/conversations`);
  await expect(page.getByRole("heading", { name: "There is nothing at this address" })).toBeVisible();
  await page.getByRole("link", { name: "Back to the overview" }).click();
  await expect(page.getByRole("heading", { name: "There is nothing at this address" })).toHaveCount(0);
  await page.goto(`${srv.url}/conversations/7`);
  await expect(page.getByRole("heading", { name: "There is nothing at this address" })).toBeVisible();
});

test("Ask Epibot on an incident's and a host's page opens a conversation about it, field focused", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "the desk's layout");
  const m = await agentApi(page);
  await login(page, `/incidents/${incident}`);
  await page.getByRole("link", { name: "Ask Epibot" }).click();
  await expect(page).toHaveURL(new RegExp(`/conversations\\?incident=${incident}$`));
  const field = page.getByRole("textbox", { name: /Your question for Epibot/ });
  await expect(field).toBeFocused();
  await field.fill("Check this alert");
  await field.press("Enter");
  await expect(page).toHaveURL(/\/conversations\/7$/);
  expect(m.posted[0]?.body).toEqual({ text: "Check this alert", incident, page: `/incidents/${incident}` }); // where the person came from
  await expect(page.getByRole("link", { name: `About incident #${incident}` })).toBeVisible();

  await page.goto(`${srv.url}/hosts/web1`);
  await page.getByRole("link", { name: "Ask Epibot" }).click();
  await expect(page).toHaveURL(/\/conversations\?host=web1$/);
  await expect(field).toBeFocused();
});

test("on a phone the list is a screen of its own, and nothing scrolls sideways", async ({ page }) => {
  test.skip(test.info().project.name === "phone", "sized by hand below");
  await page.setViewportSize({ width: 390, height: 844 });
  const m = await agentApi(page);
  m.conversations.push({ id: 8, title: "Clean the disk of web1", subject_host: "web1", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() });
  m.entries[8] = [{ seq: 1, at: at(0), role: "person", body: { text: "Clean the disk of web1" } }, ...answer.slice(0, 2), proposal("waiting")];
  await login(page, "/conversations");
  await expect(page.getByRole("link", { name: "Clean the disk of web1" })).toBeVisible();
  await expect(page.getByRole("textbox")).toBeHidden();
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  await noSeriousViolations(page, "phone list");

  await page.getByRole("link", { name: "Clean the disk of web1" }).click();
  await expect(page.getByRole("heading", { name: "Proposed repair on web1" })).toBeVisible();
  await expect(page.getByRole("textbox")).toBeVisible();
  await page.getByText("Consulted 2 things in 5 s").click();
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  await noSeriousViolations(page, "phone conversation");
  await page.getByRole("link", { name: "Conversations" }).first().click();
  await expect(page.getByRole("textbox")).toBeHidden();
});
