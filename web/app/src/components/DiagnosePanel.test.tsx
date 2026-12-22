// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import { DiagnosePanel } from "./DiagnosePanel";

afterEach(() => {
  cleanup();
  getMock.mockReset();
  postMock.mockReset();
});

const show = (read: () => Promise<unknown> = () => Promise.reject(new Error("the run could not be read"))) => {
  getMock.mockImplementation((path: string) => {
    if (path.endsWith("/agent")) return Promise.resolve({ connected: true, diagnostics: ["disk", "service", "processes"] });
    return read();
  });
  postMock.mockResolvedValue({ id: 5, state: "sent", exit_code: null, output: "" });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DiagnosePanel host="web1" incident={3} />
    </QueryClientProvider>,
  );
};

describe("the diagnostics of an incident", () => {
  it("says the run could not be read and frees Run when the poll fails", async () => {
    show();
    fireEvent.click(await screen.findByRole("button", { name: "diagnose.run" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("the run could not be read");
    expect(screen.getByRole("button", { name: "diagnose.run" })).toBeEnabled();
  });

  it("marks Run busy and says it is loading until the first answer", async () => {
    show(() => new Promise(() => undefined));
    fireEvent.click(await screen.findByRole("button", { name: "diagnose.run" }));
    const run = await screen.findByRole("button", { name: "diagnose.run" });
    expect(run).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("status")).toHaveTextContent("common.loading");
  });

  it("ties the wrong unit name to its field and announces it", async () => {
    show();
    fireEvent.change(await screen.findByRole("combobox"), { target: { value: "service" } });
    const unit = screen.getByLabelText("diagnose.unit");
    fireEvent.change(unit, { target: { value: "-bad unit" } });
    expect(screen.getByRole("alert")).toHaveTextContent("diagnose.bad_unit");
    expect(unit).toBeInvalid();
    expect(unit).toHaveAccessibleDescription("diagnose.bad_unit");
  });
});
