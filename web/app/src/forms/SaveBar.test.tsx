// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next, { type i18n as I18nInstance } from "i18next";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { afterEach, describe, expect, it, vi } from "vitest";
import en from "../locales/en.json";
import pt from "../locales/pt-BR.json";
import { SaveBar } from "./SaveBar";

afterEach(cleanup);

async function makeI18n(lng: "en" | "pt-BR"): Promise<I18nInstance> {
  const inst = i18next.createInstance();
  await inst.use(initReactI18next).init({
    lng,
    fallbackLng: false,
    resources: {
      en: { translation: en },
      "pt-BR": { translation: pt },
    },
    keySeparator: false,
    nsSeparator: false,
    interpolation: { escapeValue: false },
  });
  return inst;
}

describe("SaveBar", () => {
  it("writes the status sentence for one, two and seven changes in English", async () => {
    const i18n = await makeI18n("en");
    const { rerender } = render(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty changes={["Automatic backups"]} onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("1 change not saved: Automatic backups.");

    rerender(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty changes={["Automatic backups", "Backups kept"]} onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("2 changes not saved: Automatic backups, Backups kept.");

    rerender(
      <I18nextProvider i18n={i18n}>
        <SaveBar
          dirty
          changes={["Public address", "Time zone", "Raw retention", "Total retention", "Retries", "Flap count", "Profile"]}
          onDiscard={() => {}}
        />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("7 changes not saved: Public address, Time zone, Raw retention, Total retention and 3 more.");
  });

  it("writes the status sentence for one, two and seven changes in Portuguese", async () => {
    const i18n = await makeI18n("pt-BR");
    const { rerender } = render(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty changes={["Backups automáticos"]} onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("1 mudança não salva: Backups automáticos.");

    rerender(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty changes={["Backups automáticos", "Backups guardados"]} onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("2 mudanças não salvas: Backups automáticos, Backups guardados.");

    rerender(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty changes={["A", "B", "C", "D", "E", "F", "G"]} onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("7 mudanças não salvas: A, B, C, D e mais 3.");
  });

  it("falls back to the plain sentence when no changes list is passed, and invokes onDiscard from Discard", async () => {
    const i18n = await makeI18n("en");
    const onDiscard = vi.fn();
    const user = userEvent.setup();
    render(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty onDiscard={onDiscard} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("Unsaved changes");
    await user.click(screen.getByRole("button", { name: "Discard" }));
    expect(onDiscard).toHaveBeenCalledTimes(1);
  });

  it("disables Save and Discard while clean and shows Saved when saved", async () => {
    const i18n = await makeI18n("en");
    render(
      <I18nextProvider i18n={i18n}>
        <SaveBar dirty={false} saved onDiscard={() => {}} />
      </I18nextProvider>,
    );
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Discard" })).toBeDisabled();
    expect(screen.getByRole("status")).toHaveTextContent("Saved");
  });
});
