// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Every screen opens, in both themes, with no serious accessibility violation (spec 004, T030,
// SC-006), and a host page switches across every period (T020).
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1", labels: { site: "a" } });
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

const screens = ["/", "/incidents", "/hosts", "/hosts/web1", "/charts", "/availability", "/explore", "/charts/panels", "/settings/me", "/hosts/new", "/channels/new", "/network-map", "/hosts?view=containers", "/charts/status-pages", "/settings/plugins"];

async function login(page: Page, next = "/") {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

test("screens are accessible in both themes", async ({ page }) => {
  await login(page);
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    for (const path of screens) {
      await page.goto(srv.url + path);
      await page.waitForTimeout(500);
      await settle(page);
      const r = await new AxeBuilder({ page }).analyze();
      const serious = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
      expect(serious.map((v) => `${path} ${scheme}: ${v.id} ${v.nodes[0]?.target}`)).toEqual([]);
    }
  }
});

test("the hosts list: views, a host in maintenance after the others, and Group (spec 078)", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "aaa-maint", address: "127.0.0.1" });
  await send("POST", "/maintenance", { object: "host:aaa-maint", kind: "switch", active: true });
  await login(page, "/hosts?view=all");
  const views = page.getByRole("group", { name: "Views of the hosts" });
  await expect(views.getByRole("button")).toHaveCount(5);
  await expect(views.getByRole("button", { name: /^All/ })).toHaveAttribute("aria-pressed", "true");
  const list = page.getByRole("region", { name: "Hosts and checks" });
  await expect(list.getByRole("link", { name: "aaa-maint", exact: true })).toBeVisible();
  // In maintenance, it comes after the hosts that are not, though its name sorts first.
  const names = await list.locator("tbody tr td:nth-child(2) a").first().textContent();
  expect(names).not.toBe("aaa-maint");
  await views.getByRole("button", { name: /^Maintenance/ }).click();
  await expect(page).toHaveURL(/view=maintenance/);
  await expect(list.getByRole("link", { name: "web1", exact: true })).toHaveCount(0);
  await expect(list.getByRole("link", { name: "aaa-maint", exact: true })).toBeVisible();
  // Group on and off: the heading row of the hosts added by hand comes and goes.
  const group = page.getByRole("button", { name: "Group", exact: true });
  const heading = list.getByText(/added by hand/i);
  if ((await group.getAttribute("aria-pressed")) !== "true") await group.click();
  await expect(heading).toBeVisible();
  await group.click();
  await expect(group).toHaveAttribute("aria-pressed", "false");
  await expect(heading).toHaveCount(0);
  await group.click();
  // The row's menu goes to the host.
  await list.getByRole("button", { name: "Actions for aaa-maint" }).click();
  await list.getByRole("link", { name: "Open", exact: true }).click();
  await expect(page).toHaveURL(/\/hosts\/aaa-maint$/);
});

test("a host page across every period", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await login(page, "/hosts/web1");
  for (const p of ["1 h", "24 h", "30 d", "5 y"]) {
    await page.getByRole("radio", { name: p, exact: true }).click();
    await expect(page.getByRole("radio", { name: p, exact: true })).toHaveAttribute("aria-checked", "true");
  }
  // A host with ping only has no metrics, and the page says how to get them.
  await expect(page.getByText(/install the agent|instale o agente/i).first()).toBeVisible();
});

test("a host's charts come from its package", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  const { send } = await session(srv.url);
  const host = (await send("POST", "/hosts", { name: "web2", address: "127.0.0.1" })) as { version: number };
  await send("PATCH", "/hosts/web2", { package: "linux" }, { "If-Match": String(host.version) });
  // The page asks for the package's series of this host.
  const cpu = page.waitForRequest((r) => decodeURIComponent(r.url()).includes('node_cpu_seconds_total{host="web2",mode="idle"}'));
  await login(page, "/hosts/web2");
  await cpu;
  await expect(page.getByText(/Linux · (chosen by an administrator|escolhido por um administrador)/i)).toBeVisible();
});

