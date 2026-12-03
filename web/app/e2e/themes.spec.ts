// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 108, SC-002 and SC-004: the three looks. Choosing one sets it and it survives a reload; the
// daily screens pass the accessibility check in each look, light and dark; at 390 px nothing
// scrolls sideways; with reduced transparency the surfaces are solid. With EPIAK_THEME_SHOTS set,
// the last two tests save screenshots of four screens, and of the agent's conversation, in every look and theme under
// test-results/themes/, for the maintainer.
import AxeBuilder from "@axe-core/playwright";
import { mkdirSync } from "node:fs";
import { agentApi, answer, at, now, proposal } from "./agentMock";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let incident = 0;

const LOOKS = ["instrument", "glass-a", "glass-b"] as const;
const SCHEMES = ["light", "dark"] as const;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  srv = await start();
  const { send } = await session(srv.url);
  for (const name of ["web1", "nas2"]) await send("POST", "/hosts", { name, address: "127.0.0.1", ping: false, labels: { site: "a" } });
  // Nothing listens on ports 1 and 2: a critical incident nobody takes and a high one.
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0, severity: "critical" });
  await send("POST", "/checks", { host: "nas2", name: "shut", type: "tcp", params: { port: 2 }, interval_s: 10, confirm_s: 0, severity: "high" });
  await send("POST", "/knowledge", { type: "note", title: "The web tier restarts at night", subjects: ["host:web1"] });
  incident = await waitFor(async () => {
    const open = (await send("GET", "/incidents?state=open")) as { id: number; root_name: string }[];
    return open.length >= 2 ? open.find((i) => i.root_name.startsWith("web1"))?.id : undefined;
  });
});
test.afterAll(async () => srv?.stop());

const screens = () => ["/", "/incidents", `/incidents/${incident}`, "/hosts", "/knowledge", "/settings/me"];

async function login(page: Page, next = "/") {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await expect(page.getByRole("status").filter({ hasText: /live|ao vivo/i })).toBeVisible();
}

// chooseLook chooses a look as the device keeps it, before the next page loads.
async function chooseLook(page: Page, look: string) {
  await page.evaluate(`localStorage.setItem("epiak.look", ${JSON.stringify(look)})`);
}

test("choosing each look sets it and it survives a reload", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  await login(page, "/settings/me");
  const root = page.locator("html");
  const looks = page.getByRole("radiogroup", { name: /^look$|^aparência$/i });
  const bar = page.getByRole("radiogroup", { name: /^bar$|^barra$/i });
  await expect(root).toHaveAttribute("data-look", "instrument");
  await expect(bar.getByRole("radio").first()).toBeEnabled();
  for (const [name, look] of [
    [/glass a|vidro a/i, "glass-a"],
    [/glass b|vidro b/i, "glass-b"],
    [/instrument/i, "instrument"],
  ] as const) {
    await looks.getByRole("radio", { name }).click();
    await expect(root).toHaveAttribute("data-look", look);
    await page.reload();
    await expect(root).toHaveAttribute("data-look", look);
    await expect(looks.getByRole("radio", { name })).toHaveAttribute("aria-checked", "true");
    // In a glass look the bar and the background are the look's: shown, not applying, and why.
    const own = look !== "instrument";
    if (own) await expect(bar.getByRole("radio").first()).toBeDisabled();
    else await expect(bar.getByRole("radio").first()).toBeEnabled();
    await expect(page.getByText(/apply to Instrument only|valem só para o Instrumento/)).toHaveCount(own ? 1 : 0);
  }
  // The arrow keys move the choice, as in every radio group.
  await looks.getByRole("radio", { name: /instrument/i }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(root).toHaveAttribute("data-look", "glass-a");
});

test("the daily screens are accessible in every look, light and dark", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "once is enough");
  test.setTimeout(300_000);
  await login(page);
  const found: string[] = [];
  for (const look of LOOKS) {
    await chooseLook(page, look);
    for (const scheme of SCHEMES) {
      await page.emulateMedia({ colorScheme: scheme });
      for (const path of screens()) {
        await page.goto(srv.url + path);
        await expect(page.locator("html")).toHaveAttribute("data-look", look);
        await page.waitForTimeout(400);
        await settle(page);
        const r = await new AxeBuilder({ page }).analyze();
        for (const v of r.violations.filter((v) => v.impact === "serious" || v.impact === "critical")) found.push(`${look} ${scheme} ${path}: ${v.id} ${v.nodes[0]?.target}`);
      }
    }
  }
  expect(found).toEqual([]);
});

test("at 390 px nothing scrolls sideways, in every look", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "a narrow window is set here");
  test.setTimeout(180_000);
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page);
  const wide: string[] = [];
  for (const look of LOOKS) {
    await chooseLook(page, look);
    for (const path of screens()) {
      await page.goto(srv.url + path);
      await page.waitForTimeout(400);
      await settle(page);
      const over = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
      if (over > 0) wide.push(`${look} ${path}: ${over}px`);
    }
  }
  expect(wide).toEqual([]);
});

