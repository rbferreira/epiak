// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The AI's access to hosts exists only while an agent plugin is on (spec 109): without one the
// section in Settings › AI, the screen and the incident's investigation panel are not drawn.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import i18next from "i18next";
import { initReactI18next } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { InvestigatePanel } from "../../components/InvestigatePanel";
import en from "../../locales/en.json";
import HostAccess from "./HostAccess";
import { HostAccessSection } from "./HostAccessSection";

let agent: { isPending: boolean; data?: { on: boolean } } = { isPending: false, data: { on: false } };
vi.mock("../../api/agent", () => ({ useAgent: () => agent }));
vi.mock("../../api/client", () => ({
  get: vi.fn(() => new Promise(() => undefined)),
  post: vi.fn(),
  put: vi.fn(),
  del: vi.fn(),
  ApiError: class extends Error {},
}));

afterEach(cleanup);
beforeAll(async () => {
  await i18next.use(initReactI18next).init({
    lng: "en",
    resources: { en: { translation: en } },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});

function wrap(ui: React.ReactNode) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>
  );
}

describe("without an agent", () => {
  it("draws no Access to hosts section", () => {
    agent = { isPending: false, data: { on: false } };
    render(wrap(<HostAccessSection id="x" />));
    expect(screen.queryByText("Access to hosts")).toBeNull();
  });
  it("shows the not-found page at the address of the screen", () => {
    agent = { isPending: false, data: { on: false } };
    render(wrap(<HostAccess />));
    expect(screen.getByRole("heading", { name: "There is nothing at this address" })).toBeTruthy();
  });
  it("draws no investigation panel", () => {
    agent = { isPending: false, data: { on: false } };
    const { container } = render(wrap(<InvestigatePanel incident={1} operator resolved={false} />));
    expect(container.innerHTML).toBe("");
  });
});

describe("with an agent", () => {
  it("draws the section and its link", () => {
    agent = { isPending: false, data: { on: true } };
    render(wrap(<HostAccessSection id="x" />));
    expect(screen.getByRole("heading", { name: "Access to hosts" })).toBeTruthy();
    expect(screen.getByRole("link").getAttribute("href")).toBe("/settings/ai/hosts");
  });
});
