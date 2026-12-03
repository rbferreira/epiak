// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The configuration screens of spec 006, driven as a person would, with axe on each form.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
let send: Awaited<ReturnType<typeof session>>["send"];
let api: Awaited<ReturnType<typeof session>>["api"];
test.beforeAll(async () => {
  srv = await start();
  ({ send, api } = await session(srv.url));
  await send("POST", "/hosts", { name: "router", address: "127.0.0.1" });
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", labels: { site: "a" } });
  await send("POST", "/checks", { host: "web1", name: "old", type: "tcp", params: { port: 1 } });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next = "/") {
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

test("story 1: a host and its checks are changed from their pages", async ({ page }) => {
  await login(page, "/hosts/web1");

  // Edit the host: a label and a dependency.
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  const form = page.getByRole("form", { name: /edit web1/i });
  await expect(form).toBeVisible();
  await noSeriousViolations(page, "host form");
  // The value is a combobox: it offers the values in use for the key ("a"), and takes a new one.
  const value = form.getByRole("combobox", { name: "Label value" }).first();
  await value.fill("");
  await expect(form.getByRole("option", { name: "a", exact: true })).toBeVisible();
  await value.fill("b");
  // A new label too: a key and a value typed, as a person would.
  await form.getByRole("button", { name: "Add label" }).click();
  await form.getByRole("combobox", { name: "Label key" }).last().fill("projeto");
  await form.getByRole("combobox", { name: "Label value" }).last().fill("shop");
  await form.getByPlaceholder("Search a host, check or target").fill("router");
  await form.getByRole("button", { name: "Add", exact: true }).click();
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  await expect(page.getByText("site=b")).toBeVisible();
  await expect(page.getByText("projeto=shop")).toBeVisible();
  await expect(page.getByRole("link", { name: "router" })).toBeVisible();

  // Add an HTTP check; an invalid URL is refused under its field and the rest is kept.
  await page.getByRole("button", { name: "Add check" }).click();
  await page.getByRole("radio", { name: /HTTP\(S\)/ }).check();
  await page.getByRole("textbox", { name: "Name" }).fill("health");
  await page.getByRole("textbox", { name: "URL" }).fill("ftp://nowhere");
  await page.getByRole("button", { name: "Add header" }).click();
  await page.getByRole("textbox", { name: "Header name" }).fill("Host");
  await page.getByRole("textbox", { name: "Header value" }).fill("app.example.com");
  await page.getByRole("textbox", { name: "Expected text" }).fill("ok");
  await noSeriousViolations(page, "check form");
  await page.getByRole("button", { name: "Create check" }).click();
  await expect(page.getByRole("alert").filter({ hasText: "https://" })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Expected text" })).toHaveValue("ok");
  await page.getByRole("textbox", { name: "URL" }).fill("https://127.0.0.1:9/health");
  await page.getByRole("button", { name: "Create check" }).click();
  await expect(page.getByRole("link", { name: "health" })).toBeVisible();

  // Remove the old check: the confirmation says what goes and what stays.
  await page.getByRole("link", { name: "old" }).click();
  await page.getByRole("button", { name: "Remove check" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(/history and past incidents are kept/i);
  await dialog.getByRole("button", { name: "Remove check" }).click();
  await page.waitForURL((u) => u.pathname === "/hosts/web1");
  await expect(page.getByRole("link", { name: "old" })).toHaveCount(0);
});

test("story 1: a change saved meanwhile is shown, not overwritten (FR-003)", async ({ page }) => {
  await login(page, "/hosts/router");
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  const form = page.getByRole("form", { name: /edit router/i });
  // Someone else changes the address while the form is open.
  const now = (await send("GET", "/hosts/router")) as { version: number };
  await send("PATCH", "/hosts/router", { address: "127.0.0.2" }, { "If-Match": String(now.version) });
  await form.getByRole("textbox", { name: "Address" }).fill("127.0.0.3");
  await form.getByRole("button", { name: "Save" }).click();
  const conflict = form.getByRole("alert").filter({ hasText: /saved this while you were editing/i });
  await expect(conflict).toContainText("127.0.0.2");
  await expect(conflict).toContainText("127.0.0.3");
  await conflict.getByRole("button", { name: "Keep mine, then save" }).click();
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  await expect(page.getByText("127.0.0.3")).toBeVisible();
});

test("leaving a form with unsaved changes asks first", async ({ page }) => {
  await login(page, "/hosts/router");
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("textbox", { name: "Address" }).fill("127.0.0.9");
  await page.getByRole("link", { name: /^hosts$/i }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(/leave without saving/i);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(page).toHaveURL(/\/hosts\/router/);
  await page.getByRole("link", { name: /^hosts$/i }).first().click();
  await page.getByRole("dialog").getByRole("button", { name: "Leave" }).click();
  await page.waitForURL((u) => u.pathname === "/hosts");
});

test("story 2: a webhook channel, its messages and a package threshold", async ({ page }) => {
  await login(page, "/settings");
  await page.getByRole("link", { name: /notification channels/i }).click();
  await page.getByRole("link", { name: "Add channel" }).click();
  await page.getByRole("radio", { name: /^webhook/i }).check(); // Discord and Slack mention webhooks too
  await page.getByRole("textbox", { name: "Name" }).fill("night");
  await page.getByRole("textbox", { name: "URL" }).fill("https://127.0.0.1:9/hook");
  await page.getByRole("button", { name: /create channel|criar canal/i }).click();
  await expect(page.getByText(/not shown again/i)).toBeVisible(); // the signing secret, once
  await page.getByRole("link", { name: "Open the channel" }).click();
  await expect(page.getByText(/not shown again/i)).toHaveCount(0);
  await noSeriousViolations(page, "channel page");

  await expect(page.getByText(/receives the incident as JSON/i)).toBeVisible();

  // A Telegram channel's messages: the preview follows the typing, rendered by the server for an
  // example incident; a mistake is named before anything is saved.
  const tg = (await send("POST", "/channels", { name: "night-tg", kind: "telegram", chat_id: "-100123", secret: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ_e2e" })) as { id: number };
  await page.goto(`${srv.url}/settings/channels/${tg.id}`);
  const text = page.getByRole("textbox", { name: "Text" });
  await text.fill("SITE-A {target} is down");
  await expect(page.locator("pre")).toContainText("SITE-A");
  await text.fill("{nope}");
  await expect(page.getByRole("alert").filter({ hasText: "nope" })).toBeVisible();
  await text.fill("SITE-A {target}: {reason}");
  const bar = page.getByRole("group", { name: "Save or discard" });
  await expect(bar).toContainText("1 change not saved: Messages.");
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(bar.getByText("Saved", { exact: true })).toBeVisible();
  const saved = (await send("GET", `/channels/${tg.id}`)) as { templates: Record<string, string> };
  expect(saved.templates.opened).toBe("SITE-A {target}: {reason}");

  // A package threshold changed for every host.
  await page.goto(srv.url + "/settings/thresholds");
  const row = page.getByRole("listitem").filter({ hasText: "Filesystem used" });
  await row.getByRole("button", { name: "Change" }).click();
  await row.getByRole("spinbutton", { name: "Value" }).fill("95");
  await row.getByRole("button", { name: "Save" }).click();
  await expect(row).toContainText("> 95%");
  await expect(row).toContainText(/changed from the package/i);
  await noSeriousViolations(page, "thresholds");
});

test("story 3: a weekly window shows its runs before saving; maintenance for many hosts at once", async ({ page }) => {
  await send("POST", "/hosts", { name: "db1", address: "127.0.0.1" });
  await send("POST", "/hosts", { name: "db2", address: "127.0.0.1" });
  await login(page, "/settings/maintenance");
  await page.getByRole("button", { name: "Add window" }).click();
  const form = page.getByRole("form", { name: "Add window" });
  await form.getByRole("combobox", { name: "Host or check" }).fill("router");
  await form.getByRole("combobox", { name: "When" }).selectOption("weekly");
  await form.getByRole("checkbox", { name: "Sun" }).check();
  await expect(form.locator("ul li")).toHaveCount(5); // the next five Sundays, before anything is saved
  expect((await send("GET", "/maintenance")) as unknown[]).toHaveLength(0);
  await noSeriousViolations(page, "maintenance form");
  await form.getByRole("button", { name: "Create window" }).click();
  await expect(form).toBeHidden();
  await expect(page.getByRole("table", { name: "The next 30 days" })).toContainText("router");

  // Three hosts into maintenance from the list, at once.
  await page.goto(srv.url + "/hosts?view=all"); // every host, whatever needs attention
  for (const n of ["db1", "db2", "web1"]) await page.getByRole("checkbox", { name: `Select ${n}` }).check();
  const bar = page.getByRole("region", { name: "3 selected" });
  await bar.getByRole("combobox", { name: "Change" }).selectOption("maintenance");
  await bar.getByRole("button", { name: "Apply to 3" }).click();
  await expect(bar.getByRole("status")).toContainText("3 of 3 changed.");
  const windows = (await send("GET", "/maintenance")) as { object: string; active_now: boolean }[];
  // The Sunday window for the router above is also active when this runs on a Sunday; leave it out.
  const active = windows.filter((w) => w.active_now && !w.object.endsWith(":router")).map((w) => w.object);
  expect(active.sort()).toEqual(["host:db1", "host:db2", "host:web1"]);
});

test("story 4: an operator, a token shown once, a retention that deletes, a certificate refused", async ({ page }) => {
  await login(page, "/settings/users");
  await page.getByRole("button", { name: "Add user" }).click();
  const add = page.getByRole("form", { name: "Add user" });
  await add.getByRole("textbox", { name: "Username" }).fill("ops");
  await add.getByLabel("Password").fill("short");
  await add.getByRole("button", { name: "Create user" }).click();
  await expect(add.getByRole("alert")).toBeVisible(); // the API's rule, under the password
  await add.getByLabel("Password").fill("a-long-enough-password");
  await add.getByRole("button", { name: "Create user" }).click();
  await expect(page.getByRole("row").filter({ hasText: "ops" })).toContainText("can sign in");
  await noSeriousViolations(page, "users");

  await page.goto(srv.url + "/settings/tokens");
  await page.getByRole("textbox", { name: "Name" }).fill("grafana");
  await page.getByRole("button", { name: "Create token" }).click();
  await expect(page.getByText("Token created. This is its value:")).toBeVisible();
  await page.reload();
  await expect(page.getByText("Token created. This is its value:")).toHaveCount(0);
  await expect(page.getByRole("listitem").filter({ hasText: "grafana" })).toContainText("Read only");

  await page.goto(srv.url + "/settings/server");
  await page.getByRole("spinbutton", { name: "Incidents and audit log kept" }).fill("30");
  await page.getByRole("form", { name: "Server" }).getByRole("button", { name: "Save" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(/incidents and audit entries from before/i);
  await dialog.getByRole("button", { name: "Delete and save" }).click();
  await expect(page.getByRole("group", { name: "Save or discard" }).getByText("Saved", { exact: true })).toBeVisible();
  expect(((await send("GET", "/settings")) as { history_retention_days: number }).history_retention_days).toBe(30);
  await noSeriousViolations(page, "server");

  await page.goto(srv.url + "/settings/tls");
  await page.getByLabel("Certificate", { exact: true }).setInputFiles({ name: "c.pem", mimeType: "text/plain", buffer: Buffer.from("not a certificate") });
  await page.getByLabel("Private key", { exact: true }).setInputFiles({ name: "k.pem", mimeType: "text/plain", buffer: Buffer.from("not a key") });
  await page.getByRole("button", { name: "Check", exact: true }).click();
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(page.getByRole("button", { name: "Install" })).toHaveCount(0);
  await noSeriousViolations(page, "tls");
});

test("story 5: a backup taken and listed; the configuration exported, changed and imported after its preview", async ({ page }) => {
  await login(page, "/settings/backups");
  const now = page.getByRole("form", { name: "Back up now" });
  await now.getByLabel("Password for this backup").fill("a-backup-password-1");
  await now.getByRole("button", { name: "Back up" }).click();
  await expect(page.getByRole("link", { name: "Download" }).first()).toBeVisible({ timeout: 30_000 });
  await noSeriousViolations(page, "backups");

  // The exported file, with router's address changed, as someone would edit it in git.
  const exported = await (await api.get("/api/v1/config/export")).text();
  expect(exported).toContain("router");
  const changed = exported.replace(/(router:\s*\n\s*address:\s*)\S+/, "$1127.0.0.42");
  expect(changed).not.toBe(exported);
  await page.goto(srv.url + "/settings/config");
  await page.getByLabel("Configuration file", { exact: true }).setInputFiles({ name: "epiak.yaml", mimeType: "application/yaml", buffer: Buffer.from(changed) });
  await expect(page.getByText("1 changed")).toBeVisible();
  await expect(page.getByText("router")).toBeVisible();
  expect(((await send("GET", "/hosts/router")) as { address: string }).address).not.toBe("127.0.0.42"); // nothing yet
  await noSeriousViolations(page, "configuration file");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.getByText("Configuration imported.")).toBeVisible();
  expect(((await send("GET", "/hosts/router")) as { address: string }).address).toBe("127.0.0.42");
});

test("story 6: the audit log filtered; a collection target added and removed; every section opens", async ({ page }) => {
  await login(page, "/settings/targets");
  await page.getByRole("button", { name: "Add target" }).click();
  const form = page.getByRole("form", { name: "Add target" });
  await form.getByRole("textbox", { name: "Name" }).fill("node-web1");
  await form.getByRole("textbox", { name: "Metrics URL" }).fill("http://127.0.0.1:9/metrics");
  await form.getByRole("combobox", { name: "Host" }).fill("web1");
  await form.getByRole("button", { name: "Create target" }).click();
  await expect(page.getByRole("listitem").filter({ hasText: "node-web1" })).toContainText("of web1");
  await page.getByRole("listitem").filter({ hasText: "node-web1" }).getByRole("button", { name: "Edit" }).click();
  await page.getByRole("button", { name: "Remove target" }).first().click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove target" }).click();
  await expect(page.getByRole("listitem").filter({ hasText: "node-web1" })).toHaveCount(0);

  // The built-in target is listed, not editable; one made through the API with no filter opens.
  await expect(page.getByRole("listitem").filter({ hasText: "internal:selfmon" })).toContainText("built in");
  await expect(page.getByRole("listitem").filter({ hasText: "internal:selfmon" }).getByRole("button", { name: "Edit" })).toHaveCount(0);
  await send("POST", "/targets", { name: "bare", url: "http://127.0.0.1:9/metrics" });
  await page.reload();
  await page.getByRole("listitem").filter({ hasText: "bare" }).getByRole("button", { name: "Edit" }).click();
  await expect(page.getByRole("form", { name: "Edit bare" })).toBeVisible();

  await page.goto(srv.url + "/settings/audit");
  const log = page.getByRole("region", { name: "Audit log" });
  await page.getByRole("searchbox", { name: "Search" }).fill("target.create");
  await expect(log.getByRole("row").filter({ hasText: "target.create" })).toHaveCount(2); // node-web1 and bare
  await expect(log.getByRole("row").filter({ hasText: "host.update" })).toHaveCount(0);
  // The words of an action find it too: "Target created".
  await page.getByRole("searchbox", { name: "Search" }).fill("target created");
  await expect(log.getByRole("row").filter({ hasText: "target.create" })).toHaveCount(2);
  await noSeriousViolations(page, "audit");

  for (const path of ["/settings", "/settings/agents", "/settings/clusters", "/settings/targets", "/settings/channels", "/settings/thresholds", "/settings/maintenance", "/settings/users", "/settings/tokens", "/settings/server", "/settings/tls", "/settings/backups", "/settings/config", "/charts"]) {
    await page.goto(srv.url + path);
    await page.waitForTimeout(300);
    await noSeriousViolations(page, path);
  }
});

// Spec 079: the audit log opens on the changes people made, the sign-ins a click away; maintenance
// opens on what runs now and keeps what ended apart.
test("the audit and maintenance lists: views as counters, one action per row", async ({ page }) => {
  await send("POST", "/hosts", { name: "views-a", address: "127.0.0.1" });
  await send("POST", "/maintenance", { object: "host:views-a", kind: "switch", active: true });
  await login(page, "/settings/audit");
  const counters = page.getByRole("group", { name: "What the log shows" });
  await expect(counters.getByRole("button", { name: /^Changes by people/ })).toHaveAttribute("aria-pressed", "true");
  const log = page.getByRole("region", { name: "Audit log" });
  await expect(log.getByRole("row").filter({ hasText: "views-a" }).first()).toBeVisible();
  await expect(log.getByRole("row").filter({ hasText: "Signed in" })).toHaveCount(0);
  await counters.getByRole("button", { name: /^Sign-ins/ }).click();
  await expect(page).toHaveURL(/view=sign_ins/);
  await expect(log.getByRole("row").filter({ hasText: "Signed in" }).first()).toBeVisible();
  await expect(log).toContainText("Today");
  await noSeriousViolations(page, "audit views");

  await page.goto(srv.url + "/settings/maintenance");
  const views = page.getByRole("group", { name: "Which windows" });
  await expect(views.getByRole("button", { name: /^Now and planned/ })).toHaveAttribute("aria-pressed", "true");
  const list = page.getByRole("region", { name: "Maintenance windows" });
  const row = list.getByRole("row").filter({ hasText: "views-a" });
  await row.getByRole("button", { name: "End now" }).click();
  await expect(row).toHaveCount(0);
  await views.getByRole("button", { name: /^Ended/ }).click();
  await expect(row).toBeVisible();
  await expect(row.getByRole("button", { name: "End now" })).toHaveCount(0);
  await row.getByRole("button", { name: "More for views-a" }).click();
  await row.getByRole("button", { name: "Remove window" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove window" }).click();
  await expect(row).toHaveCount(0);
  await noSeriousViolations(page, "maintenance views");
});

// Issue #274 (spec 006, FR-010): saving waits for the save, not for what the screen refreshes after it.
async function newWindow(page: Page, host: string) {
  await send("POST", "/hosts", { name: host, address: "127.0.0.1" });
  await login(page, "/settings/maintenance");
  await page.getByRole("button", { name: "Add window" }).click();
  const form = page.getByRole("form", { name: "Add window" });
  await form.getByRole("combobox", { name: "Host or check" }).fill(host);
  await expect(form.locator("ul li")).toHaveCount(5);
  return form;
}

for (const held of ["preview", "list"] as const) {
  test(`a saved window closes its form while the ${held} is still loading`, async ({ page }) => {
    const host = `held-${held}`;
    const form = await newWindow(page, host);
    // From the save on, that request is never answered.
    let saved = false;
    await page.route(/\/api\/v1\/maintenance(\/preview)?$/, async (route) => {
      const preview = route.request().url().endsWith("/preview");
      const method = route.request().method();
      if (saved && (held === "preview" ? preview : !preview && method === "GET")) return;
      if (!preview && method === "POST") saved = true;
      await route.continue();
    });
    await form.getByRole("button", { name: "Create window" }).click();
    await expect(form).toBeHidden();
    await expect(page.getByRole("region", { name: "Maintenance windows" }).getByRole("row").filter({ hasText: host })).toBeVisible();
  });
}

test("a slow save is sent once, and can be sent again when it fails", async ({ page }) => {
  const form = await newWindow(page, "slow-save");
  let posts = 0;
  await page.route(/\/api\/v1\/maintenance$/, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    posts++;
    await new Promise((done) => setTimeout(done, 1500));
    return posts === 1 ? route.abort() : route.continue();
  });
  const save = form.getByRole("button", { name: "Create window" });
  await save.dblclick();
  await expect(save).toBeDisabled({ timeout: 1000 });
  await expect(form.getByRole("alert")).toBeVisible();
  expect(posts).toBe(1);

  await save.click();
  await expect(form).toBeHidden();
  expect(posts).toBe(2);
});

for (const [what, open, field, value, submit] of [
  ["host edit", "Edit", "Address", "127.0.0.2", "Save"],
  ["new check", "Add check", "Name", "second", "Create check"],
] as const) {
  test(`a saved ${what} closes its form while the host's charts are still loading`, async ({ page }) => {
    const host = what.replace(" ", "-");
    await send("POST", "/hosts", { name: host, address: "127.0.0.1" });
    await login(page, `/hosts/${host}`);
    // The host's ping brings the charts whose queries are held below.
    await expect(page.getByRole("heading", { name: /^presence$/i })).toBeVisible();
    await page.getByRole("button", { name: open, exact: true }).click();
    const form = page.getByRole("form", { name: what === "host edit" ? /edit host-edit/i : "Add check" });
    await form.getByRole("textbox", { name: field }).fill(value);
    await page.route("**/prometheus/api/v1/**", () => {}); // never answered
    await form.getByRole("button", { name: submit }).click();
    await expect(form).toBeHidden();
    await expect(page.getByText(value, { exact: true }).first()).toBeVisible();
  });
}

// Spec 105, round 7: Automatic backups and Off-site copy share one sticky SaveBar with Discard and
// changed-field names.
async function seedOffsite() {
  const cur = (await send("GET", "/settings/backup-offsite")) as { version: number };
  await send(
    "PUT",
    "/settings/backup-offsite",
    {
      kind: "s3",
      s3: { endpoint: "https://minio.example.com:9000", region: "us-east-1", bucket: "epiak-backups", prefix: "lab", access_key_id: "key1", path_style: true },
      secret: "offsite-e2e-secret",
    },
    cur.version > 0 ? { "If-Match": String(cur.version) } : undefined,
  );
}

test("backups: changing both sections lists both in the bar and saves both in one Save", async ({ page }) => {
  await seedOffsite();
  await login(page, "/settings/backups");
  const keep = page.getByRole("spinbutton", { name: "Backups kept" });
  const prefix = page.getByRole("textbox", { name: "Key prefix" });
  await expect(prefix).toHaveValue("lab");

  await keep.fill("14");
  await prefix.fill("prod");
  const bar = page.getByRole("group", { name: "Save or discard" });
  await expect(bar).toContainText("2 changes not saved: Backups kept, Key prefix.");

  await bar.getByRole("button", { name: "Save" }).click();
  await expect(bar.getByText("Saved", { exact: true })).toBeVisible();
  await expect(bar.getByRole("button", { name: "Save" })).toBeDisabled();
  await expect(bar.getByRole("button", { name: "Discard" })).toBeDisabled();

  expect(((await send("GET", "/settings")) as { backup_keep: number }).backup_keep).toBe(14);
  expect(((await send("GET", "/settings/backup-offsite")) as { s3?: { prefix: string } }).s3?.prefix).toBe("prod");
});

test("backups: Discard puts fields in both sections back", async ({ page }) => {
  await seedOffsite();
  await login(page, "/settings/backups");
  const keep = page.getByRole("spinbutton", { name: "Backups kept" });
  const prefix = page.getByRole("textbox", { name: "Key prefix" });
  const initialKeep = await keep.inputValue();
  await expect(prefix).toHaveValue("lab");

  await keep.fill("21");
  await prefix.fill("discard-me");
  const bar = page.getByRole("group", { name: "Save or discard" });
  await expect(bar).toContainText("2 changes not saved: Backups kept, Key prefix.");

  await bar.getByRole("button", { name: "Discard" }).click();
  await expect(keep).toHaveValue(initialKeep);
  await expect(prefix).toHaveValue("lab");
  await expect(bar.getByRole("button", { name: "Save" })).toBeDisabled();
  await expect(bar.getByRole("button", { name: "Discard" })).toBeDisabled();
});
