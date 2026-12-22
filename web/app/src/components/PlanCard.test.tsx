// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { Plan, PlanItem } from "../api/plans";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import { forgetKeptMade, PlanCard } from "./PlanCard";

const i18n = i18next.createInstance();

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: "pt-BR",
    resources: {
      en: { translation: en },
      "pt-BR": { translation: ptBR },
    },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});

afterEach(() => {
  cleanup();
  forgetKeptMade();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function item(n: number, over: Partial<PlanItem> = {}): PlanItem {
  return {
    n,
    name: `item-${n}`,
    args: { id: n },
    changes: [],
    chosen: true,
    state: "waiting",
    ...over,
  };
}

function makePlan(over: Partial<Plan> = {}): Plan {
  return {
    id: 10,
    agent: "Epibot",
    action: "PATCH /checks/{id}",
    risk: "change",
    note: "",
    secrets: [],
    state: "waiting",
    created_at: "2026-12-16T20:00:00Z",
    expires_at: "2026-12-16T21:00:00Z",
    items: [
      item(1, { name: "http-web1", args: { id: 1, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] }),
      item(2, { name: "http-web2", args: { id: 2, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] }),
    ],
    ...over,
  };
}

function stubApi(handler: (method: string, path: string, body: unknown) => { status?: number; json?: unknown }) {
  const calls: { method: string; path: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.replace(/^\/api\/v1/, "");
      const method = (init?.method ?? "GET").toUpperCase();
      const rawBody = typeof init?.body === "string" ? init.body : undefined;
      const body = rawBody ? JSON.parse(rawBody) : undefined;
      calls.push({ method, path, body });
      const res = path === "/me" ? { json: { username: "admin", role: "admin", utc: true } } : handler(method, path, body);
      const status = res.status ?? 200;
      if (status === 204 || res.json === undefined) {
        return new Response(null, { status });
      }
      return new Response(JSON.stringify(res.json), { status, headers: { "Content-Type": "application/json" } });
    }),
  );
  return calls;
}

function mount(id = 10) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={qc}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <PlanCard id={id} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return { qc, ...view };
}

