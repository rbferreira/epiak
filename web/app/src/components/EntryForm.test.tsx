// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { EntryForm } from "./EntryForm";

afterEach(cleanup);

describe("the knowledge entry form", () => {
  it("marks the controls that are missing, tied to the sentence that names them", () => {
    const onSubmit = vi.fn();
    render(
      <EntryForm
        initial={{ type: "resolution", title: "", body: "", fields: {}, subjects: [], incidents: [] }}
        offered={["host:web1"]}
        confirming
        submitLabel="Save"
        onSubmit={onSubmit}
      />,
    );
    const title = screen.getByLabelText("knowledge.form.title");
    expect(title).not.toHaveAttribute("aria-invalid");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(onSubmit).not.toHaveBeenCalled();
    expect(title).toBeInvalid();
    expect(title).toHaveAccessibleDescription(/knowledge.form.missing/);
    expect(screen.getByLabelText("knowledge.field.symptom")).toBeInvalid();
    expect(screen.getByRole("group", { name: "knowledge.form.subjects" })).toBeInvalid();
    expect(screen.getByLabelText("knowledge.form.body")).not.toHaveAttribute("aria-invalid");
  });
});
