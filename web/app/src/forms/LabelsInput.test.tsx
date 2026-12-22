// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18next from "i18next";
import { useState } from "react";
import { initReactI18next } from "react-i18next";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import en from "../locales/en.json";
import { LabelsInput } from "./LabelsInput";
import { reservedForTargets, type LabelPair } from "./labels";

const pairs: LabelPair[] = [
  { key: "env", value: "prod", count: 5, color: "violet" },
  { key: "env", value: "dev", count: 2, color: "" },
  { key: "projeto", value: "shop", count: 3, color: "" },
  { key: "projeto", value: "lab", count: 1, color: "" },
];
vi.mock("../api/labels", () => ({ useLabels: () => ({ data: { palette: [], labels: pairs } }) }));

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

// A form that keeps the labels, as the real ones do, and shows what would be sent.
function Harness({ start = {}, reserved, error }: { start?: Record<string, string>; reserved?: readonly string[]; error?: string }) {
  const [v, setV] = useState<Record<string, string>>(start);
  return (
    <>
      <LabelsInput label="Labels" value={v} onChange={setV} reserved={reserved} error={error} />
      <output aria-label="sent">{JSON.stringify(v)}</output>
    </>
  );
}
const sent = () => screen.getByLabelText("sent").textContent;

describe("LabelsInput", () => {
  it("opens a label whose stored value is empty or padded, as the API allows", () => {
    render(<Harness start={{ env: "", tier: " web " }} />);
    expect(screen.getAllByRole("combobox").length).toBeGreaterThan(0);
  });

  it("states the rule before anything is typed", async () => {
    render(<Harness />);
    await userEvent.click(screen.getByRole("button", { name: "Add label" }));
    const rule = en["labels.rule"];
    expect(screen.getByText(rule, { exact: false })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Label key" })).toHaveAccessibleDescription(new RegExp("letters, digits and _"));
  });

  it("offers the keys in use, then the values of the key chosen, and takes the choice", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    const key = screen.getByRole("combobox", { name: "Label key" });
    await user.type(key, "pr");
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["projeto"]);
    await user.keyboard("{ArrowDown}{Enter}");
    expect(key).toHaveValue("projeto");
    const value = screen.getByRole("combobox", { name: "Label value" });
    await user.click(value);
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["shop", "lab"]);
    await user.click(screen.getByRole("option", { name: "lab" }));
    expect(value).toHaveValue("lab");
    expect(sent()).toBe(JSON.stringify({ projeto: "lab" }));
  });

  it("accepts a new key and a new value", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getByRole("combobox", { name: "Label key" }), "site");
    await user.type(screen.getByRole("combobox", { name: "Label value" }), "rio");
    expect(screen.queryAllByRole("option")).toHaveLength(0);
    expect(sent()).toBe(JSON.stringify({ site: "rio" }));
  });

  it("refuses a key that breaks the rule on the spot, and says the rule", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    const key = screen.getByRole("combobox", { name: "Label key" });
    await user.type(key, "my-key");
    expect(key).toBeInvalid();
    expect(screen.getByRole("alert")).toHaveTextContent(/"my-key" is not a valid key.*letters, digits and _/);
    expect(key).toHaveAccessibleDescription(/not a valid key/);
  });

  it("does not hang the key's problem on the value, which may be any text", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getByRole("combobox", { name: "Label key" }), "my-key");
    expect(screen.getByRole("combobox", { name: "Label value" })).not.toHaveAccessibleDescription(/not a valid key/);
  });

  it("ties the error of the whole field to the group", () => {
    render(<Harness error="Too many labels." />);
    expect(screen.getByRole("group", { name: "Labels" })).toHaveAccessibleDescription("Too many labels.");
  });

  it("refuses a reserved key, by kind of object", async () => {
    const user = userEvent.setup();
    const { unmount } = render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getByRole("combobox", { name: "Label key" }), "host");
    expect(screen.getByRole("alert")).toHaveTextContent("sets itself");
    unmount();
    render(<Harness reserved={reservedForTargets} />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getByRole("combobox", { name: "Label key" }), "job");
    expect(screen.getByRole("alert")).toHaveTextContent("sets itself");
  });

  it("keeps a row that is not complete, sends only the complete ones, and removes a row", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ env: "prod" }} />);
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getAllByRole("combobox", { name: "Label key" })[1] as HTMLElement, "site");
    expect(sent()).toBe(JSON.stringify({ env: "prod" })); // no value yet
    expect(screen.getAllByRole("combobox", { name: "Label key" })).toHaveLength(2);
    await user.click(screen.getByRole("button", { name: "Remove env" }));
    expect(screen.getByRole("button", { name: "Add label" })).toHaveFocus();
    expect(sent()).toBe(JSON.stringify({}));
    expect(screen.getAllByRole("combobox", { name: "Label key" })).toHaveLength(1);
  });
});

describe("the combobox, by keyboard", () => {
  it("moves with the arrows, announces the option, closes with Escape and leaves the typed text on Tab", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ env: "prod" }} />);
    const key = screen.getByRole("combobox", { name: "Label key" });
    await user.clear(key);
    await user.click(key);
    expect(key).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("2 suggestions")).toBeInTheDocument();
    await user.keyboard("{ArrowDown}");
    const first = screen.getAllByRole("option")[0] as HTMLElement;
    expect(key).toHaveAttribute("aria-activedescendant", first.id);
    expect(first).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{ArrowDown}{ArrowDown}"); // wraps to the first again
    expect(key).toHaveAttribute("aria-activedescendant", first.id);
    await user.keyboard("{ArrowUp}"); // and back up wraps to the last
    expect(key).toHaveAttribute("aria-activedescendant", (screen.getAllByRole("option")[1] as HTMLElement).id);
    await user.keyboard("{Escape}");
    expect(key).toHaveAttribute("aria-expanded", "false");
    await user.type(key, "zz");
    await user.tab();
    expect(key).toHaveValue("zz");
  });

  it("does not submit a form when Enter takes an option", async () => {
    const user = userEvent.setup();
    const submit = vi.fn((e: { preventDefault: () => void }) => e.preventDefault());
    render(
      <form onSubmit={submit}>
        <Harness />
      </form>,
    );
    await user.click(screen.getByRole("button", { name: "Add label" }));
    await user.type(screen.getByRole("combobox", { name: "Label key" }), "pr");
    await user.keyboard("{ArrowDown}{Enter}");
    expect(submit).not.toHaveBeenCalled();
  });
});
