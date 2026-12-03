// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Things in the place people look for them (spec 107): the status pages beside charts and panels,
// containers as a view of Hosts, plugins as rows with Turn off and Remove. The e2e server has no
// Docker and no plugin module, so the API's answers for those are mocked with page.route (as
// containers.spec.ts does): what is under test is the screen.
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
});
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const noSideways = async (page: Page) => {
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
};

const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();
const box = { host: "web1", image: "nginx:1.27", restart_count: 0, expected: false, first_seen: ago(86400), last_seen: ago(30) };
const containers = [
  { ...box, name: "web", state: "running", started_at: ago(3600) },
  { ...box, name: "cache", state: "running", started_at: ago(7200) },
  { ...box, name: "old", state: "exited", exit_code: 0, exit_requested: true, finished_at: ago(5 * 3600) },
];

async function mockContainers(page: Page) {
  await page.route(
    (url) => url.pathname === "/api/v1/containers/counts",
    (route) => route.fulfill({ json: { attention: 0, running: 2, stopped: 1, all: 3, omitted: 0 } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/containers",
    (route) => {
      const q = new URL(route.request().url()).searchParams;
      const view = q.get("view");
      const text = (q.get("q") ?? "").toLowerCase();
      const list = containers
        .filter((c) => (view === "running" ? c.state === "running" : view === "stopped" ? c.state === "exited" : true))
        .filter((c) => c.name.includes(text));
      return route.fulfill({ json: list });
    },
  );
}

test("the old addresses land on the new places and keep their query string", async ({ page }) => {
  await mockContainers(page);
  await login(page, "/settings/status-pages");
  await expect(page).toHaveURL(/\/charts\/status-pages$/);
  await expect(page.getByRole("heading", { name: "Status pages", level: 1 })).toBeVisible();
  // The third choice of Charts is the one pressed.
  await expect(page.getByRole("radio", { name: "Status pages" })).toBeChecked();

  await page.goto(`${srv.url}/containers?view=stopped&q=ol`);
  await expect(page).toHaveURL(/\/hosts\?/);
  const at = new URL(page.url());
  expect([at.searchParams.get("view"), at.searchParams.get("show"), at.searchParams.get("q")]).toEqual(["containers", "stopped", "ol"]);
  await expect(page.getByRole("button", { name: /^Stopped/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Search")).toHaveValue("ol");
  await expect(page.locator("tr[data-container]")).toHaveCount(1);

  await page.goto(`${srv.url}/settings`);
  await expect(page.getByRole("heading", { name: "Plugins", level: 2 })).toBeVisible();
  await expect(page.getByRole("link", { name: /Status pages/ })).toHaveCount(0);
});

test("Containers is not a place of its own: it is the fourth choice of Hosts, with its own counters and search", async ({ page }) => {
  await mockContainers(page);
  await login(page, "/hosts");
  const rail = page.getByRole("navigation", { name: "Main" });
  await expect(rail.getByRole("link", { name: "Containers" })).toHaveCount(0);
  const shape = page.getByRole("group", { name: "Show as" });
  await expect(shape.getByRole("button")).toHaveText(["List", "Tree", "Containers"]);
  await shape.getByRole("button", { name: "Containers", exact: true }).click();
  await expect(page).toHaveURL(/view=containers/);
  // The counters are the containers' own now, and the list is every container of every host.
  await expect(page.getByRole("button", { name: /^Running/ })).toContainText("2");
  await page.getByRole("button", { name: /^All/ }).click();
  await expect(page.locator("tr[data-container]")).toHaveCount(3);
  await page.getByLabel("Search").fill("ca");
  await expect(page).toHaveURL(/q=ca/);
  await expect(page.locator("tr[data-container]")).toHaveCount(1);
  await noSideways(page);
  // And back to the hosts.
  await page.getByRole("group", { name: "Show as" }).getByRole("button", { name: "List", exact: true }).click();
  await expect(page).not.toHaveURL(/view=containers/);
  await expect(page.getByRole("group", { name: "Views of the hosts" })).toBeVisible();
});

test("the go-to field finds Status pages under Charts and Containers under Hosts", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "a keyboard shortcut");
  await login(page, "/");
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox").fill("status pages");
  const option = page.getByRole("dialog").getByRole("option").first();
  await expect(option).toContainText("Charts");
  await option.click();
  await expect(page).toHaveURL(/\/charts\/status-pages$/);
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox").fill("containers");
  const c = page.getByRole("dialog").getByRole("option").first();
  await expect(c).toContainText("Hosts");
  await c.click();
  await expect(page).toHaveURL(/view=containers/);
});

test("a plugin is listed as a row, turned off and removed from it", async ({ page }) => {
  let plugins = [
    {
      name: "inventory",
      version: "1.2.0",
      title: "Reads an inventory",
      official: true,
      disclaimer_required: false,
      acknowledged_unofficial: false,
      source: "upload",
      module_sha256: "0".repeat(64),
      settings: [],
      hosts: [],
      credentials: [],
      approved_hosts: [],
      limits: { memory_mib: 64, timeout_s: 30, interval_s: 300, http_cap_mib: 4 },
      active: true,
      version_etag: 3,
      status: { health: "ok", last_read_at: ago(120), last_error: "", objects: 7 },
    },
  ];
  const writes: string[] = [];
  await page.route(
    (url) => url.pathname === "/api/v1/plugins",
    (route) => route.fulfill({ json: { plugins, refused: [] } }),
  );
  await page.route("**/api/v1/plugins/inventory", async (route) => {
    const req = route.request();
    if (req.method() === "PATCH") {
      writes.push(`PATCH ${req.postData()} if-match ${req.headers()["if-match"]}`);
      plugins = plugins.map((p) => ({ ...p, active: JSON.parse(req.postData() ?? "{}").active, version_etag: p.version_etag + 1 }));
      return route.fulfill({ json: plugins[0] });
    }
    if (req.method() === "DELETE") {
      writes.push(`DELETE if-match ${req.headers()["if-match"]}`);
      plugins = [];
      return route.fulfill({ status: 204 });
    }
    return route.fallback();
  });
  await login(page, "/settings");
  // The index: the Plugins card, then one card per installed plugin, to its row.
  const group = page.locator("div", { has: page.getByRole("heading", { name: "Plugins", level: 2 }) }).last();
  await expect(group.getByRole("link").first()).toContainText("Plugins");
  const card = group.getByRole("link", { name: /inventory/ });
  await expect(card).toContainText("On");
  await expect(card).toContainText("Reads an inventory");
  await card.click();
  await expect(page).toHaveURL(/\/settings\/plugins#plugin-inventory$/);
  const row = page.locator('tr[data-plugin="inventory"]');
  await expect(row).toContainText("inventory");
  await expect(row).toContainText("On");
  await expect(row).toContainText("1.2.0");
  await expect(row).toContainText("from the Epiak project");
  await expect(row).toContainText("reads 7 objects");
  await noSideways(page);
  // Installing is in plain sight with plugins installed: the head's action.
  await expect(page.getByRole("button", { name: "Install a plugin" })).toBeVisible();

  // Turn off, from the toggle behind the row's action.
  await row.getByRole("button", { name: /More for inventory/ }).click();
  await page.getByRole("button", { name: "Turn off", exact: true }).click();
  await expect(row).toContainText("Off");
  expect(writes[0]).toBe('PATCH {"active":false} if-match 3');
  await expect(row.getByRole("button", { name: "Turn on", exact: true })).toBeVisible();

  // Remove says what goes with it, and removes it.
  await row.getByRole("button", { name: /More for inventory/ }).click();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Remove inventory?");
  await expect(dialog).toContainText("hosts it created are removed");
  await dialog.getByRole("button", { name: "Remove plugin" }).click();
  await expect(page.getByText(/No plugin installed/)).toBeVisible();
  expect(writes[1]).toBe("DELETE if-match 4");
  // ...and with none: in the head and in the empty state.
  await expect(page.getByRole("button", { name: "Install a plugin" })).toHaveCount(2);
  await page.getByRole("button", { name: "Install a plugin" }).first().click();
  const form = page.getByRole("form", { name: "Upload a plugin" });
  await expect(form.getByRole("button", { name: "Install", exact: true })).toBeVisible();
  await expect(form.getByRole("button", { name: "Cancel" })).toBeVisible();
});
