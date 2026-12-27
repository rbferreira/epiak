// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Checks from several vantages in the browser (spec 092, part 3): the editor says what each agent
// allows and warns before saving; the check's page has a row per vantage; a host's page says what
// its host allows; none of it makes a phone scroll sideways. The agents and the vantages' states
// are answered by the test (page.route): a real agent is the real-machine check (T040).
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, type Server } from "./server";

let srv: Server;
let tcpID: number;
let httpID: number;

test.beforeAll(async () => {
  srv = await start();
  const { send } = await session(srv.url);
  await send("POST", "/hosts", { name: "web1", address: "192.0.2.10" });
  const tcp = (await send("POST", "/checks", { host: "web1", name: "db", type: "tcp", params: { address: "198.51.100.7", port: 5432 }, interval_s: 3600 })) as { id: number };
  tcpID = tcp.id;
  const http = (await send("POST", "/checks", {
    host: "web1",
    name: "api",
    type: "http",
    params: { url: "https://db.example.test/", auth_kind: "bearer" },
    secret: "token-for-the-test",
    interval_s: 3600,
  })) as { id: number };
  httpID = http.id;
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" })); // a page that closes while a mocked route fetches fails the test
test.afterAll(async () => srv?.stop());

const agents = [
  {
    host: "edge",
    connected: true,
    eligible: true,
    policy: { state: "on", path: "/etc/epiak/vantage.yaml", targets: ["192.0.2.0/24", "db.example.test"], ports: [80, 443, 5432], kinds: ["ping", "tcp"], allow: {}, runs_per_minute: 30 },
  },
  { host: "old", connected: true, eligible: false, reason: "agent_too_old" },
  { host: "plain", connected: true, eligible: false, reason: "off" },
  { host: "odd", connected: false, eligible: false, reason: "ignored", file_reason: "the file can be written by its group" },
];

async function login(page: Page, path: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(path)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page).toHaveURL(new RegExp(path.replace(/[?]/g, "\\?") + "$"));
}

async function noSidewaysScroll(page: Page) {
  const wide = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(wide).toBeLessThanOrEqual(0);
}

test("the editor offers the agents with what each allows, and says what cannot run before saving", async ({ page }) => {
  await page.route("**/api/v1/agents/vantages", (route) => route.fulfill({ json: agents }));
  await login(page, `/checks/${tcpID}?edit=1`);
  const form = page.getByRole("form", { name: /edit db|editar db/i });

  // Nothing is chosen but the server: one line, and a way to choose.
  await expect(form.getByText(/runs from the epiak server only|roda só a partir do servidor epiak/i)).toBeVisible();
  await form.getByRole("button", { name: /choose where it runs from|escolher de onde roda/i }).click();

  const edge = form.getByRole("checkbox", { name: "edge" });
  await expect(edge).toBeEnabled();
  await expect(form.getByText(/allows ping, tcp to 192\.0\.2\.0\/24, db\.example\.test · ports 80, 443, 5432 · no secrets|permite ping, tcp para 192\.0\.2\.0\/24/i)).toBeVisible();
  // An agent that does not allow it is listed with why, and cannot be chosen.
  await expect(form.getByRole("checkbox", { name: "old" })).toBeDisabled();
  await expect(form.getByText(/its agent is too old|o agente é antigo demais/i)).toBeVisible();
  await expect(form.getByRole("checkbox", { name: "plain" })).toBeDisabled();
  await expect(form.getByRole("checkbox", { name: "odd" })).toBeDisabled();
  await expect(form.getByText(/can be written by its group|escrito pelo grupo|group/i).first()).toBeVisible();

  // The rule only appears with two places; the target is outside what edge allows: said before saving.
  await expect(form.getByRole("radio", { name: /all of them fail|todos falham/i })).toHaveCount(0);
  await edge.check();
  await expect(form.getByText(/outside what edge allows|fora do que edge permite/i)).toBeVisible();
  await expect(form.getByRole("radio", { name: /all of them fail|todos falham/i })).toBeChecked();
  await expect(form.getByText(/tells a dead service from a broken path|distingue um serviço parado/i)).toBeVisible();
  await form.getByRole("radio", { name: /any of them fails|qualquer um falha/i }).check();
  await expect(form.getByRole("radio", { name: /any of them fails|qualquer um falha/i })).toBeChecked();
  await expect(form.getByRole("button", { name: /^save$|^salvar$/i })).toBeEnabled();

  // The target moves into the scope: the warning goes away.
  await form.getByRole("textbox", { name: /^address|^endereço/i }).fill("192.0.2.20");
  await expect(form.getByText(/outside what edge allows|fora do que edge permite/i)).toHaveCount(0);
  await noSidewaysScroll(page);
});

test("a check that needs a secret or a kind the agent does not allow is marked as one that will not save", async ({ page }) => {
  await page.route("**/api/v1/agents/vantages", (route) => route.fulfill({ json: agents }));
  await login(page, `/checks/${httpID}?edit=1`);
  const form = page.getByRole("form", { name: /edit api|editar api/i });
  await form.getByRole("button", { name: /choose where it runs from|escolher de onde roda/i }).click();
  await form.getByRole("checkbox", { name: "edge" }).check();
  await expect(form.getByText(/does not allow http checks|não permite checagens do tipo http/i)).toBeVisible();
  await expect(form.getByText(/does not accept checks with a password or token|não aceita checagens com senha ou token/i)).toBeVisible();
  await expect(form.getByText(/will not save|não será salvo/i).first()).toBeVisible();
  await noSidewaysScroll(page);
});

test("with no agent, the editor says how a host allows it, in one quiet line", async ({ page }) => {
  await page.route("**/api/v1/agents/vantages", (route) => route.fulfill({ json: [] }));
  await login(page, `/checks/${tcpID}?edit=1`);
  const form = page.getByRole("form", { name: /edit db|editar db/i });
  await expect(form.getByText("/etc/epiak/vantage.yaml")).toBeVisible();
  await expect(form.getByText("docs/guide/agent.md")).toBeVisible();
  await expect(form.getByRole("checkbox", { name: "edge" })).toHaveCount(0);
});

test("the check's page has a row per vantage, the rule in words and a strip for each", async ({ page }) => {
  const down = { vantage: "server", state: "down", last_result_at: new Date().toISOString(), latency_ms: 1500, last_error: "timeout" };
  const up = { vantage: "agent:edge", state: "up", last_result_at: new Date().toISOString(), latency_ms: 12.4, last_error: "" };
  const unknown = { vantage: "agent:lab", state: "unknown", last_result_at: null, latency_ms: null, last_error: "the agent is not connected" };
  await page.route(new RegExp(`/api/v1/checks/${tcpID}$`), async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    await route.fulfill({
      response: res,
      json: { ...body, vantages: ["server", "agent:edge", "agent:lab"], vantage_rule: "all", vantage_status: [down, up, unknown] },
    });
  });
  const asked: string[] = [];
  await page.route("**/prometheus/api/v1/query_range**", async (route) => {
    const q = new URL(route.request().url()).searchParams.get("query") ?? "";
    const latency = q.includes("epiak_check_vantage_latency_seconds");
    if (!q.includes("epiak_check_vantage_up") && !latency) return route.continue();
    asked.push(q);
    const url = new URL(route.request().url());
    const start = Number(url.searchParams.get("start"));
    const end = Number(url.searchParams.get("end"));
    const step = Number(url.searchParams.get("step"));
    const at = (i: number) => start + i * step;
    const n = Math.round((end - start) / step) + 1; // the strip's stretches, whatever their number
    const values = (v: (n: number) => number | null) =>
      Array.from({ length: n }, (_, i) => v(i)).flatMap((x, i) => (x === null ? [] : [[at(i), String(latency ? 0.02 : x)]]));
    return route.fulfill({
      json: {
        status: "success",
        data: {
          resultType: "matrix",
          result: [
            { metric: { host: "server" }, values: values((i) => (i >= n - 4 ? 0 : 1)) },
            { metric: { host: "edge" }, values: values(() => 1) },
          ],
        },
      },
    });
  });
  await login(page, `/checks/${tcpID}`);

  await expect(page.getByText(/down when all fail: 1 of 2 failing|fora do ar quando todos falham: 1 de 2 falhando/i)).toBeVisible();
  await expect(page.getByText(/unknown: 1|desconhecidos: 1/i)).toBeVisible();
  const rows = page.locator('section[aria-labelledby="vantages"] li');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0)).toContainText(/epiak server|servidor epiak/i);
  await expect(rows.nth(0)).toContainText(/down|fora/i);
  await expect(rows.nth(0)).toContainText("timeout");
  await expect(rows.nth(1)).toContainText("edge");
  await expect(rows.nth(1)).toContainText(/up|no ar/i);
  await expect(rows.nth(2)).toContainText(/unknown|desconhecido/i);
  await expect(rows.nth(2)).toContainText(/the agent is not connected/i);
  // One request for every vantage's strip, and the strips are drawn from it.
  expect(asked.length).toBeGreaterThan(0);
  // The strip is the heartbeat strip of every check (spec 083): its label sums the bars up.
  await expect(rows.nth(0).getByRole("img")).toHaveAttribute("aria-label", /4 (down|fora)/i);
  await expect(rows.nth(1).getByRole("img")).toHaveAttribute("aria-label", /edge.*30.*: 30 (up|no ar)/i);
  await noSidewaysScroll(page);
});

test("a host's page says what its host allows, read-only, and where to change it", async ({ page }) => {
  const web1 = { host: "web1", connected: true, eligible: false, reason: "off" };
  await page.route("**/api/v1/agents/vantages", (route) => route.fulfill({ json: [...agents, web1] }));
  await page.route("**/api/v1/hosts/web1/agent", (route) =>
    route.fulfill({ json: { version: "0.0.1", behind: false, connected: true, can_uninstall: true, last_seen_at: new Date().toISOString(), buffer: "", update: null } }),
  );
  await login(page, "/hosts/web1");
  const section = page.getByRole("region", { name: /checks run from this host|checagens rodadas a partir deste host/i });
  await expect(section).toBeVisible();
  await expect(section).toContainText(/this host does not allow epiak to run checks from it|não permite que o epiak rode/i);
  await expect(section).toContainText("/etc/epiak/vantage.yaml");
  await expect(section.getByRole("button")).toHaveCount(0); // nothing to edit here
  await noSidewaysScroll(page);
});
