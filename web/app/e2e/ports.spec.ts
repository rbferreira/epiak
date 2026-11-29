// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The ports and firewall block of a host's page (spec 087, part 2): the ports in words, what the
// server could reach, the one that needs someone, accepting a port (an operator's write, then the
// row says accepted), UDP said plainly, and no sideways scroll on a phone.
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
test.afterAll(async () => srv?.stop());

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
}

const ago = (h: number) => new Date(Date.now() - h * 3600_000).toISOString();
const listener = (o: Record<string, unknown>) => ({
  proto: "tcp", addr: "0.0.0.0", port: 80, scope: "any", first_seen: ago(500), last_seen: ago(0),
  reachable: "yes", accepted: false, new: false, exposed: false, ...o,
});

function answer(accepted: boolean) {
  return {
    probe: true,
    has_report: true,
    received_at: ago(0),
    listeners: [
      listener({ port: 22, process: "sshd" }),
      listener({ port: 8080, process: "python3", first_seen: ago(3), new: !accepted, exposed: !accepted, accepted }),
      listener({ port: 8088, process: "docker-proxy", docker: true, container: "shop", first_seen: ago(400) }),
      listener({ proto: "udp", port: 5353, reachable: "unknown" }),
      listener({ port: 6379, addr: "127.0.0.1", scope: "loopback", reachable: "unknown" }),
    ],
    firewall: {
      report: { services: [{ name: "ufw", state: "active" }], files: [{ path: "/etc/ufw/user.rules", hash: "0123456789abcdef", rules: 3 }] },
      received_at: ago(0), active: true, protected_once: true, reduced: [],
    },
  };
}

test("a new reachable port needs someone and an operator accepts it", async ({ page }) => {
  let accepted = false;
  const puts: string[] = [];
  await page.route("**/api/v1/hosts/web1/ports", (route) => route.fulfill({ json: answer(accepted) }));
  await page.route("**/api/v1/hosts/web1/ports/*/*/accepted", async (route) => {
    puts.push(route.request().method() + " " + new URL(route.request().url()).pathname + " " + route.request().postData());
    accepted = JSON.parse(route.request().postData() ?? "{}").accepted === true;
    await route.fulfill({ status: 204 });
  });
  await login(page, "/hosts/web1");
  const block = page.getByRole("region", { name: "Ports and firewall" });
  await expect(block).toBeVisible();
  await expect(block).toContainText("4 ports open to other machines");
  await expect(block).toContainText("1 new");
  const rows = block.locator("li");
  await expect(rows).toHaveCount(5);
  // What needs someone is first, with its word; nothing else carries the state.
  await expect(rows.first()).toContainText("tcp/8080");
  await expect(rows.first()).toContainText("New and reachable");
  await expect(block.locator('li[data-state="exposed"]')).toHaveCount(1);
  // UDP, Docker and loopback say what they are.
  await expect(block.locator('li[data-id="udp/5353"]')).toContainText("never raises an alert");
  await expect(block.locator('li[data-id="tcp/8088"]')).toContainText("Docker");
  await expect(block.locator('li[data-id="tcp/8088"]')).toContainText("container shop");
  await expect(block.locator('li[data-id="tcp/6379"]')).toContainText("This machine only");
  await expect(block).toContainText("Running (ufw)");
  // One action per row: only the new port can be accepted.
  await expect(block.getByRole("button")).toHaveCount(1);
  await block.getByRole("button", { name: "Accept tcp/8080: it will not raise an alert" }).click();
  await expect(block.locator('li[data-id="tcp/8080"]')).toContainText("Accepted");
  expect(puts).toEqual(["PUT /api/v1/hosts/web1/ports/tcp/8080/accepted {\"accepted\":true}"]);
  await expect(block.locator('li[data-state="exposed"]')).toHaveCount(0);
  await block.getByRole("button", { name: "Stop accepting tcp/8080" }).click();
  await expect(block.locator('li[data-id="tcp/8080"]')).toContainText("New and reachable");
  // No sideways scroll on a phone or at desktop width, and nothing serious for a screen reader.
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
    expect(overflow, `sideways scroll at ${width} px`).toBeLessThanOrEqual(0);
  }
  await settle(page);
  const serious = (await new AxeBuilder({ page }).include("#ports").analyze()).violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => v.id)).toEqual([]);
});

test("a host that never reported its ports has no block", async ({ page }) => {
  await page.route("**/api/v1/hosts/web1/ports", (route) => route.fulfill({ json: { probe: true, has_report: false, listeners: [], firewall: null } }));
  // The block is absent while loading too: wait for the answer and the page around it first. The
  // host page's charts heading is "Metrics" since the hosts redesign.
  const answered = page.waitForResponse("**/api/v1/hosts/web1/ports");
  await login(page, "/hosts/web1");
  await answered;
  await expect(page.getByRole("heading", { name: /^(metrics|métricas)$/i, level: 2 })).toBeVisible();
  await expect(page.getByRole("region", { name: "Ports and firewall" })).toHaveCount(0);
});
