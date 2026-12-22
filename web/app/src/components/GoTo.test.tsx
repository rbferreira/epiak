// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: () => Promise.resolve({ on: false }),
}));

import { GoTo } from "./GoTo";

afterEach(cleanup);

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <GoTo open onOpenChange={() => undefined} overview={undefined} admin operator />
      </MemoryRouter>
    </QueryClientProvider>,
  );

describe("the go-to search", () => {
  it("says how many things the typing found, and that it found nothing", () => {
    show();
    const box = screen.getByRole("combobox");
    expect(box).toHaveAttribute("aria-autocomplete", "list");
    fireEvent.change(box, { target: { value: "zzzzqqqq" } });
    expect(screen.getByRole("status")).toHaveTextContent("goto.none");
    fireEvent.change(box, { target: { value: "a" } });
    expect(screen.getByRole("status")).toHaveTextContent("goto.found");
  });
});
