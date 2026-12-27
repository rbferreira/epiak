// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The containers screens of spec 081, part 3: a host's section, the Containers screen and the
// overview's timeline. The e2e server has no Docker, so the API's answers are mocked with
// page.route (as health.spec.ts does): what is under test is the screen, not the agent.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();
const base = { host: "web1", image: "nginx:1.27", state: "running", restart_count: 0, expected: false, first_seen: ago(30 * 86400), last_seen: ago(30) };

const containers = [
  { ...base, name: "web", started_at: ago(3 * 86400), compose_project: "shop" },
  { ...base, name: "cache", image: "ghcr.io/org/redis:7", started_at: ago(5 * 3600) },
  { ...base, name: "api", image: "org/api:2", health: "unhealthy", started_at: ago(86400), coolify: "shop-app" },
  { ...base, name: "worker", image: "org/worker:9", state: "exited", exit_code: 137, exit_requested: false, finished_at: ago(2 * 3600), incident: 11 },
  { ...base, name: "old", state: "exited", exit_code: 0, exit_requested: true, finished_at: ago(5 * 3600) },
  { ...base, name: "ghost", state: "gone", expected: true, gone_at: ago(86400) },
];
const engine = { state: "ok", kind: "docker", version: "27.1", cgroup_v2: true, omitted: 3 };

const sample = (container: string, value: string) => ({ metric: { host: "web1", container }, value: [Date.now() / 1000, value] });

