// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { LearningSettings, NightsResponse, StudyPreview } from "../../api/learning";
import en from "../../locales/en.json";
import Ai from "./Ai";

const i18n = i18next.createInstance();

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: "en",
    resources: { en: { translation: en } },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const baseLearning: LearningSettings = {
  enabled: false,
  hour: 3,
  weekday: 0,
  max_tokens: 200_000,
  guidance: "",
  version: 2,
};

function stubSettingsApi(opts: {
  learning?: LearningSettings;
  nights?: NightsResponse;
  preview?: StudyPreview;
} = {}) {
  const calls: { method: string; path: string; body: unknown; headers: Record<string, string> }[] = [];
  const learning = opts.learning ?? baseLearning;
  const nights: NightsResponse = opts.nights ?? {
    nights: [],
    studying: false,
    next: null,
    can_study: true,
    why_not: null,
  };
  const preview: StudyPreview = opts.preview ?? {
    material: JSON.stringify({ subject: "host:web1", incidents: [{ id: 15, day: "2026-12-13" }] }),
    bytes: 1842,
    groups: 3,
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const path = url.replace(/^\/api\/v1/, "");
      const method = (init?.method ?? "GET").toUpperCase();
      const rawBody = typeof init?.body === "string" ? init.body : undefined;
      const body = rawBody ? JSON.parse(rawBody) : undefined;
      const headers = Object.fromEntries(new Headers(init?.headers).entries());
      calls.push({ method, path, body, headers });

      const json = (data: unknown, status = 200) =>
        new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });

      if (path === "/me") return json({ id: 1, username: "admin", role: "admin", kind: "user", utc: true, must_change_password: false, disabled: false, version: 1 });
      if (path === "/agent") return json({ on: true, name: "Epibot" });
      if (path === "/ai/provider") return json({ kind: "ollama", base_url: "http://127.0.0.1:11434/v1", model: "llama3.2", key_set: false, version: 1 });
      if (path === "/ai/features") return json([]);
      if (path === "/ai/cap") return json({ month: "2026-12", used: 0, monthly_tokens: 1_000_000, percent: 0, state: "ok", resets_at: "2027-01-01T00:00:00Z", version: 1 });
      if (path === "/ai/usage") return json({ month: "2026-12", features: [], last_failure: null });
      if (path === "/settings") return json({ mcp_enabled: false, version: 1 });
      if (path === "/settings/agent-learning" && method === "GET") return json(learning);
      if (path === "/settings/agent-learning" && method === "PUT") return json({ ...(body as LearningSettings), version: learning.version + 1 });
      if (path === "/agent/nights" && method === "GET") return json(nights);
      if (path === "/agent/nights/preview" && method === "GET") return json(preview);
      return json({});
    }),
  );
  return calls;
}

function mountAi() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/ai", element: <Ai /> }], { initialEntries: ["/settings/ai"] });
  return render(
    <QueryClientProvider client={qc}>
      <I18nextProvider i18n={i18n}>
        <RouterProvider router={router} />
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

describe("Settings › AI — Learning mode section", () => {
  it("disables the switch and explains why with a link when can_study is false", async () => {
    stubSettingsApi({
      learning: { ...baseLearning, enabled: false },
      nights: { nights: [], studying: false, next: null, can_study: false, why_not: "no_agent" },
    });
    mountAi();

    const toggle = await screen.findByRole("checkbox", { name: "Study at night" });
    await waitFor(() => expect(toggle).toBeDisabled());
    expect(toggle).not.toBeChecked();
    expect(screen.getByText(/no AI agent plugin is active/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Plugins" })).toHaveAttribute("href", "/settings/plugins");
  });

  it("lets a mode that is on be turned off when its plugin is gone", async () => {
    stubSettingsApi({
      learning: { ...baseLearning, enabled: true },
      nights: { nights: [], studying: false, next: null, can_study: false, why_not: "no_agent" },
    });
    mountAi();
    const toggle = await screen.findByRole("checkbox", { name: "Study at night" });
    await waitFor(() => expect(toggle).toBeChecked());
    expect(toggle).toBeEnabled();
  });

  it("explains what is never sent, previews what would be sent in a dialog, and saves via SaveBar", async () => {
    const user = userEvent.setup();
    const calls = stubSettingsApi();
    mountAi();

    expect(await screen.findByText(/never sends error texts, logs, command output or drafts/)).toBeInTheDocument();

    // Open "See what would be sent" dialog.
    await user.click(screen.getByRole("button", { name: "See what would be sent" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("What would be sent")).toBeInTheDocument();
    expect(await within(dialog).findByText(/"subject": "host:web1"/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Close" }));

    // Edit learning settings and save through the screen's single SaveBar.
    const toggle = screen.getByRole("checkbox", { name: "Study at night" });
    await waitFor(() => expect(toggle).toBeEnabled());
    await user.click(toggle);
    await user.selectOptions(screen.getByLabelText("Nightly study hour"), "4");
    await user.selectOptions(screen.getByLabelText("General study day"), "6");
    const guidance = screen.getByLabelText("Guidance");
    await user.type(guidance, "Focus on production hosts.");

    const saveBtn = screen.getByRole("button", { name: "Save" });
    expect(saveBtn).toBeEnabled();
    await user.click(saveBtn);

    await waitFor(() => {
      const putCall = calls.find((c) => c.method === "PUT" && c.path === "/settings/agent-learning");
      expect(putCall?.body).toEqual({
        enabled: true,
        hour: 4,
        weekday: 6,
        max_tokens: 200_000,
        guidance: "Focus on production hosts.",
      });
      expect(putCall?.headers["if-match"]).toBe("2");
    });
  });

  it("blocks Save when guidance exceeds 2,000 characters", async () => {
    const user = userEvent.setup();
    stubSettingsApi();
    mountAi();

    const guidance = await screen.findByLabelText("Guidance");
    await user.click(guidance);
    await user.paste("g".repeat(2001));

    expect(screen.getByText("2001 / 2000")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });
});