describe("PlanCard", () => {
  it("tracks ticks in the Approve count, disables Approve when none ticked, and sends unticked items in left", async () => {
    const user = userEvent.setup();
    const pl = makePlan({
      items: [
        item(1, { name: "http-web1", args: { id: 1, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] }),
        item(2, { name: "http-web2", args: { id: 2, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] }),
        item(3, { name: "http-db1", args: { id: 3, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] }),
      ],
    });
    const calls = stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: pl };
      if (method === "POST" && path === "/plans/10/decide") return { status: 202 };
      return { status: 404 };
    });

    mount(10);
    const approve = await screen.findByRole("button", { name: "Aprovar 3" });
    expect(approve).toBeEnabled();

    const chk1 = screen.getByLabelText("http-web1");
    const chk2 = screen.getByLabelText("http-web2");
    const chk3 = screen.getByLabelText("http-db1");

    await user.click(chk2);
    expect(screen.getByRole("button", { name: "Aprovar 2" })).toBeEnabled();

    await user.click(chk1);
    await user.click(chk3);
    expect(screen.getByRole("button", { name: "Aprovar 0" })).toBeDisabled();

    // Tick item 1 back and approve: left must name 2 and 3.
    await user.click(chk1);
    const btn = screen.getByRole("button", { name: "Aprovar 1" });
    expect(btn).toBeEnabled();
    await user.click(btn);

    await waitFor(() => {
      const post = calls.find((c) => c.method === "POST" && c.path === "/plans/10/decide");
      expect(post?.body).toEqual({ approve: true, left: [2, 3] });
    });
  });

  it("keeps focus on the card when Approve goes away, and says how the plan ended", async () => {
    const user = userEvent.setup();
    let current = makePlan({ items: [item(1, { name: "http-web1", args: { id: 1, interval_s: 30 }, changes: [{ field: "interval_s", before: 60, after: 30 }] })] });
    stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: current };
      if (method === "POST" && path === "/plans/10/decide") {
        current = makePlan({ state: "done", items: [item(1, { name: "http-web1", state: "failed", detail: { code: "refused" } })] });
        return { status: 202 };
      }
      return { status: 404 };
    });

    mount(10);
    await user.click(await screen.findByRole("button", { name: "Aprovar" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Aprovar" })).toBeNull());
    expect(screen.getByRole("heading", { level: 3 })).toHaveFocus();
    // The live region is the one the card keeps: it does not go with the running block.
    const live = screen.getByText("Concluído com falhas · 1 falhou", { selector: "[role=status]" });
    expect(live).toHaveAttribute("aria-live", "polite");
  });

  it("shows every argument in args that is not among changes, and opens a single-object plan with no checkbox", async () => {
    const pl = makePlan({
      items: [
        item(1, {
          name: "http-web1",
          args: { id: 99, interval_s: 30, obscure_param: "alpha" },
          changes: [{ field: "interval_s", before: 60, after: 30 }],
        }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByText("http-web1")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).toBeNull();
    // Single item is open from the start: extra args id and obscure_param are visible.
    expect(screen.getByText("99")).toBeInTheDocument();
    expect(screen.getByText("obscure_param")).toBeInTheDocument();
    expect(screen.getByText("alpha")).toBeInTheDocument();
  });

  it("blocks Approve while a needed secret is empty and sends its value only in the decide request body", async () => {
    const user = userEvent.setup();
    const pl = makePlan({
      action: "POST /users",
      risk: "alone",
      secrets: [{ field: "password", needed: true }],
      items: [
        item(1, {
          name: "maria",
          args: { username: "maria", role: "operator" },
          changes: [
            { field: "username", before: null, after: "maria" },
            { field: "role", before: null, after: "operator" },
          ],
        }),
      ],
    });
    const calls = stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: pl };
      if (method === "POST" && path === "/plans/10/decide") return { status: 202 };
      return { status: 404 };
    });

    const { qc } = mount(10);
    expect(await screen.findByText("Só você vê isto: não vai para o Epibot nem fica guardado.")).toBeInTheDocument();
    expect(screen.getByText("Obrigatório para aprovar.")).toBeInTheDocument();

    // The risk is a neutral mark beside the title, in words.
    expect(screen.getByText("Só se aprova aqui")).toBeInTheDocument();

    // Risk is alone: button label says the act ("Criar 1 usuário").
    const approve = screen.getByRole("button", { name: "Criar 1 usuário" });
    expect(approve).toBeDisabled();

    const pw = screen.getByLabelText("Senha") as HTMLInputElement;
    expect(pw.type).toBe("password");
    await user.type(pw, "s3cret-value!");
    expect(approve).toBeEnabled();

    await user.click(approve);
    await waitFor(() => {
      const post = calls.find((c) => c.method === "POST" && c.path === "/plans/10/decide");
      expect(post?.body).toEqual({ approve: true, left: [], secrets: { password: "s3cret-value!" } });
    });

    // Cleared from the input and never present in any react-query key or cache.
    expect(pw.value).toBe("");
    const serializedCache = JSON.stringify(qc.getQueryCache().getAll().map((q) => q.queryKey));
    expect(serializedCache).not.toContain("s3cret-value!");
  });

  it("puts unchoosable items in their own group at the end with what is missing and a link to the note", async () => {
    const pl = makePlan({
      action: "accept_rewrites",
      items: [
        item(1, { name: "Disk full on db1", args: { id: 11, rewrite: "r1" }, chosen: true, state: "waiting" }),
        item(2, {
          name: "Nginx crash on web1",
          args: { id: 42, rewrite: "r2" },
          chosen: false,
          state: "left",
          detail: { code: "missing_field", params: { field: "fix" } },
        }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByText("Não pode ser escolhido (1)")).toBeInTheDocument();
    expect(screen.getByText("Nginx crash on web1")).toBeInTheDocument();
    expect(screen.getByText("Falta preencher: Correção")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: "Abrir nota" });
    expect(link).toHaveAttribute("href", "/knowledge/42");
    // Unchoosable item has no checkbox.
    expect(screen.queryByLabelText("Nginx crash on web1")).toBeNull();
  });

  it("transitions from running (progressbar + Stop) to ended (counts, failed/skipped open, rest folded, made copy box)", async () => {
    const user = userEvent.setup();
    let current: Plan = makePlan({
      action: "POST /knowledge/{id}/rewrite",
      risk: "read",
      state: "running",
      items: [
        item(1, { name: "Draft A", state: "done" }),
        item(2, { name: "Draft B", state: "running" }),
        item(3, { name: "Draft C", state: "waiting" }),
      ],
    });
    const calls = stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: current };
      if (method === "POST" && path === "/plans/10/stop") return { status: 202 };
      return { status: 404 };
    });

    const { qc } = mount(10);
    const bar = await screen.findByRole("progressbar");
    expect(bar).toHaveAttribute("aria-valuenow", "1");
    expect(bar).toHaveAttribute("aria-valuemax", "3");
    expect((bar.firstElementChild as HTMLElement).style.transform).toBe("scaleX(0.33)"); // the bar is scaled, not resized
    expect(screen.getByText("Agora: Draft B")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Parar depois do item atual" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/plans/10/stop")).toBe(true));

    // Plan finishes with 1 done (with a made secret), 1 skipped, 1 failed.
    current = makePlan({
      action: "POST /knowledge/{id}/rewrite",
      state: "done",
      items: [
        item(1, { name: "Draft A", state: "done", made: "epk_once_token" }),
        item(2, { name: "Draft B", state: "skipped", detail: { code: "changed" } }),
        item(3, { name: "Draft C", state: "failed", detail: { code: "refused", params: { status: "409", code: "conflict" } } }),
      ],
    });
    await qc.invalidateQueries({ queryKey: ["plan", 10] });

    expect(await screen.findByText("1 feito · 1 pulado · 1 falhou")).toBeInTheDocument();
    // Failed and skipped are open immediately with their reasons.
    expect(screen.getByText("Draft C")).toBeInTheDocument();
    expect(screen.getByText(/recusou esta ação/i)).toBeInTheDocument();
    expect(screen.getByText("Draft B")).toBeInTheDocument();
    expect(screen.getByText("Mudou desde que foi mostrado e foi pulado.")).toBeInTheDocument();
    // Done item is folded inside <details>.
    const details = document.querySelector("details");
    expect(details).not.toBeNull();
    expect(details?.open).toBe(false);
    // One-time secret copy box is shown with its warning.
    expect(screen.getByText("epk_once_token")).toBeInTheDocument();
    expect(screen.getByText("Mostrado só uma vez. Copie agora: não vai aparecer de novo.")).toBeInTheDocument();
    // Stop was asked and the plan still ended done: it says the stop came too late.
    expect(screen.getByText("Não deu para parar a tempo: o último item já estava em andamento e foi até o fim.")).toBeInTheDocument();
  });

  it("shows a made secret while the plan still runs, and keeps it when the card is mounted again, until it was copied", async () => {
    const user = userEvent.setup();
    let made = true; // the server gives it to the first read only
    stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") {
        const pl = makePlan({
          action: "POST /tokens",
          state: "running",
          items: [item(1, { name: "Token A", state: "done", ...(made ? { made: "epk_once_token" } : {}) }), item(2, { name: "Token B", state: "running" })],
        });
        made = false;
        return { json: pl };
      }
      return { status: 404 };
    });

    const first = mount(10);
    expect(await screen.findByText("epk_once_token")).toBeInTheDocument();
    first.unmount();
    mount(10); // the person went away and came back; the answer has no secret now
    expect(await screen.findByRole("progressbar")).toBeInTheDocument();
    expect(screen.getByText("epk_once_token")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Já copiei" }));
    expect(screen.queryByText("epk_once_token")).toBeNull();
  });

  it("renders an unknown action with its address in monospace and an unknown field in monospace", async () => {
    const user = userEvent.setup();
    const pl = makePlan({
      action: "PATCH /custom/widgets/{id}",
      items: [
        item(1, { name: "w1", args: { id: 1, weird_knob: 7 }, changes: [{ field: "weird_knob", before: 2, after: 7 }] }),
        item(2, { name: "w2", args: { id: 2, weird_knob: 7 }, changes: [{ field: "weird_knob", before: 2, after: 7 }] }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByRole("heading", { name: "Alterar 2 objetos" })).toBeInTheDocument();
    const addr = screen.getByText("/custom/widgets/{id}");
    expect(addr.tagName).toBe("CODE");
    // Shared weird_knob change is shown above the list in monospace; opening w1 shows its own id.
    expect(screen.getByText("Em todos")).toBeInTheDocument();
    expect(screen.getByText("weird_knob")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Detalhes: w1" }));
    expect(screen.getByText("1")).toBeInTheDocument();
  });

  it("uses plan.says under the heading for an unknown action instead of the bare address", async () => {
    const pl = makePlan({
      action: "PATCH /custom/panels/{id}",
      says: "Altere o modo de um painel, entre status, gráficos ou os dois.",
      items: [item(1, { name: "Sala", args: { id: 1, content: "both" }, changes: [{ field: "content", before: "charts", after: "both" }] })],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByRole("heading", { name: "Alterar 1 objeto" })).toBeInTheDocument();
    expect(screen.getByText("Altere o modo de um painel, entre status, gráficos ou os dois.")).toBeInTheDocument();
    expect(screen.queryByText("/custom/panels/{id}")).toBeNull();
  });

  it("shows shared changes once above the list, per-item before when it differs, label diffs, and no Details button when an item has nothing of its own", async () => {
    const pl = makePlan({
      action: "PATCH /hosts/{name}",
      items: [
        item(1, {
          name: "pve1",
          args: { name: "pve1", labels: { env: "prod", tier: "core" }, interval_s: 30 },
          changes: [
            { field: "labels", before: { env: "prod" }, after: { env: "prod", tier: "core" } },
            { field: "interval_s", before: 60, after: 30 },
          ],
        }),
        item(2, {
          name: "pve2",
          args: { name: "pve2", labels: { env: "prod", tier: "core" }, interval_s: 30 },
          changes: [
            { field: "labels", before: { env: "prod" }, after: { env: "prod", tier: "core" } },
            { field: "interval_s", before: 45, after: 30 },
          ],
        }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByText("Em todos")).toBeInTheDocument();
    // Same before+after label change shows only the added label, once.
    expect(screen.getByText("+ tier = core")).toBeInTheDocument();
    expect(screen.queryByText(/env = prod/)).toBeNull();
    // Differing before on interval_s shows 30 s above and each item's own "hoje: ..." on its line.
    expect(screen.getByText("30 s")).toBeInTheDocument();
    expect(screen.getByText("hoje: 1 min")).toBeInTheDocument();
    expect(screen.getByText("hoje: 45 s")).toBeInTheDocument();
    // Neither item has hidden details of its own, so neither has a Details button.
    expect(screen.queryByRole("button", { name: /Detalhes/i })).toBeNull();
  });

  it("shows only the names for for_each items with no changes and never prints 0 changes", async () => {
    const pl = makePlan({
      action: "DELETE /hosts/{name}",
      risk: "alone",
      items: [
        item(1, { name: "pve1", args: { name: "pve1" }, changes: [] }),
        item(2, { name: "pve2", args: { name: "pve2" }, changes: [] }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    expect(await screen.findByLabelText("pve1")).toBeInTheDocument();
    expect(screen.getByLabelText("pve2")).toBeInTheDocument();
    expect(screen.queryByText(/0 mudanças|0 changes/i)).toBeNull();
    expect(screen.queryByRole("button", { name: /Detalhes/i })).toBeNull();
  });

  it("draws eight lines for 500 items and offers a search field and Show the other 492", async () => {
    const items500 = Array.from({ length: 500 }, (_, i) => item(i + 1, { name: `host-${i + 1}` }));
    const pl = makePlan({ action: "PATCH /hosts/{name}", items: items500 });
    stubApi(() => ({ json: pl }));

    mount(10);
    const list = await screen.findByRole("list", { name: "Alvos deste pedido" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(8);
    expect(screen.getByRole("searchbox", { name: "Filtrar lista" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Mostrar os outros 492" })).toBeInTheDocument();
  });

  it("moves the focus to the first line Show the other reveals, and says why Approve waits when nothing is ticked", async () => {
    const user = userEvent.setup();
    const items10 = Array.from({ length: 10 }, (_, i) => item(i + 1, { name: `host-${i + 1}` }));
    stubApi(() => ({ json: makePlan({ action: "PATCH /hosts/{name}", items: items10 }) }));

    mount(10);
    await user.click(await screen.findByRole("button", { name: "Mostrar os outros 2" }));
    expect(screen.getByLabelText("host-9")).toHaveFocus();

    for (let i = 1; i <= 10; i++) await user.click(screen.getByLabelText(`host-${i}`));
    const approve = screen.getByRole("button", { name: "Aprovar 0" });
    expect(approve).toBeDisabled();
    expect(approve).toHaveAccessibleDescription(ptBR["plan.tick_one"]);
  });

  it("keeps a polite status for the outcome after the running block is gone", async () => {
    let current = makePlan({ state: "running", items: [item(1, { state: "running" })] });
    stubApi(() => ({ json: current }));
    const { qc } = mount(10);
    await screen.findByRole("progressbar");
    current = makePlan({ state: "done", items: [item(1, { state: "done" })] });
    await qc.invalidateQueries({ queryKey: ["plan", 10] });
    await waitFor(() => expect(screen.getAllByRole("status").some((el) => el.textContent === ptBR["plan.state.done"])).toBe(true));
  });

  it("refetches on 409 conflict and says where it was decided", async () => {
    const user = userEvent.setup();
    let pl = makePlan();
    stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: pl };
      if (method === "POST" && path === "/plans/10/decide") {
        pl = makePlan({ state: "declined", decided_by: "alex", decided_in: "telegram" });
        return { status: 409, json: { code: "plan_decided", message: "Already decided" } };
      }
      return { status: 404 };
    });

    mount(10);
    await user.click(await screen.findByRole("button", { name: "Aprovar 2" }));
    expect(await screen.findByText("Já foi decidido por alex no Telegram.")).toBeInTheDocument();
  });

  it("clamps a long agent note with Show all and stacks before above after for long text", async () => {
    const user = userEvent.setup();
    const longBefore = "Old description line one.\nOld description line two with plenty of words to exceed the short-value limit.";
    const longAfter = "New description line one.\nNew description line two with plenty of words to exceed the short-value limit.";
    const pl = makePlan({
      action: "accept_rewrites",
      note: "Line 1\nLine 2\nLine 3\nLine 4",
      items: [
        item(1, {
          name: "Draft 1",
          args: { id: 5, rewrite: "tok1" },
          changes: [{ field: "body", before: longBefore, after: longAfter }],
        }),
      ],
    });
    stubApi(() => ({ json: pl }));

    mount(10);
    const showAll = await screen.findByRole("button", { name: "Mostrar tudo" });
    expect(showAll).toHaveAttribute("aria-expanded", "false");
    await user.click(showAll);
    expect(screen.getByRole("button", { name: "Mostrar menos" })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Antes")).toBeInTheDocument();
    expect(screen.getByText("Depois")).toBeInTheDocument();
    expect(screen.getByText(/Old description line one/)).toBeInTheDocument();
    expect(screen.getByText(/New description line one/)).toBeInTheDocument();
    expect(screen.getByText("tok1")).toBeInTheDocument();
  });

  it("renders declined, expired and interrupted plans as one line", async () => {
    stubApi(() => ({ json: makePlan({ state: "expired" }) }));
    mount(10);
    expect(await screen.findByText("Expirou sem resposta. Nada mudou.")).toBeInTheDocument();
    cleanup();

    stubApi(() => ({ json: makePlan({ state: "declined" }) }));
    mount(10);
    expect(await screen.findByText("Recusado. Nada mudou.")).toBeInTheDocument();
    cleanup();

    stubApi(() => ({ json: makePlan({ state: "interrupted", detail: { code: "restarted" }, items: [item(1, { state: "left" })] }) }));
    mount(10);
    expect(await screen.findByText("O servidor reiniciou durante a execução. O restante não rodou sozinho.")).toBeInTheDocument();
  });

  it("offers Undo while the plan can be put back, and says when it was", async () => {
    const user = userEvent.setup();
    let pl = makePlan({ action: "POST /me/views", risk: "own", state: "done", items: [item(1, { name: "prod", state: "done" })], undo: true });
    const calls = stubApi((method, path) => {
      if (method === "GET" && path === "/plans/10") return { json: pl };
      if (method === "POST" && path === "/plans/10/undo") {
        pl = { ...pl, undo: undefined, detail: { code: "undone" } };
        return { status: 204 };
      }
      return { status: 404 };
    });
    mount(10);
    await user.click(await screen.findByRole("button", { name: "Desfazer" }));
    expect(await screen.findByText("Desfeito. Está tudo como era antes.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Desfazer" })).toBeNull();
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });
});
