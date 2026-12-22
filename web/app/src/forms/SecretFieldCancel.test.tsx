// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { useState } from "react";
import { initReactI18next } from "react-i18next";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import en from "../locales/en.json";
import { SecretField } from "./SecretField";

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

function Harness({ removable = true }: { removable?: boolean }) {
  const [v, setV] = useState<string | undefined>(undefined);
  return (
    <>
      <SecretField label="Token" hasSecret value={v} onChange={setV} removable={removable} />
      <output aria-label="sent">{JSON.stringify(v ?? null)}</output>
    </>
  );
}

describe("SecretField", () => {
  it("keeps Cancel, not Remove, in the second button while a replacement is being typed and emptied", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: /Replace/ }));
    const box = document.querySelector("input[type=password]") as HTMLInputElement;
    await user.type(box, "abc");
    expect(screen.getByRole("button", { name: /Cancel/ })).toBeTruthy();
    await user.clear(box);
    expect(screen.queryByRole("button", { name: /Remove/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: /Cancel/ }));
    expect(screen.getByLabelText("sent").textContent).toBe("null");
    expect(screen.getByRole("button", { name: /Remove/ })).toBeTruthy();
  });

  it("removes a secret that is not being edited", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: /Remove/ }));
    expect(screen.getByLabelText("sent").textContent).toBe('""');
  });
});