test("with reduced transparency the surfaces and the bars are solid", async ({ page }) => {
  test.skip(test.info().project.name !== "desktop", "Chromium's media emulation");
  await login(page);
  const cdp = await page.context().newCDPSession(page);
  for (const look of ["glass-a", "glass-b"]) {
    await chooseLook(page, look);
    await page.goto(srv.url + "/");
    const glass = await page.evaluate<string>('getComputedStyle(document.documentElement).getPropertyValue("--surface-filter").trim()');
    expect(glass).not.toBe("none");
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-transparency", value: "reduce" }] });
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("data-look", look);
    const solid = await page.evaluate<{ filter: string; ground: string; panel: string; bar: string }>(`(() => {
      const css = getComputedStyle(document.documentElement);
      const header = document.querySelector("header");
      return {
        filter: css.getPropertyValue("--surface-filter").trim(),
        ground: css.getPropertyValue("--surface-ground").trim(),
        panel: css.getPropertyValue("--panel").trim(),
        bar: header ? getComputedStyle(header).backdropFilter : "",
      };
    })()`);
    expect(solid.filter).toBe("none");
    expect(solid.ground).toBe(solid.panel);
    expect(solid.bar).toBe("none");
    await cdp.send("Emulation.setEmulatedMedia", { features: [] });
  }
});

// SC-004: for the maintainer, not a check. EPIAK_THEME_SHOTS=1 saves the overview, an incident's
// page, Hosts and a settings screen in the three looks, light and dark, desktop and phone.
test("screenshots of the looks", async ({ page }, info) => {
  test.skip(!process.env.EPIAK_THEME_SHOTS, "set EPIAK_THEME_SHOTS to take them");
  test.setTimeout(300_000);
  const dir = "test-results/themes";
  mkdirSync(dir, { recursive: true });
  await login(page);
  const shots: [string, string][] = [
    ["overview", "/"],
    ["incident", `/incidents/${incident}`],
    ["hosts", "/hosts"],
    ["settings", "/settings/me"],
  ];
  for (const look of LOOKS) {
    await chooseLook(page, look);
    for (const scheme of SCHEMES) {
      await page.emulateMedia({ colorScheme: scheme });
      for (const [name, path] of shots) {
        await page.goto(srv.url + path);
        await page.waitForTimeout(name === "incident" ? 1500 : 800);
        await settle(page);
        await page.screenshot({ path: `${dir}/${info.project.name}-${look}-${scheme}-${name}.png`, fullPage: true });
      }
    }
  }
});

// The agent's conversation (spec 109) in the same looks: an answer, its folded steps opened, and a
// proposal that waits, beside a list with a second conversation. The API is the mock of agent.spec.ts.
test("screenshots of the agent's conversation in the looks", async ({ page }, info) => {
  test.skip(!process.env.EPIAK_THEME_SHOTS, "set EPIAK_THEME_SHOTS to take them");
  test.setTimeout(300_000);
  const dir = "test-results/themes";
  mkdirSync(dir, { recursive: true });
  const m = await agentApi(page);
  m.conversations.push(
    { id: 8, title: "Clean the disk of web1", subject_host: "web1", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() },
    { id: 9, title: "What changed in the night?", agent: "Epibot", state: "idle", created_at: now(), updated_at: now() },
  );
  m.entries[8] = [
    { seq: 1, at: at(0), role: "person", body: { text: "Clean the disk of web1" } },
    ...answer.slice(0, 2),
    ...answer.slice(2).map((e) => ({ ...e, seq: 4 })),
    { ...proposal("waiting"), seq: 5, at: at(8) },
  ];
  m.entries[9] = [{ seq: 1, at: at(0), role: "person", body: { text: "What changed in the night?" } }, ...answer.slice(2)];
  await login(page);
  for (const look of LOOKS) {
    await chooseLook(page, look);
    for (const scheme of SCHEMES) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.goto(`${srv.url}/conversations/8`);
      await expect(page.getByRole("heading", { name: "Proposed repair on web1" })).toBeVisible();
      await page.getByText(/^Consulted 2 things/).click();
      await expect(page.getByText("uptime")).toBeVisible();
      await page.waitForTimeout(600);
      await settle(page);
      const base = `${dir}/${info.project.name}-${look}-${scheme}-conversation`;
      await page.screenshot({ path: `${base}.png`, fullPage: true });
      if (info.project.name === "phone") {
        await page.goto(`${srv.url}/conversations`);
        await expect(page.getByRole("link", { name: "Clean the disk of web1" })).toBeVisible();
        await page.waitForTimeout(400);
        await settle(page);
        await page.screenshot({ path: `${base}-list.png`, fullPage: true });
      }
    }
  }
});