// Spec 017, FR-007 (issue #268): a check's row keeps its columns, whoever reads it.
for (const role of ["admin", "viewer"] as const) {
  test(`the checks list keeps its columns for ${role}`, async ({ page }) => {
    const phone = test.info().project.name !== "desktop";
    await page.route("**/api/v1/me", async (route) => {
      const res = await route.fetch();
      if (!res.ok()) return route.fulfill({ response: res });
      return route.fulfill({ response: res, json: { ...(await res.json()), role } });
    });
    const base = { last_result_at: null, last_error: "", enabled: true, interval_s: 21600, timeout_s: 40 };
    const checks = [
      { ...base, id: 901, name: "ping", type: "ping", state: "up", latency_ms: 3 },
      { ...base, id: 902, name: "speed-test-of-the-second-internet-link", type: "speed", state: "up", latency_ms: 31, download_mbps: 481, upload_mbps: 341 },
      { ...base, id: 903, name: "api", type: "http", state: "maintenance", latency_ms: 12 },
    ];
    await page.route("**/api/v1/checks?host=web1", (route) => route.fulfill({ json: checks }));
    await page.route("**/api/v1/maintenance", (route) =>
      route.fulfill({ json: [{ id: 1, version: 1, object: "check:903", kind: "switch", active: true, active_now: true }] }),
    );
    await login(page, "/hosts/web1");

    const rows = page.locator('section[aria-labelledby="checks"] li');
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(2)).toContainText(/maintenance|manutenção/i);
    await expect(page.locator('section[aria-labelledby="checks"] li input')).toHaveCount(role === "admin" ? 3 : 0);
    const seen = await rows.evaluateAll((lis) =>
      lis.map((li) => {
        const box = (el: { getBoundingClientRect(): { left: number; right: number; top: number; bottom: number; height: number } }) => el.getBoundingClientRect();
        // the cells, in order: state, name, type, the strip of last results (not measured here), measures, note
        const [state, name, type, , measures, note] = [...li.children].filter((el) => el.tagName !== "INPUT").map(box);
        const r = box(li);
        if (!state || !name || !type || !measures) throw new Error("a cell is missing");
        const mid = (b: { top: number; height: number }) => b.top + b.height / 2;
        return {
          firstLine: Math.abs(mid(state) - mid(name)),
          secondLine: Math.abs(mid(type) - mid(measures)),
          apart: Math.abs(mid(name) - mid(type)),
          nameAt: name.left,
          nameAfterState: name.left - state.right,
          stateFromEdge: state.left - r.left,
          overflow: Math.max(name.right, measures.right) - r.right,
          noteBelow: note ? note.top - measures.bottom : 0,
        };
      }),
    );
    for (const row of seen) {
      expect(row.firstLine).toBeLessThan(3);
      expect(row.secondLine).toBeLessThan(3);
      expect(row.overflow).toBeLessThanOrEqual(0);
      expect(row.noteBelow).toBeGreaterThanOrEqual(0);
      expect(row.nameAfterState).toBeGreaterThanOrEqual(0);
      expect(row.stateFromEdge).toBeLessThan(60); // never pushed into the wide column
      if (phone) expect(row.apart).toBeGreaterThan(8);
      else {
        expect(row.apart).toBeLessThan(3);
        expect(Math.abs(row.nameAt - (seen[0]?.nameAt ?? 0))).toBeLessThan(1);
      }
    }
  });
}

// Spec 075, story 5 (issue #266): saving a speed check is all it takes to get its chart on the host.
test("a speed check saved on a host draws its chart there", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "isp", address: "127.0.0.1" });
  await login(page, "/hosts/isp");
  const noMetrics = page.getByText(/no metrics for this host|sem métricas para este host/i);
  await expect(noMetrics).toBeVisible();

  await page.getByRole("button", { name: /^add check$|^adicionar checagem$/i }).click();
  const form = page.getByRole("form");
  await form.getByRole("radio", { name: /internet speed|velocidade da internet/i }).check();
  await form.getByLabel(/^name|^nome/i).fill("link");
  await form.getByLabel(/^speed test server|^servidor de teste/i).fill("https://127.0.0.1:1"); // never the internet (FR-004)
  await form.getByLabel(/^download plan|^plano de download/i).fill("500");
  const asked = ["download", "upload"].map((way) =>
    page.waitForRequest((r) => {
      const query = new URL(r.url()).searchParams.get("query") ?? "";
      return query.includes(`epiak_check_${way}_bits_per_second{check="link",host="isp"}[21640s]`);
    }),
  );
  await form.getByRole("button", { name: /^create check$|^criar checagem$/i }).click();

  await Promise.all(asked); // no reload in between
  const speed = page.getByRole("region", { name: /^speed$|^velocidade$/i });
  await expect(speed.getByRole("figure")).toContainText("link");
  await expect(noMetrics).toHaveCount(0);
});

