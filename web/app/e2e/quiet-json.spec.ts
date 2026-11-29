// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 080: a channel's quiet hours and an HTTP check's JSON expectation, edited as a person would.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
let send: Awaited<ReturnType<typeof session>>["send"];
test.beforeAll(async () => {
  srv = await start();
  ({ send } = await session(srv.url));
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

async function noSeriousViolations(page: Page, where: string) {
  await settle(page);
  const r = await new AxeBuilder({ page }).analyze();
  const serious = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${where}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
}

test("a channel is quiet at night: set, previewed in words, saved and read back", async ({ page }) => {
  const ch = (await send("POST", "/channels", { name: "night", kind: "webhook", url: "https://127.0.0.1:9/hook" })) as { id: number };
  await login(page, `/settings/channels/${ch.id}`);
  await expect(page.getByLabel("Until")).toHaveCount(0); // off until it is switched on

  await page.getByRole("checkbox", { name: /hold the quieter notices/i }).check();
  await expect(page.getByTestId("quiet-preview")).toContainText("Quiet from 23:00 to 07:00 every day: only critical incidents notify; the rest arrives at 07:00 in one message.");
  await noSeriousViolations(page, "quiet hours");

  // A window that ends when it starts is named before anything is sent, and cannot be saved.
  await page.getByLabel("Until").fill("23:00");
  await expect(page.getByRole("alert").filter({ hasText: /cannot end when they start/i })).toBeVisible();
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeDisabled();

  await page.getByLabel("From", { exact: true }).fill("22:30");
  await page.getByLabel("Until").fill("06:00");
  await page.getByRole("checkbox", { name: "Fri", exact: true }).check();
  await page.getByRole("checkbox", { name: "Sat", exact: true }).check();
  await page.getByLabel("Always notify from").selectOption("high");
  await expect(page.getByTestId("quiet-preview")).toContainText("Quiet from 22:30 to 06:00 on Fri, Sat: only critical and high incidents notify; the rest arrives at 06:00 in one message.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeDisabled(); // saved: nothing left to save

  // The button is disabled while the save is in flight too, so the read-back waits for the server's answer.
  type Saved = { quiet_hours: { from: string; to: string; days: number[]; always_from: string } | null };
  await expect.poll(async () => ((await send("GET", `/channels/${ch.id}`)) as Saved).quiet_hours).toEqual({ from: "22:30", to: "06:00", days: [5, 6], always_from: "high" });

  // After a reload the fields hold what was saved; the list says the channel is quiet.
  await page.reload();
  await expect(page.getByLabel("From", { exact: true })).toHaveValue("22:30");
  await expect(page.getByLabel("Always notify from")).toHaveValue("high");
  await expect(page.getByRole("checkbox", { name: "Sat", exact: true })).toBeChecked();
  await page.goto(`${srv.url}/settings/channels`);
  await expect(page.getByText("quiet 22:30–06:00")).toBeVisible();

  // At 390 px nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto(`${srv.url}/settings/channels/${ch.id}`);
  await expect(page.getByLabel("Until")).toBeVisible();
  expect(await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth")).toBeLessThanOrEqual(0);

  // Switching it off removes the block.
  await page.getByRole("checkbox", { name: /hold the quieter notices/i }).uncheck();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeDisabled();
  await expect.poll(async () => ((await send("GET", `/channels/${ch.id}`)) as { quiet_hours: unknown }).quiet_hours).toBeNull();
});

test("an HTTP check expects a value in a JSON answer: validated inline, saved, read back", async ({ page }) => {
  await login(page, "/hosts/web1");
  await page.getByRole("button", { name: "Add check" }).click();
  await page.getByRole("radio", { name: /HTTP\(S\)/ }).check();
  await page.getByRole("textbox", { name: "Name" }).fill("health-json");
  await page.getByRole("textbox", { name: "URL" }).fill("https://127.0.0.1:9/health");

  // The comparison appears with a path; a path that does not parse is named under its field.
  await expect(page.getByLabel("Comparison")).toHaveCount(0);
  const path = page.getByRole("textbox", { name: "Path", exact: true });
  await path.fill("data..state");
  await expect(page.getByRole("alert").filter({ hasText: /not a path/i })).toBeVisible();
  await expect(page.getByRole("button", { name: "Add check" }).last()).toBeDisabled();
  await path.fill("data.items[0].queue");
  await noSeriousViolations(page, "json expectation");

  // A number is needed for greater than; text is refused before it is sent.
  await page.getByLabel("Comparison").selectOption("greater_than");
  await page.getByRole("textbox", { name: "Value", exact: true }).fill("many");
  await expect(page.getByRole("alert").filter({ hasText: /enter a number/i })).toBeVisible();
  await expect(page.getByRole("button", { name: "Add check" }).last()).toBeDisabled();
  await page.getByRole("textbox", { name: "Value", exact: true }).fill("100");
  await page.getByRole("button", { name: "Add check" }).last().click();
  await expect(page.getByRole("link", { name: "health-json" })).toBeVisible();

  const checks = (await send("GET", "/checks?host=web1")) as { name: string; params: Record<string, string> }[];
  const made = checks.find((c) => c.name === "health-json");
  expect(made?.params).toMatchObject({ json_path: "data.items[0].queue", json_op: "greater_than", json_value: "100" });

  // Edited again: the three fields come back as saved, and "exists" drops the value.
  await page.getByRole("link", { name: "health-json" }).click();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "Path", exact: true })).toHaveValue("data.items[0].queue");
  await expect(page.getByLabel("Comparison")).toHaveValue("greater_than");
  await expect(page.getByRole("textbox", { name: "Value", exact: true })).toHaveValue("100");
  await page.getByLabel("Comparison").selectOption("exists");
  await expect(page.getByRole("textbox", { name: "Value", exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("form", { name: /edit health-json/i })).toBeHidden();
  const after = ((await send("GET", "/checks?host=web1")) as { name: string; params: Record<string, string> }[]).find((c) => c.name === "health-json");
  expect(after?.params).toMatchObject({ json_path: "data.items[0].queue", json_op: "exists" });
  expect(after?.params.json_value).toBeUndefined();

  // Emptying the path takes the whole expectation away: no dead end, and nothing stale is sent.
  await page.reload(); // the page holds the version just saved, as a person would find it
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByLabel("Comparison").selectOption("less_than");
  await page.getByRole("textbox", { name: "Value", exact: true }).fill("100");
  await page.getByRole("textbox", { name: "Path", exact: true }).fill("");
  await expect(page.getByRole("form", { name: /edit health-json/i }).getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeEnabled();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("form", { name: /edit health-json/i })).toBeHidden();
  await expect
    .poll(async () => ((await send("GET", "/checks?host=web1")) as { name: string; params: Record<string, string> }[]).find((c) => c.name === "health-json")?.params)
    .not.toHaveProperty("json_path");
});
