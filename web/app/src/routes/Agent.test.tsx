// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import Agent from "./Agent";

const i18n = i18next.createInstance();

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: "en",
    resources: { en: { translation: en }, "pt-BR": { translation: ptBR } },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

type Answer = { status?: number; json?: unknown };

function stubApi(answer: (method: string, path: string) => Answer | undefined) {
  const calls: { method: string; path: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.replace(/^\/api\/v1/, "");
      const method = (init?.method ?? "GET").toUpperCase();
      calls.push({ method, path });
      const res = answer(method, path) ?? { status: 404 };
      const status = res.status ?? 200;
      if (res.json === undefined) return new Response(null, { status });
      return new Response(JSON.stringify(res.json), { status, headers: { "Content-Type": "application/json" } });
    }),
  );
  return calls;
}

const me = { id: 1, username: "ana", role: "operator", kind: "user", utc: true, must_change_password: false, disabled: false, version: 1 };

function mount(at: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter initialEntries={[at]}>
          <Routes>
            <Route path="/conversations" element={<Agent />} />
            <Route path="/conversations/:id" element={<Agent />} />
          </Routes>
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

describe("Agent", () => {
  it("does not take the keyboard from a button the person is on when a step ends", async () => {
    let reads = 0;
    stubApi((_method, path) => {
      if (path === "/me") return { json: me };
      if (path === "/agent") return { json: { on: true, name: "Epibot" } };
      if (path === "/conversations") return { json: [] };
      if (path === "/conversations/5") {
        reads++;
        const conversation = { id: 5, title: "Disk", agent: "Epibot", state: reads < 2 ? "working" : "idle", created_at: "2026-12-22T10:00:00Z", updated_at: "2026-12-22T10:00:00Z" };
        return { json: { conversation, entries: [], doing: null } };
      }
      return undefined;
    });
    mount("/conversations/5");
    await screen.findByText("Working…"); // a step is running
    const mine = screen.getByRole("link", { name: "New conversation" });
    mine.focus();
    await waitFor(() => expect(screen.queryByText("Working…")).toBeNull(), { timeout: 4000 }); // and it ended
    expect(mine).toHaveFocus();
  });

  it("says the answer did not come, with a way to ask again, instead of showing a place that is not there", async () => {
    let up = false;
    stubApi((_method, path) => {
      if (path === "/me") return { json: me };
      if (path === "/agent") return up ? { json: { on: true, name: "Epibot" } } : { status: 502 };
      if (path === "/conversations") return { json: [] };
      return undefined;
    });
    mount("/conversations");
    expect(await screen.findByRole("alert")).toHaveTextContent("This could not be loaded");
    up = true;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText(/Ask about an alert, a host or a period\. Epibot looks at/)).toBeInTheDocument();
  });

  it("says what to ask on a new conversation, which has nothing to read yet", async () => {
    stubApi((_method, path) => {
      if (path === "/me") return { json: me };
      if (path === "/agent") return { json: { on: true, name: "Epibot" } };
      if (path === "/conversations") return { json: [] };
      return undefined;
    });
    mount("/conversations?new=1");
    expect(await screen.findByText(/Ask about an alert, a host or a period\. Epibot looks at/)).toBeInTheDocument();
  });
});
