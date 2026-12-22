// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { DependsPicker } from "./DependsPicker";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

const show = (props: { error?: string; value?: string[]; onChange?: (v: string[]) => void } = {}) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <DependsPicker value={props.value ?? []} onChange={props.onChange ?? (() => undefined)} error={props.error} />
      </MemoryRouter>
    </QueryClientProvider>,
  );

describe("DependsPicker", () => {
  it("says the candidates could not be read, rather than leaving Add dead without a reason", async () => {
    getMock.mockRejectedValue(new Error("down"));
    show();
    expect(await screen.findByText("common.load_failed")).toBeInTheDocument();
  });

  it("is described by its hint and, when there is one, its error", async () => {
    getMock.mockResolvedValue([]);
    show({ error: "A cycle." });
    const box = screen.getByRole("combobox", { name: "depends.add" });
    expect(box).toBeInvalid();
    expect(box).toHaveAccessibleDescription("depends.hint A cycle.");
  });

  it("puts the focus in the box when a chip is removed", async () => {
    getMock.mockResolvedValue([]);
    const onChange = vi.fn();
    show({ value: ["host:web1"], onChange });
    fireEvent.click(screen.getByRole("button", { name: /hostform.depends_remove/ }));
    expect(onChange).toHaveBeenCalledWith([]);
    expect(screen.getByRole("combobox", { name: "depends.add" })).toHaveFocus();
  });
});
