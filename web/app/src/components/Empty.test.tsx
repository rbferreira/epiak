// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Empty } from "./Empty";

afterEach(cleanup);

describe("Empty", () => {
  it("renders a standalone panel with the sentence and no action container by default", () => {
    render(<Empty>Nothing here yet.</Empty>);
    const text = screen.getByText("Nothing here yet.");
    expect(text.tagName).toBe("P");
    const box = text.parentElement;
    expect(box).not.toBeNull();
    expect(box).toHaveAttribute("data-empty", "panel");
    expect(box?.children).toHaveLength(1);
  });

  it("renders an optional action under the sentence", () => {
    render(
      <Empty action={<button type="button">Add rule</button>}>
        No rules yet.
      </Empty>,
    );
    expect(screen.getByText("No rules yet.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add rule" })).toBeInTheDocument();
  });

  it("marks in-panel empty states and preserves placement className", () => {
    render(
      <Empty inPanel className="custom">
        Nothing needs adjusting.
      </Empty>,
    );
    const box = screen.getByText("Nothing needs adjusting.").parentElement;
    expect(box).toHaveAttribute("data-empty", "in-panel");
    expect(box).toHaveClass("custom");
  });
});
