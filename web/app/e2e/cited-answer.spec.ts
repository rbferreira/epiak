// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 090 in the browser: the model's cause cites the facts it rests on. A fake OpenAI-compatible
// provider answers with one claim citing a real fact of the document it was sent, one citing an
// invented id, and markup and a foreign link in its summary; the page shows the fact in Epiak's
// words, says one claim was left out, shows none of the markup, keeps the rules' cause beside it,
// rates each author apart, fits a phone and passes axe.
import AxeBuilder from "@axe-core/playwright";
import { settle } from "./settle";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type Server as HTTPServer } from "node:http";
import type { AddressInfo } from "node:net";
import { ADMIN, PASSWORD, session, start, waitFor, type Server } from "./server";

let srv: Server;
let fake: HTTPServer;
let send: Awaited<ReturnType<typeof session>>["send"];
let incident: number;

const claim = "The port was closed when the check first ran.";

// answer cites the first fact of the document the fake was sent, so the claim rests on something
// real whatever the ids are on this run.
function answer(system: string, user: string): string {
  if (system.includes('"title"')) return JSON.stringify({ title: "t", body: "b" });
  if (system.includes("postmortem")) return JSON.stringify({ summary: "s", claims: [] });
  if (system.includes("single word")) return "ok";
  const cited = /\[((?:event|incident|object|audit):[^\]\s]+)\]/.exec(user)?.[1] ?? "incident:1";
  return JSON.stringify({
    summary: "<b>Nothing</b> listens on the port. See https://evil.example.net/fix",
    confidence: "medium",
    claims: [
      { text: claim, facts: [cited] },
      { text: "A deploy ran just before.", facts: ["audit:999999"] },
    ],
    watch: { condition: "none", fact: "", value: null, minutes: null, times: null },
  });
}

test.beforeAll(async () => {
  fake = createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      const msg = JSON.parse(body || "{}") as { messages?: { content: string }[] };
      res.setHeader("Content-Type", "application/json");
      res.end(
        JSON.stringify({
          model: "fake-1",
          choices: [{ message: { content: answer(msg.messages?.[0]?.content ?? "", msg.messages?.[1]?.content ?? "") } }],
          usage: { prompt_tokens: 120, completion_tokens: 30 },
        }),
      );
    });
  });
  await new Promise<void>((r) => fake.listen(0, "127.0.0.1", r));
  const fakeURL = `http://127.0.0.1:${(fake.address() as AddressInfo).port}/v1`;
  srv = await start();
  ({ send } = await session(srv.url));
  await send("PUT", "/ai/provider", { kind: "openai", base_url: fakeURL, model: "fake-1", key: "sk-e2e" });
  const features = (await send("GET", "/ai/features")) as { feature: string; version: number }[];
  const pc = features.find((f) => f.feature === "probable_cause");
  await send("PUT", "/ai/features/probable_cause", { enabled: true }, { "If-Match": String(pc?.version) });
  await send("POST", "/hosts", { name: "web1", address: "127.0.0.1" });
  await send("POST", "/checks", { host: "web1", name: "closed", type: "tcp", params: { port: 1 }, interval_s: 10, confirm_s: 0 });
  incident = await waitFor(async () => ((await send("GET", "/incidents?state=open")) as { id: number }[])[0]?.id);
  await waitFor(
    async () => ((await send("GET", `/incidents/${incident}`)) as { probable_cause: { model_answer: unknown } | null }).probable_cause?.model_answer ?? undefined,
  );
});

test.afterAll(async () => {
  await srv?.stop();
  fake?.close();
});

async function login(page: Page, next: string) {
  await page.goto(`${srv.url}/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel(/username|usuário/i).fill(ADMIN);
  await page.getByLabel(/^password|^senha/i).fill(PASSWORD);
  await page.getByRole("button", { name: /log in|entrar/i }).click();
  await page.waitForURL((u) => u.pathname === next);
}

test("the model's claim shows the fact it rests on, the invented one is left out, no markup reaches the page", async ({ page }) => {
  await login(page, `/incidents/${incident}`);
  const block = page.getByRole("region", { name: "Probable cause" });
  const model = block.getByRole("group", { name: "Written by fake-1" });
  await expect(model).toContainText("Nothing listens on the port.");
  // Its own confidence is a short label, with the whole sentence on it.
  await expect(model.getByTitle("it says it is fairly sure")).toHaveText("Fairly sure");
  // The reasoning is folded behind one line that says how much is inside, and opens.
  const reasoning = model.locator("details");
  await expect(reasoning.locator("summary")).toContainText("1 point · 1 fact");
  await expect(model.getByText(claim)).toBeHidden();
  await reasoning.locator("summary").click();
  await expect(model.getByText(claim)).toBeVisible();
  await expect(reasoning.locator("[data-fact]")).toHaveCount(1);
  await expect(model).toContainText("1 unsupported claim left out");
  await expect(model).not.toContainText("A deploy ran just before.");
  await expect(model).not.toContainText("evil.example.net");
  await expect(model.locator("b")).toHaveCount(0);
  await expect(model.locator('a[href*="evil"]')).toHaveCount(0);
  // The rules' cause is still there, beside it, and each is rated on its own.
  const rules = block.getByRole("group", { name: "By the rules" });
  await expect(rules).toBeVisible();
  await model.getByRole("button", { name: "No, the model was wrong" }).click();
  await expect(model).toContainText("admin said the model was wrong");
  await expect(model.getByRole("button", { name: "No, the model was wrong" })).toHaveAttribute("aria-pressed", "true");
  await settle(page);
  const a11y = await new AxeBuilder({ page }).analyze();
  expect(a11y.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => v.id)).toEqual([]);
});

test("the cited answer fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await login(page, `/incidents/${incident}`);
  await expect(page.getByRole("region", { name: "Probable cause" })).toContainText(claim);
  const overflow = await page.evaluate<number>("document.documentElement.scrollWidth - document.documentElement.clientWidth");
  expect(overflow).toBeLessThanOrEqual(0);
});