// mocks answers what the screens ask of the server about containers and their usage.
async function mocks(page: Page, role: "admin" | "viewer" = "admin") {
  await page.route("**/api/v1/me", async (route) => {
    const res = await route.fetch();
    if (!res.ok()) return route.fulfill({ response: res });
    return route.fulfill({ response: res, json: { ...(await res.json()), role } });
  });
  await page.route("**/api/v1/hosts/web1/containers", (route) => route.fulfill({ json: { engine, containers } }));
  await page.route(
    (url) => url.pathname === "/api/v1/containers/counts",
    (route) => route.fulfill({ json: { attention: 4, running: 3, stopped: 1, all: 6, omitted: 3 } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/containers",
    (route) => {
      const q = new URL(route.request().url()).searchParams;
      const view = q.get("view");
      const text = (q.get("q") ?? "").toLowerCase();
      const attention = ["api", "worker", "ghost"];
      const list = containers
        .filter((c) => (view === "attention" ? attention.includes(c.name) : view === "running" ? c.state === "running" : view === "stopped" ? c.state === "exited" : true))
        .filter((c) => c.name.includes(text) || ("coolify" in c && c.coolify.includes(text)));
      return route.fulfill({ json: list });
    },
  );
  await page.route("**/prometheus/api/v1/query*", (route) => {
    const q = new URL(route.request().url()).searchParams.get("query") ?? "";
    const result = q.includes("cpu_seconds")
      ? [sample("web", "0.12")]
      : q.includes("memory_limit")
        ? [sample("web", String(512 * 1024 * 1024))]
        : q.includes("working_set")
          ? [sample("web", String(300 * 1024 * 1024))]
          : q.includes("exits_total")
            ? [sample("api", "3")]
            : [];
    return route.fulfill({ json: { status: "success", data: { resultType: "vector", result } } });
  });
}

const noSideways = async (page: Page) => {
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
};

test("a host's containers: what needs someone first, the state in words, and the engine's header", async ({ page }) => {
  await mocks(page);
  await login(page, "/hosts/web1");
  const section = page.getByRole("region", { name: "Containers", exact: true });
  await expect(section).toBeVisible();
  await expect(section.getByRole("status")).toContainText("Docker 27.1");
  await expect(section.getByRole("status")).toContainText("3 running");
  await expect(section.getByRole("status")).toContainText("2 stopped");
  await expect(section.getByRole("status")).toContainText("3 more not shown");
  const rows = section.locator("tbody tr");
  await expect(rows).toHaveCount(6);
  // Problems first, by display name; then what runs, by display name; then what is stopped.
  const names = await rows.locator("a").evaluateAll((as) => as.filter((a) => a.getAttribute("href")?.includes("/containers/")).map((a) => a.textContent));
  expect(names.slice(0, 6)).toEqual(["ghost", "shop-app", "worker", "cache", "web", "old"]);
  await expect(rows.nth(0)).toContainText("Vanished");
  await expect(rows.nth(1)).toContainText("Unhealthy");
  await expect(rows.nth(1)).toContainText("api");
  await expect(rows.nth(1)).toContainText("3 restarts in 24 h");
  await expect(rows.nth(1).getByRole("link", { name: /Coolify: shop-app/ })).toHaveAttribute("href", "/hosts/shop-app");
  await expect(rows.nth(2)).toContainText("Exited");
  await expect(rows.nth(2)).toContainText("exit code 137");
  await expect(rows.nth(2)).toContainText(/2 hr/i);
  await expect(rows.nth(2).getByRole("link", { name: "Incident" })).toHaveAttribute("href", "/incidents/11");
  await expect(rows.nth(4)).toContainText("running");
  await expect(rows.nth(4)).toContainText(/3 days/i);
  await expect(rows.nth(4)).toContainText("Compose shop");
  await expect(rows.nth(5)).toContainText("stopped");
  await expect(rows.nth(5)).toContainText(/5 hr/i);
  // Colour only on what needs someone: the rows that do carry the left rule, the others not.
  await expect(section.locator("tr[data-rule]")).toHaveCount(3);
  // Usage comes from the one batched query: the running container with figures shows them.
  await expect(rows.nth(4)).toContainText("12");
  await expect(rows.nth(4)).toContainText("MiB");
  await noSideways(page);
  await settle(page);
  const serious = (await new AxeBuilder({ page }).include('section[aria-labelledby="containers"]').analyze()).violations.filter(
    (v) => v.impact === "serious" || v.impact === "critical",
  );
  expect(serious.map((v) => v.id)).toEqual([]);
});

test("an operator expects a container, and forgets one that is gone, after a confirmation", async ({ page }) => {
  await mocks(page);
  const sent: { method: string; url: string; body: string | null }[] = [];
  await page.route("**/api/v1/hosts/web1/containers/*", (route) => {
    const r = route.request();
    sent.push({ method: r.method(), url: new URL(r.url()).pathname, body: r.postData() });
    return r.method() === "DELETE" ? route.fulfill({ status: 204 }) : route.fulfill({ json: { ...containers[0], expected: true } });
  });
  await login(page, "/hosts/web1");
  const section = page.getByRole("region", { name: "Containers", exact: true });
  const web = section.locator("tr", { hasText: "cache" });
  await web.getByRole("button", { name: "Expect it" }).click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]).toMatchObject({ method: "PATCH", url: "/api/v1/hosts/web1/containers/cache" });
  expect(JSON.parse(sent[0]?.body ?? "{}")).toEqual({ expected: true });
  // A gone container is forgotten from the menu, behind a confirmation.
  const ghost = section.locator("tr", { hasText: "ghost" });
  await expect(ghost.getByRole("button", { name: "Stop expecting" })).toBeVisible();
  await ghost.getByRole("button", { name: /More for ghost|Mais para ghost/ }).click();
  await ghost.getByRole("button", { name: "Forget" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Forget ghost?");
  expect(sent).toHaveLength(1);
  await dialog.getByRole("button", { name: "Forget" }).click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent[1]).toMatchObject({ method: "DELETE", url: "/api/v1/hosts/web1/containers/ghost" });
  // A running container has no "Forget".
  await section.locator("tr", { hasText: "cache" }).getByRole("button", { name: /More for cache|Mais para cache/ }).click();
  await expect(section.getByRole("button", { name: "Forget" })).toHaveCount(0);
  await expect(section.getByRole("link", { name: "Charts" }).first()).toBeVisible();
});

test("a viewer sees the containers and no action on them", async ({ page }) => {
  await mocks(page, "viewer");
  await login(page, "/hosts/web1");
  const section = page.getByRole("region", { name: "Containers", exact: true });
  await expect(section.locator("tbody tr")).toHaveCount(6);
  await expect(section.getByRole("button", { name: /Expect it|Stop expecting/ })).toHaveCount(0);
  await section.locator("tr", { hasText: "ghost" }).getByRole("button", { name: /More for ghost|Mais para ghost/ }).click();
  await expect(section.getByRole("button", { name: "Forget" })).toHaveCount(0);
});

test("a host with no engine has no Containers section", async ({ page }) => {
  // The section is absent while loading too: wait for the answer and the page around it first.
  const answered = page.waitForResponse("**/api/v1/hosts/web1/containers");
  await login(page, "/hosts/web1");
  await answered;
  await expect(page.getByRole("heading", { name: /^(metrics|métricas)$/i, level: 2 })).toBeVisible();
  await expect(page.getByRole("region", { name: "Containers", exact: true })).toHaveCount(0);
});

test("the containers view of Hosts opens on what needs someone, groups by host and keeps its state in the address", async ({ page }) => {
  await mocks(page);
  await login(page, "/hosts?view=containers");
  await expect(page.getByRole("heading", { name: "Hosts", level: 1 })).toBeVisible();
  await expect(page.getByRole("button", { name: "Containers", exact: true })).toHaveAttribute("aria-pressed", "true");
  const attention = page.getByRole("button", { name: /Need attention/ });
  await expect(attention).toHaveAttribute("aria-pressed", "true");
  await expect(attention).toContainText("4");
  await expect(page.getByRole("button", { name: /^Running/ })).toContainText("3");
  await expect(page.getByText("3 more containers are not shown")).toBeVisible();
  // Rows are grouped under their host, whose heading links to it.
  await expect(page.getByRole("rowgroup").first()).toBeVisible();
  await expect(page.getByRole("link", { name: "web1", exact: true }).first()).toHaveAttribute("href", "/hosts/web1");
  await expect(page.locator("tr[data-container]")).toHaveCount(3);
  // Another view, and a search, live in the address.
  await page.getByRole("button", { name: /^All/ }).click();
  await expect(page).toHaveURL(/view=containers/);
  await expect(page).toHaveURL(/show=all/);
  await expect(page.locator("tr[data-container]")).toHaveCount(6);
  await page.getByLabel("Search").fill("wor");
  await expect(page).toHaveURL(/q=wor/);
  await expect(page.locator("tr[data-container]")).toHaveCount(1);
  await page.reload();
  await expect(page.getByLabel("Search")).toHaveValue("wor");
  await expect(page.getByRole("button", { name: /^All/ })).toHaveAttribute("aria-pressed", "true");
  await noSideways(page);
  await settle(page);
  const serious = (await new AxeBuilder({ page }).analyze()).violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => v.id)).toEqual([]);
});

