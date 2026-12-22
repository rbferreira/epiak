// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import i18next from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import { Heartbeat } from "./Heartbeat";

const i18n = i18next.createInstance();
beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: "pt-BR",
    resources: { en: { translation: en }, "pt-BR": { translation: ptBR } },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
});
afterEach(cleanup);

const show = (beats: unknown) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <I18nextProvider i18n={i18n}>
        <Heartbeat beats={beats as never} name="git1" />
      </I18nextProvider>
    </QueryClientProvider>,
  );

describe("the heartbeat strip", () => {
  it("joins what the bars were as Portuguese joins a list", async () => {
    await i18n.changeLanguage("pt-BR");
    show({ at: [1_700_000_000, 1_700_000_060, 1_700_000_120], state: "udd", ms: [10, 20, 30] });
    expect(screen.getByRole("img").getAttribute("aria-label")).toMatch(/: .+ e .+$/);
  });

  it("writes a bar's milliseconds as the language writes numbers", async () => {
    await i18n.changeLanguage("pt-BR");
    const { container } = show({ at: [1_700_000_000], state: "u", ms: [1234] });
    expect(container.querySelector("i")?.getAttribute("title")).toContain("1.234 ms");
  });
});