test("a check's page has the host's header card (#277)", async ({ page }) => {
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "isp2", address: "127.0.0.1" });
  const c = (await send("POST", "/checks", {
    host: "isp2",
    name: "link",
    type: "speed",
    params: { url: "https://127.0.0.1:1", plan_down_mbps: 500, min_percent: 70 }, // never the internet
    interval_s: 21600,
    timeout_s: 40,
  })) as { id: number };
  await login(page, `/checks/${c.id}`);
  const header = page.locator("header").filter({ has: page.getByRole("heading", { level: 1, name: "link" }) });
  await expect(header).toBeVisible();
  // Facts are cells of the card, label over value, not a raw list: the label is small and in
  // sentence case (spec 085: uppercase only on what needs someone).
  const type = header.locator("dt", { hasText: /^type$|^tipo$/i });
  await expect(type).toHaveCSS("text-transform", "none");
  await expect(header.locator("dd").filter({ hasText: /internet speed|velocidade da internet/i })).toBeVisible();
  await expect(header.getByRole("group").getByRole("button", { name: /^edit$|^editar$/i })).toBeVisible();
  // A speed check has no response-time chart: one dot every six hours says nothing (#277).
  await expect(page.getByRole("figure").filter({ hasText: /response time|tempo de resposta/i })).toHaveCount(0);
});

test("without the event stream, the screen says it is not live and keeps refreshing", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await page.route("**/api/v1/events", (route) => route.abort());
  await login(page);
  await expect(page.getByRole("status").filter({ hasText: /not live|não está ao vivo|não ao vivo/i })).toBeVisible();
  // FR-008: the overview is fetched again within 30 s without the stream.
  const again = page.waitForRequest((r) => r.url().endsWith("/api/v1/overview"), { timeout: 35_000 });
  await again;
  await page.unroute("**/api/v1/events");
  await expect(page.getByRole("status").filter({ hasText: /^live$|^ao vivo$/i })).toBeVisible({ timeout: 15_000 });
});


// Spec 007, FR-009: the go-to list opens from any screen and goes somewhere; it never filters.
test("go to a host from any screen", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "a keyboard shortcut");
  await login(page, "/settings/me");
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox").fill("web");
  await expect(page.getByRole("dialog").getByRole("option").first()).toContainText("web1");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/hosts\/web1$/);
});

// Spec 007, SC-005 and ADR-0014: fonts and everything else come from the Epiak server itself.
test("no request leaves the Epiak server", async ({ page }) => {
  const elsewhere: string[] = [];
  const own = new URL(srv.url).host;
  page.on("request", (r) => {
    const u = new URL(r.url());
    if (u.protocol.startsWith("http") && u.host !== own) elsewhere.push(r.url());
  });
  await login(page);
  for (const path of screens) {
    await page.goto(srv.url + path);
    await page.waitForLoadState("networkidle");
  }
  expect(elsewhere).toEqual([]);
});

// Spec 007, FR-011: the appearance applies at once and stays on this device.
test("appearance choices stay on the device", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await login(page, "/settings/me");
  await page.getByRole("radio", { name: /^dark$|^escuro$/i }).click();
  await page.getByRole("radio", { name: /^solid$|^sólido$/i }).click();
  const root = page.locator("html");
  await expect(root).toHaveAttribute("data-theme", "dark");
  await expect(root).toHaveAttribute("data-bar", "solid");
  await page.reload();
  await expect(root).toHaveAttribute("data-theme", "dark");
  await expect(root).toHaveAttribute("data-bar", "solid");
  await expect(page.getByRole("radio", { name: /^solid$|^sólido$/i })).toHaveAttribute("aria-checked", "true");
});