test("the containers view says so when there is nothing to list, and still switches back", async ({ page }) => {
  await login(page, "/hosts?view=containers");
  await expect(page.getByText(/No container yet/)).toBeVisible();
  await expect(page.getByRole("button", { name: "List", exact: true })).toBeVisible();
  await noSideways(page);
});

test("what containers did is in the overview's timeline, a line to a host, kind and hour", async ({ page }) => {
  // The timeline groups a host's like events by UTC hour, so the two exits must sit in one hour
  // whatever the wall clock says: 10 and 20 minutes into the latest hour that is at least 30
  // minutes old, never in the future.
  const HOUR = 3_600_000;
  const slot = Math.floor((Date.now() - 30 * 60_000) / HOUR) * HOUR;
  const at = (min: number) => new Date(slot + min * 60_000).toISOString();
  await page.route(
    (url) => url.pathname === "/api/v1/containers/events",
    (route) =>
      route.fulfill({
        json: {
          events: [
            { host: "web1", at: at(20), kind: "container_exited", container: "worker", detail: { exit_code: "137" } },
            { host: "web1", at: at(10), kind: "container_exited", container: "api", detail: { exit_code: "1" } },
            { host: "web1", at: at(5), kind: "container_image_changed", container: "web", detail: { image: "nginx:1.28" } },
          ],
        },
      }),
  );
  await login(page, "/");
  const timeline = page.getByRole("region", { name: /Last 24 hours/ });
  await expect(timeline).toContainText("stopped 2 times without anyone asking");
  await expect(timeline.getByRole("link", { name: "web", exact: true })).toHaveAttribute("href", "/hosts/web1/containers/web");
  await expect(timeline).toContainText("was updated to a new image");
});
