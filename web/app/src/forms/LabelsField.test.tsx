// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { LabelsField } from "./fields";

afterEach(cleanup);

function Harness({ start }: { start: Record<string, string> }) {
  const [v, setV] = useState(start);
  return (
    <>
      <LabelsField label="Labels" value={v} onChange={setV} />
      <output aria-label="sent">{JSON.stringify(v)}</output>
    </>
  );
}

describe("LabelsField", () => {
  it("does not call a new empty row a change", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ env: "prod" }} />);
    await user.click(screen.getByRole("button", { name: "form.add_label" }));
    expect(screen.getAllByLabelText("form.label_key")).toHaveLength(2);
    expect(screen.getByLabelText("sent").textContent).toBe(JSON.stringify({ env: "prod" }));
  });

  it("keeps both rows while a new key passes through another row's key", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ env: "prod" }} />);
    await user.click(screen.getByRole("button", { name: "form.add_label" }));
    const keys = screen.getAllByLabelText("form.label_key");
    await user.type(keys[1] as HTMLElement, "env2");
    expect(screen.getAllByLabelText("form.label_key")).toHaveLength(2);
    expect(screen.getAllByLabelText("form.label_value")[0]).toHaveValue("prod");
    expect(screen.getByLabelText("sent").textContent).toBe(JSON.stringify({ env: "prod", env2: "" }));
  });

  it("names each Remove by its row and keeps the focus in the field when one goes", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ env: "prod", site: "rio" }} />);
    await user.click(screen.getAllByRole("button", { name: "form.remove_row_named" })[0] as HTMLElement);
    expect(screen.getByLabelText("sent").textContent).toBe(JSON.stringify({ site: "rio" }));
    expect(screen.getByRole("button", { name: "form.add_label" })).toHaveFocus();
  });
});
