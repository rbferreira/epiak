// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RangePicker } from "./RangePicker";

afterEach(cleanup);

const open = (onChange = vi.fn()) => {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RangePicker value={{ preset: "7d" }} onChange={onChange} />
      <button type="button">behind</button>
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: /range\.last\.7d/ }));
  return onChange;
};

describe("the range picker's panel", () => {
  it("closes when focus moves to the page behind it", () => {
    open();
    const field = screen.getByLabelText("range.from");
    fireEvent.blur(field, { relatedTarget: screen.getByRole("button", { name: "behind" }) });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("stays open while focus moves inside it", () => {
    open();
    fireEvent.blur(screen.getByLabelText("range.from"), { relatedTarget: screen.getByLabelText("range.to") });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("keeps Escape from reaching a dialog around it", () => {
    open();
    const outer = vi.fn();
    document.addEventListener("keydown", outer, true);
    fireEvent.keyDown(screen.getByLabelText("range.from"), { key: "Escape" });
    document.removeEventListener("keydown", outer, true);
    expect(outer).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("applies the custom period on Enter in a field", () => {
    const onChange = open();
    fireEvent.change(screen.getByLabelText("range.from"), { target: { value: "2026-12-01T10:00" } });
    fireEvent.change(screen.getByLabelText("range.to"), { target: { value: "2026-12-02T10:00" } });
    fireEvent.keyDown(screen.getByLabelText("range.to"), { key: "Enter" });
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange.mock.calls[0]?.[0]).toHaveProperty("from");
  });
});
